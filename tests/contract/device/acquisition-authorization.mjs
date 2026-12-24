// Access checks use only public v1 endpoints to change facts or grants.
// SQL is limited to read-only observations in the isolated acceptance database.
import {randomUUID as uuid} from "node:crypto"
import {existsSync,readFileSync,writeFileSync} from "node:fs"
import {inflateRawSync} from "node:zlib"
import {check,login,rows,send} from "../../support/http.mjs"
import {subject,scope,binding,draft,preview as impact,commit,config,grant,role,state} from "../../support/access.mjs"
import {out,equal,device,get,change,byGroup,idScope,assign,start,download,wait,confirm,target,modelTarget,batch} from "./client.mjs"
import {P,X,apply,body,save,standard,stTarget,post,summary,ref,pos,links,outputs,preview,channel,changeChannel,
  metricChange,metric,mtTarget,chTarget,replace,disconnect,setup,register,metricRow,modelDraft,generation,verifyWrite} from "./acquisition-seed.mjs"

const view=async(s,path,status=200)=>(await send("GET",path,undefined,s,{},status)).value
const mine=async s=>(await view(s,"/auth/my-permissions")).access
const has=(access,code)=>access.actions.some(x=>x.code===code)
const extra=Array.from({length:10},(_,i)=>P[i+42])
const concealed=(response,...secrets)=>{
  const text=JSON.stringify(response)
  for(const secret of secrets)check(typeof secret==="string"&&secret.length>0&&!text.includes(secret),"restricted fact disclosed")
}
const gap=async(operationId)=>{
  const [r]=await rows("SELECT count(*)::int n FROM audit_logs WHERE result='SUCCESS' AND operation_id=$1",[operationId])
  equal(r.n,0,"denied operation left a success audit")
}
const failureAudit=async(s,ticket,reply,action)=>{
  await gap(ticket.operationId)
  const failures=await rows("SELECT id,reason FROM audit_logs WHERE request_id=$1 AND actor_id=$2 AND action=$3 AND category='SECURITY' AND result='FAILURE'",
    [reply.requestId,s.user.id,P[action]])
  equal(failures.map(x=>x.reason),[reply.reason.replace("ERROR_REASON_","")],"denied request and security audit")
  return {operation:ticket.operationId,request:reply.requestId,audit:failures[0].id,reason:failures[0].reason}
}
const identifier=value=>({identifier:value})
const query=(u,action,d,fields)=>({
  subject:subject(u.id),permissionCode:P[action],targetRef:{domain:"device.item",id:d.deviceId},
  context:Object.entries(fields).map(([name,value])=>({name,value}))
})
const simulate=async(actor,q,allowed)=>{
  const {value:{inspection:x}}=await send("POST","/authorization/inspect",q,actor)
  equal(x.decision,"INSPECTION_DECISION_"+(allowed?"ALLOW":"DENY"),"R42 decision")
  equal(x.matchedSources.length>0,allowed,"R42 authorization sources")
  check(x.accessRevision,"R42 revision")
  return x
}
const firstRow=async(s,d,name)=>(await pos(s,d)).find(x=>x.configuration.code===name)
const wireAt=async(s,d,name)=>(await links(s,d)).find(x=>x.start.channelCode===name)
const lookup=(s,d,ch,at)=>X(s,at?33:32,{deviceId:d.deviceId,channelId:ch.channelId,metricKey:"frequency",at})
const auditPath=(category,params)=>"/authorization/audits?"+new URLSearchParams({category:"AUDIT_CATEGORY_"+category,...params})
const changeGrant=async(s,g,extra)=>(await commit(s,"ReplaceGrant","PUT","/grants/"+g.id,g.id,
  {expectedVersion:g.version,reason:"核对授权代次和时效",...extra})).value.grant
const future=seconds=>new Date(Date.now()+seconds*1000).toISOString()

// Inspect the actual delivered sheet. Workbook ZIPs use a standard central
// directory so data descriptors do not affect entry boundaries.
function exportSheet(file){
  const zip=readFileSync(file)
  const end=zip.lastIndexOf(Buffer.from([0x50,0x4b,0x05,0x06]))
  check(end>=0,"export central directory")
  for(let i=zip.readUInt32LE(end+16);i<end;){
    const length=zip.readUInt16LE(i+28)
    if(zip.toString("utf8",i+46,i+46+length)==="xl/worksheets/sheet1.xml"){
      const local=zip.readUInt32LE(i+42)
      const p=local+30+zip.readUInt16LE(local+26)+zip.readUInt16LE(local+28)
      const body=zip.subarray(p,p+zip.readUInt32LE(i+20))
      return (zip.readUInt16LE(i+10)===8?inflateRawSync(body):body).toString("utf8")
    }
    i+=46+length+zip.readUInt16LE(i+30)+zip.readUInt16LE(i+32)
  }
  throw Error("device worksheet absent")
}

export async function authorization(id,admin,f){
  const {A,B,Z}=f.groups
  const {t0,t1,t2}=f
  const reason="验收样本补登 "+id
  const d=f.devices["CJ-001"],u=f.devices["CJ-003"],w7=f.devices["YB-007"],w17=f.devices["YB-017"],next=f.devices["YB-033"]
  const as=name=>login(f.users[name].username)
  const inspect=async(name,ch,w,replacing=true)=>query(f.users[name],50,d,{
    intent:{stringValue:replacing?"REPLACE":"DISCONNECT"},channel_id:identifier(ch.channelId),
    connection_id:identifier(w.connectionId),old_peer_id:identifier(w.peerId),...replacing?{new_peer_id:identifier(next.deviceId)}:{}
  })
  const update=(ch,action,validFrom,extra={})=>changeChannel(f,undefined,{action,validFrom,channel:chTarget(ch),...extra})
  const endMetric=m=>metricChange(f,[{rowNumber:1,action:"END",metric:mtTarget(m),changedFields:[]}],{validFrom:t1})
  const selected=(name,alias,permissions,ids)=>post(admin,f,name,ids,alias,"id",permissions)
  switch(id){
    // The Go suite covers both commit orders with database barriers. Here the
    // public client also checks HTTP failure bodies and request correlation.
    case "K02":{
      const ws=f.devices["WS-001"],users=await Promise.all(["配甲","维甲"].map(as))
      const input=metricChange(f,[metricRow(metric(f,"temperature",{nature:"SELF"}))])
      const tickets=await Promise.all(users.map(async s=>body(await preview(s,22,{target:await ref(s,ws),...input}))))
      const attempts=await Promise.all(users.map((s,i)=>X(s,23,tickets[i],[200,409])))
      equal(attempts.filter(x=>x.receipt).length,1,"one local metric writer")
      const i=attempts.findIndex(x=>x.receipt),j=1-i
      equal(attempts[j].reason,"ERROR_REASON_VERSION_CONFLICT","losing local writer")
      const winner=await X(users[i],23,tickets[i])
      equal(winner.receipt,attempts[i].receipt,"concurrent winner rechecked by the generated client")
      await verifyWrite(users[i],22,winner,1)
      const denied=await failureAudit(users[j],tickets[j],attempts[j],48)
      const metrics=await outputs(admin,ws)
      equal(metrics.map(x=>[x.definition.metricKey,Boolean(x.channelId)]),[["temperature",false]],"local key unique")
      const temp=(await outputs(admin,u)).find(m=>m.definition.metricKey==="temperature")
      await apply(admin,22,u,endMetric(temp))
      equal((await outputs(admin,u,{includeEnded:true,metricId:temp.metricId}))[0].validTo,t1,"ended temperature")
      return {operation:winner.receipt.operationId,metric:metrics[0].metricId,ended:temp.metricId,denied}
    }
    case "K03":{
      const s=await as("配甲"),temp=(await outputs(s,u)).find(x=>x.definition.metricKey==="temperature")
      const timed=await post(admin,f,"配甲",[],"另授短期标准查看","group",[42])
      const expiry=future(5)
      await changeGrant(admin,timed,{validity:{validFrom:timed.validFrom,validUntil:expiry}})
      const input={target:await ref(s,u),...metricChange(f,[{rowNumber:1,action:"DISABLE",metric:mtTarget(temp),changedFields:[]}],{validFrom:t1})}
      const old=await preview(s,22,input),ticket=body(await preview(s,22,input))
      equal(Date.parse(old.expiresAt),Date.parse(expiry),"preview deadline")
      const first=await X(s,23,ticket)
      await verifyWrite(s,22,first,1)
      const replay=await X(s,23,ticket)
      equal(replay,first,"identical result on replay")
      const mismatch=await X(s,23,{...ticket,confirmations:[...ticket.confirmations,"不同输入"]},409,"STATE_CONFLICT")
      equal(mismatch.detailCode,"OPERATION_MISMATCH","operation mismatch")
      const reused={...ticket,operationId:uuid()}
      const spent=await failureAudit(s,reused,await X(s,23,reused,409,"STATE_CONFLICT"),48)
      await wait(Math.max(0,Date.parse(expiry)-Date.now()+100))
      const stale=body(old)
      const expired=await failureAudit(s,stale,await X(s,23,stale,409,"PREVIEW_STALE"),48)
      const current=(await outputs(s,u,{metricId:temp.metricId}))[0]
      equal([current.version,current.definition.enabled],["2",false],"temperature stopped once")
      equal((await rows("SELECT count(*)::int n FROM audit_logs WHERE result='SUCCESS' AND operation_id=$1",[ticket.operationId]))[0].n,1,"one successful disable")
      return {operation:ticket.operationId,expiry,mismatch:mismatch.requestId,spent,expired}
    }
    case "K05":{
      const model=f.models["MC-3200"],draft=modelDraft(f,"MC-3200"),denied=[]
      const prepare=async revision=>({target:await ref(admin,d),...generation(f,32,{expectedRevision:revision})})
      const pending=async revision=>{
        const p=await preview(admin,24,await prepare(revision))
        check(p.previewToken&&p.rows.length===32,"32-channel generation preview")
        return body(p)
      }
      const stale=async(field,ticket)=>{
        const r=await X(admin,25,ticket,409)
        check(["ERROR_REASON_VERSION_CONFLICT","ERROR_REASON_PREVIEW_STALE"].includes(r.reason),"unexpected stale reason")
        denied.push({field,...await failureAudit(admin,ticket,r,47)})
        equal([(await pos(admin,d)).length,(await outputs(admin,d)).length],[0,0],"stale generation wrote nothing")
      }
      await X(await as("空员"),24,await prepare("1"),403,"FORBIDDEN")
      const revision=await pending("1")
      draft.schemes[0].name="修订后振弦32路"
      await save(admin,12,{target:modelTarget(model),expectedRevision:"1",draft,reason})
      await stale("revision",revision)
      const standard=await pending("2")
      const paused=(await save(admin,5,{action:"DISABLE",target:stTarget(f.standards.temperature),changedFields:[],reason})).rows[0].standard
      await stale("standard",standard)
      const blocked=await preview(admin,24,await prepare("2"))
      check(!blocked.previewToken&&blocked.rows.length===32&&blocked.rows.every(row=>row.result==="BLOCKED"),"all channels must reflect disabled temperature")
      await save(admin,5,{action:"ENABLE",target:stTarget(paused),changedFields:[]})
      const version=await pending("2")
      const edit=await device(admin,6,{target:target(await get(admin,d.deviceId)),input:{changedFields:["DEVICE_FIELD_NAME"],name:"现场更正仪器名"}})
      await device(admin,7,confirm(edit.preview))
      await stale("version",version)
      const replacement=await pending("2")
      const nextModel=modelTarget(f.models["MC-16"])
      const swap=await device(admin,87,{target:target(await get(admin,d.deviceId)),model:nextModel,oldModelId:model.modelId,reason})
      await device(admin,88,confirm(swap.preview,{confirmDifference:true,confirmDuplicate:true}))
      await stale("model",replacement)
      const short=generation(f,16,{model:nextModel,schemeKey:"VW16"})
      for(const row of short.rows)row.metrics=row.metrics.slice(0,1)
      const latest=await preview(admin,24,{target:await ref(admin,d),...short})
      check(latest.previewToken&&latest.rows.length===16,"current model has 16 positions")
      return {denied,revised:blocked.rows.length,newModel:nextModel.modelId,channels:latest.rows.length}
    }
    case "K08":{
      let s=await as("维甲")
      const w=await wireAt(s,d,"CH07"),denied=[]
      const expiresAt=(await rows("SELECT clock_timestamp()+interval '2 minutes' AS t"))[0].t.toISOString()
      const source=f.users["维甲"].grant
      const first=await changeGrant(admin,source,{validity:{validFrom:source.validFrom,validUntil:expiresAt}})
      const second=await post(admin,f,"维甲",[B],"维乙独立来源")
      const issue=async()=>body(await preview(s,28,{target:await ref(s,d),...disconnect(f,w)}))
      const reject=async ticket=>{
        const response=await X(s,29,ticket,[403,404])
        denied.push(await failureAudit(s,ticket,response,50))
        equal((await wireAt(admin,d,"CH07")).connectionId,w.connectionId,"denied disconnect changed the wire")
      }
      const departed=await issue()
      await send("POST","/auth/logout",{},s)
      await X(s,29,departed,401,"SESSION_INVALID")
      await gap(departed.operationId)
      s=await as("维甲")
      const removed=await issue()
      for(const joining of [false,true]){
        equal((await change(admin,A,joining,[await get(admin,w7.deviceId)])).counts.success,1,"CH07 peer membership")
        if(!joining)await reject(removed)
      }
      const revoked=await issue()
      await state(admin,first,"Revoke")
      await reject(revoked)
      const restored=await post(admin,f,"维甲",[A],"重新授予维甲")
      const active=await changeGrant(admin,restored,{validity:{validFrom:restored.validFrom,validUntil:expiresAt}})
      const independent=await issue()
      await state(admin,second,"Revoke")
      const changeResult=await X(s,29,independent)
      await verifyWrite(s,28,changeResult,1)
      check(Date.now()<Date.parse(expiresAt),"valid A source unexpectedly expired")
      const after=await links(admin,d,{history:true})
      equal([after.length,after.find(x=>x.connectionId===w.connectionId).validTo],[32,t1],"revoke B leaves valid A usable")
      return {expiresAt,first:first.id,second:second.id,active:active.id,logout:departed.operationId,denied,operation:independent.operationId}
    }
    case "A01":{
      const {permissions}=await view(admin,"/permissions?module=device&pageSize=100")
      equal(new Set(permissions.map(x=>x.code)).size,51,"R25 active device permissions")
      const catalog=permissions.filter(x=>extra.includes(x.code))
      equal(catalog.length,10,"R25 new actions")
      for(const p of catalog){
        const scoped=extra.indexOf(p.code)>=4
        equal([p.scopeRequired,p.scopeDomain],[scoped,scoped?"device.item":""],"R25 "+p.code)
        if(scoped){
          const {definitions}=await view(admin,"/scope-definitions?intent=INTENT_CREATE&permissionCode="+p.code)
          equal(definitions.map(x=>x.code).sort(),["all","by_group","by_id","created_by_me"].map(x=>"device.item."+x),"R25 ordinary scope list")
        }
      }
      equal(catalog.find(x=>x.code===P[44]).riskLevel,"RISK_LEVEL_PROTECTED","P44 protected")
      const access=await mine(admin)
      check(extra.every(code=>has(access,code)),"owner lacks acquisition action")
      equal((await X(admin,1)).total,"10","owner standard catalog")
      await summary(admin,d)
      const allowed=(await get(admin,d.deviceId)).allowedActions
      check([P[46],P[49]].every(code=>allowed.includes(code)),"owner device actions")
      for(const name of ["平管","空员"]){
        const s=await as(name),actual=await mine(s)
        check(!extra.some(code=>has(actual,code)),"unexpected acquisition action for "+name)
        await X(s,1,{},403,"FORBIDDEN")
        await X(s,15,{deviceId:d.deviceId},403,"FORBIDDEN")
        await device(s,2,{deviceId:d.deviceId},403,"FORBIDDEN")
      }
      return {catalog:catalog.map(x=>x.code),deviceActions:allowed,denied:["平管","空员"]}
    }
    case "A02":{
      const base=await role(admin,"标准辅助岗位",[P[42]])
      const edit=permissionCodes=>({expectedVersion:base.version,permissionCodes,reason})
      for(const codes of [[P[47]],[P[1],P[46],P[51]]]){
        await impact(admin,"SetRolePermissions",base.id,edit(codes),400,"INVALID_ARGUMENT")
        await send("PUT","/roles/"+base.id+"/permissions",{...edit(codes),previewToken:uuid()},admin,{},409,"PREVIEW_STALE")
      }
      await assign(admin,f.users["空员"].id,"常规权限维护",["identity.role.read","identity.role.create","identity.role.configure","identity.role.disable","identity.grant.create","identity.grant.update","identity.grant.revoke"])
      const manager=await as("空员"),codes=[P[42],P[44]]
      await impact(manager,"SetRolePermissions",base.id,edit(codes),403,"PROTECTED_OPERATION")
      const protectedRole=await config(admin,base,codes)
      const version={expectedVersion:protectedRole.version}
      await send("POST","/roles/"+base.id+"/copy",{...version,name:"尝试复制标准删除岗"},manager,{},403,"PROTECTED_OPERATION")
      const copy=(await send("POST","/roles/"+base.id+"/copy",{...version,name:"标准删除岗独立副本"},admin)).value.role
      const copied=await view(admin,"/roles/"+copy.id+"/permissions")
      equal(copied.permissions.map(x=>x.code).sort(),[...codes].sort(),"authorized copy of protected role")
      await impact(manager,"DisableRole",base.id,{...version,reason},403,"PROTECTED_OPERATION")
      const create={subject:subject(f.users["标读"].id),draft:draft(protectedRole),reason}
      await impact(manager,"CreateGrant","",create,403,"PROTECTED_OPERATION")
      const holder=await grant(admin,create.subject,create.draft)
      await impact(manager,"RevokeGrant",holder.id,{expectedVersion:holder.version,reason},403,"PROTECTED_OPERATION")
      await state(admin,holder,"Revoke")
      const target=await standard(admin,{code:"retire_test",name:"未用草案",valueType:"TEXT",natures:["DIAGNOSTIC"]},false)
      const operator=await as("标删")
      check(!has(await mine(operator),"identity.grant.manage_protected"),"operator must not have grant administration")
      const result=await save(operator,7,{target:stTarget(target),reason})
      return {protectedRole:base.id,copiedRole:copy.id,revoked:holder.id,deleted:result.receipt.targetId,operationId:result.receipt.operationId}
    }
    case "A03":{
      const a=await as("档员"),b=await as("配甲"),q={deviceId:d.deviceId}
      const history=await device(a,3,q)
      const detail=await device(a,2,q)
      const ledger=await get(a,d.deviceId)
      check(!ledger.allowedActions.some(code=>extra.includes(code)),"archivist has device acquisition actions")
      concealed([history,detail],"CH01","YB-007",w7.deviceId,"frequency","temperature")
      await device(b,3,q,403)
      await device(a,61,{modelId:f.models["MC-3200"].modelId},403)
      await device(b,61,{modelId:f.models["MC-3200"].modelId},403)
      for(const i of [15,16,17,26,30])await X(a,i,q,403)
      for(const i of [26,30])await X(b,i,q,403)
      const info=await summary(b,d),channels=await pos(b,d),items=await outputs(b,d)
      equal([channels.length,items.length,info.totalMetrics],[32,64,64],"limited acquisition view")
      check(!Object.hasOwn(info,"visibleConnections")&&channels.every(x=>!x.connection),"restricted counts")
      concealed([info,channels,items],"YB-007",w7.deviceId,"振弦测温")
      const job=await start(a,{selection:{deviceIds:[d.deviceId]}},[d.deviceId])
      await download(a,job,"archivist")
      const sheet=exportSheet(out+"/archivist.xlsx")
      const counts=[...sheet.matchAll(/<row\b[^>]*>(.*?)<\/row>/gs)].map(x=>[...x[1].matchAll(/<c\b/g)].length)
      equal(counts,[14,14],"archivist export columns")
      concealed(sheet,"CH01","YB-007","振弦测温","frequency","temperature")
      return {channels:channels.length,metrics:items.length,exportColumns:counts,exportId:job.exportId}
    }
  }
  return scopedCases()
  async function scopedCases(){
    switch(id){
      case "A04":{
        const s=await as("读甲")
        const info=await summary(s,d),channels=await pos(s,d),items=await outputs(s,d),visible=await links(s,d)
        equal([channels.length,items.length,info.visibleConnections,visible.length],[32,64,16,16],"A scope counts")
        const find=name=>channels.find(ch=>ch.configuration.code===name)
        for(const [code,expected] of [["CH01","YB-001"],["CH16","YB-016"]]){
          equal(find(code).connection.peerId,f.devices[expected].deviceId,"visible endpoint "+code)
          equal(visible.filter(w=>w.channelId===find(code).channelId).length,1,"intersection counted once")
        }
        const ch=find("CH17"),probe=await lookup(s,d,ch)
        equal([ch.connectionState,probe.resolution.connectionState],["关联详情受限","关联详情受限"],"restricted endpoint")
        check(!probe.resolution.connection&&probe.resolution.metric.metricId===ch.metrics.find(m=>m.definition.metricKey==="frequency").metricId,"restricted metric lookup")
        equal((await pos(s,d,{keyword:"YB-017"})).length,0,"hidden peer keyword")
        equal((await pos(s,d,{peerId:w17.deviceId})).length,0,"hidden peer id")
        equal((await links(s,d,{peerId:w17.deviceId})).length,0,"hidden peer link filter")
        concealed([info,channels,items,visible,probe],w17.deviceId,w17.deviceCode,w17.serialNumber)
        return {visible:visible.length,counts:[channels.length,items.length],status:probe.resolution.connectionState}
      }
      case "A05":{
        const s=await as("读乙")
        const reverse=await links(s,w17,{direction:"IN"})
        equal(reverse.length,0,"recorder hidden from B")
        const direct=await X(s,15,{deviceId:d.deviceId},404,"TARGET_NOT_FOUND")
        const absent=await X(s,15,{deviceId:uuid()},404,"TARGET_NOT_FOUND")
        equal([direct.reason,direct.violations],[absent.reason,absent.violations],"missing and inaccessible target")
        concealed([direct,reverse],d.deviceId,d.deviceCode)
        const grant=await selected("读乙","读乙另授仪器",[1,8,46,49,51],[d.deviceId])
        const now=await links(s,w17,{direction:"IN"})
        equal(now.length,1,"independent read branches")
        equal(now[0].deviceId,d.deviceId,"new reverse access")
        const known=await links(s,d,{history:true})
        equal(known.length,17,"B and one instrument")
        concealed(known,w7.deviceId,w7.deviceCode)
        return {grant:grant.id,reverse:now[0].connectionId,visible:known.length}
      }
      case "A06":{
        const s=await as("维甲")
        const w=await wireAt(s,d,"CH07"),hidden=await wireAt(admin,d,"CH17")
        const ch=await firstRow(s,d,"CH07")
        const q={deviceId:d.deviceId,intent:"REPLACE",connectionId:w.connectionId,channel:chTarget(ch),pageSize:100}
        const choices=await X(s,27,q)
        check(choices.items.length>0,"no replacement choices")
        equal((await X(s,27,{...q,keyword:next.deviceCode})).total,"0","restricted replacement keyword")
        const target=await ref(s,d)
        const rejected=await X(s,28,{target,...replace(f,w)},[403,404])
        const unrelated=await X(s,28,{target,...disconnect(f,hidden)},[403,404])
        concealed([choices,rejected,unrelated],next.deviceId,next.deviceCode,w17.deviceId,w17.deviceCode,hidden.connectionId)
        const done=await apply(s,28,d,disconnect(f,w))
        const left=await links(admin,d)
        check(left.length===31&&!left.some(x=>x.connectionId===w.connectionId)&&left.some(x=>x.connectionId===hidden.connectionId),"only allowed wire closed")
        return {choices:choices.total,denied:[rejected.reason,unrelated.reason],operation:done.receipt.operationId,remaining:left.length}
      }
      case "A07":
      case "A13":{
        const s=await as("分授"),simulator=await as("模拟")
        const ch=await firstRow(s,d,"CH07"),w=await wireAt(s,d,"CH07")
        const q=await inspect("分授",ch,w)
        const attempt=async allowed=>{
          const inspection=await simulate(simulator,q,allowed)
          concealed(inspection,w7.deviceCode,next.deviceCode,"振弦测温")
          const input={target:await ref(s,d),...replace(f,w)}
          if(!allowed){
            await X(s,28,input,403,"FORBIDDEN")
          }else if(id==="A07"){
            return save(s,28,input)
          }else{
            check((await preview(s,28,input)).previewToken,"expected allowed replacement")
          }
        }
        await attempt(false)
        const g=await selected("分授","完整三台",[1,46,49,50],[d.deviceId,w7.deviceId,next.deviceId])
        const done=await attempt(true)
        if(id==="A07"){
          const entries=await links(admin,d,{history:true,channelId:ch.channelId})
          equal(entries.length,2,"replacement history size")
          check(entries.some(x=>x.connectionId===w.connectionId&&x.validTo===t1)&&entries.some(x=>x.peerId===next.deviceId&&x.validFrom===t1&&!x.validTo),"replacement boundary")
          return {grant:g.id,operation:done.receipt.operationId,closed:w.connectionId,opened:done.rows[0].connection.connectionId}
        }
        const change={expectedVersion:g.version,reason}
        const {value:{preview:p}}=await impact(admin,"RevokeGrant",g.id,change)
        check(p.effectiveRemoved.includes(P[50])&&p.warnings.some(x=>x.includes("失去部分更换组合")),"lost replacement omitted")
        await send("POST","/grants/"+g.id+"/revoke",{...change,previewToken:p.previewToken},admin)
        const current=await view(admin,"/authorization/effective-permissions?kind=SUBJECT_KIND_USER&issuer=identity&subjectId="+f.users["分授"].id)
        check(has(current.access,P[50]),"R41 split permissions disappeared")
        await attempt(false)
        const other=await firstRow(s,d,"CH08")
        for(const context of [q.context.filter(v=>v.name!=="old_peer_id"),q.context.map(v=>v.name==="channel_id"?{...v,value:identifier(other.channelId)}:v)]){
          const bad=await send("POST","/authorization/inspect",{...q,context},simulator,{},400,"INVALID_ARGUMENT")
          concealed(bad.value,w7.deviceCode,next.deviceCode)
        }
        return {revoked:g.id,loss:p.effectiveRemoved,warnings:p.warnings}
      }
      case "A08":{
        const s=await as("空员"),simulator=await as("模拟")
        for(const n of [47,48])await selected("空员","分授"+n,[1,46,n],[u.deviceId])
        let ch=await firstRow(s,u,"AI01")
        const q=query(f.users["空员"],47,u,{intent:{stringValue:"WITH_METRICS"},channel_id:identifier(ch.channelId)})
        await simulate(simulator,query(f.users["空员"],47,u,{intent:{stringValue:"LABEL"},channel_id:identifier(ch.channelId)}),true)
        await simulate(simulator,query(f.users["空员"],48,u,{intent:{stringValue:"LABEL"},channel_id:identifier(ch.channelId),metric_id:identifier(ch.metrics[0].metricId)}),true)
        const one=await apply(s,20,u,update(ch,"UPDATE",new Date(Date.parse(t0)+60000).toISOString(),{
          draft:{name:"模拟量输入",modes:[],parameters:[]},changedFields:["CHANNEL_FIELD_NAME"]}))
        const two=await apply(s,22,u,metricChange(f,[{rowNumber:1,action:"UPDATE",metric:mtTarget(ch.metrics[0]),
          draft:{name:"输入电压"},changedFields:["METRIC_FIELD_NAME"]}],{validFrom:new Date(Date.parse(t0)+120000).toISOString()}))
        ch=await firstRow(s,u,"AI01")
        equal([ch.configuration.name,ch.metrics[0].definition.name],["模拟量输入","输入电压"],"independent grants allow separate changes")
        const input=update(ch,"SWITCH",t1,{draft:{mode:"CUR",modes:[],parameters:[{key:"range",value:"20"}]},
          changedFields:["CHANNEL_FIELD_MODE","CHANNEL_FIELD_PARAMETERS"],endMetrics:[mtTarget(ch.metrics[0])],addMetrics:[metric(f,"current",{metricKey:"signal"})]})
        await simulate(simulator,q,false)
        await X(s,20,{target:await ref(s,u),...input},403,"FORBIDDEN")
        const g=await selected("空员","合并维护",[1,46,47,48],[u.deviceId])
        await simulate(simulator,q,true)
        const result=await apply(s,20,u,input)
        const actual=await firstRow(s,u,"AI01")
        check(actual.configuration.mode==="CUR"&&actual.metrics.length===1&&actual.metrics[0].metricId!==ch.metrics[0].metricId,"mode switch did not replace metric")
        return {grant:g.id,separate:[one.receipt.operationId,two.receipt.operationId],operation:result.receipt.operationId,closed:ch.metrics[0].metricId,opened:actual.metrics[0].metricId}
      }
      case "A09":{
        const parent=await firstRow(admin,u,"BUS1"),second=await firstRow(admin,u,"BUS1-02")
        const stop=update(parent,"DISABLE",t1)
        const end=endMetric(second.metrics[0])
        for(const name of ["配甲","维甲"]){
          const s=await as(name),target=await ref(s,u)
          for(const [i,q] of [[20,stop],[22,end]]){
            const denied=await X(s,i,{target,...q},[403,404])
            concealed(denied,w17.deviceId,w17.deviceCode)
          }
        }
        const full=await as("维全")
        const stopped=await apply(full,20,u,stop)
        const ended=await apply(full,22,u,end)
        const current=await firstRow(admin,u,"BUS1")
        const labelled=await apply(await as("配甲"),20,u,update(current,"UPDATE",t2,{draft:{name:"总线位置甲",modes:[],parameters:[]},changedFields:["CHANNEL_FIELD_NAME"]}))
        const after=await firstRow(admin,u,"BUS1")
        check(!after.configuration.enabled&&after.configuration.name==="总线位置甲","label-only parent operation")
        equal((await links(admin,u)).length,2,"parent changes rewired channels")
        return {operations:[stopped,ended,labelled].map(x=>x.receipt.operationId)}
      }
      case "A10":{
        const s=await as("读甲"),ch=await firstRow(s,d,"CH07")
        const prior=await links(s,d,{channelId:ch.channelId,history:true})
        const reverse=await links(s,w7,{direction:"IN",history:true})
        equal([prior.length,reverse.length,prior[0].connectionId,prior[0].validTo],[1,1,reverse[0].connectionId,t1],"visible prior segment")
        const history=await X(s,30,{deviceId:d.deviceId,channelId:ch.channelId})
        const peerHistory=await X(s,30,{deviceId:w7.deviceId})
        const deviceHistory=await device(s,3,{deviceId:d.deviceId})
        const before=await lookup(s,d,ch,t0),after=await lookup(s,d,ch,t1)
        equal(before.resolution.connection.peerId,w7.deviceId,"visible old sensor")
        equal(after.resolution.connectionState,"关联详情受限","restricted new sensor")
        const leaks=[]
        for(const [source,value] of Object.entries({prior,reverse,history,peerHistory,deviceHistory,before,after})){
          for(const [name,token] of Object.entries({peerId:next.deviceId,code:next.deviceCode,reason:"故障换件",action:"REPLACE"})){
            if(JSON.stringify(value).includes(token))leaks.push(source+"."+name)
          }
        }
        check(leaks.length===0,"replacement exposed "+leaks.join(","))
        await selected("空员","仅查看当前接线",[1,46,49],[d.deviceId,w7.deviceId,next.deviceId])
        const limited=await as("空员")
        equal((await links(limited,d,{channelId:ch.channelId}))[0].peerId,next.deviceId,"P49 sees current")
        await X(limited,26,{deviceId:d.deviceId,history:true},403)
        await X(limited,30,{deviceId:d.deviceId},403)
        await X(limited,33,{deviceId:d.deviceId,channelId:ch.channelId,metricKey:"frequency",at:t0},403)
        await setup(admin,f,"单")
        const temp=(await outputs(admin,u)).find(m=>m.definition.metricKey==="temperature")
        await apply(admin,22,u,endMetric(temp))
        const observed=[]
        for(const name of ["配甲","读甲"]){
          await post(admin,f,name,[],name+"标准查看","group",[42])
          const actor=await as(name),canSee=name==="读甲"
          const q={deviceId:u.deviceId,includeEnded:true}
          const refs=(await X(actor,4,{standardId:f.standards.temperature.standardId,dimension:"METRIC",includeEnded:true,pageSize:100})).references
          const list=await outputs(actor,u,canSee?{includeEnded:true}:{})
          equal(refs.items.some(x=>x.metric?.metricId===temp.metricId),canSee,"X04 ended reference")
          equal(list.some(x=>x.metricId===temp.metricId),canSee,"X17 ended metric")
          if(canSee){
            const detail=await X(actor,17,{...q,metricId:temp.metricId})
            equal(detail.items[0].validTo,t1,"ended metric boundary")
          }else{
            const hidden=await X(actor,17,{...q,metricId:temp.metricId},404)
            const missing=await X(actor,17,{...q,metricId:uuid()},404)
            equal(hidden.reason,missing.reason,"ended ID lookup")
            concealed([refs,list,hidden],temp.metricId)
          }
          observed.push({name,references:refs.metricCount,items:list.length})
        }
        return {prior:prior[0].connectionId,ended:temp.metricId,observed}
      }
      case "A11":{
        const s=await as("维甲"),w=await wireAt(s,d,"CH07")
        const mover=await as("空员")
        await assign(admin,mover.user.id,"独立移组员",[P[1],P[15]],[
          binding(P[1],[idScope("device.item.by_id",[w7.deviceId])]),
          binding(P[15],[idScope("device.item.target_groups",[A]),idScope("device.item.by_id",[w7.deviceId])])
        ])
        const move=async joining=>equal((await change(mover,A,joining,[await get(admin,w7.deviceId)])).counts.success,1,"membership change")
        const observed=[]
        for(const permanent of [false,true]){
          if(permanent){
            await move(true)
            await selected("维甲","独立维护资格",[1,8,46,49,50,51],[d.deviceId,w7.deviceId])
          }
          const ticket=body(await preview(s,28,{target:await ref(s,d),...disconnect(f,w)}))
          await move(false)
          const denied=await X(s,29,ticket,[403,404,409])
          await gap(ticket.operationId)
          const back=await firstRow(s,d,"CH07")
          const history=await X(s,30,{deviceId:d.deviceId,channelId:w.channelId})
          equal(Boolean(back.connection),permanent,"new request respects independent source")
          equal(JSON.stringify(history).includes(w7.deviceId),permanent,"reopened history respects membership")
          if(!permanent)concealed([back,denied,history],w7.deviceId,w7.deviceCode)
          equal((await wireAt(admin,d,"CH07")).connectionId,w.connectionId,"membership changed wire")
          observed.push({permanent,denied:denied.reason,visible:Boolean(back.connection)})
        }
        return {connection:w.connectionId,observed}
      }
      case "A12":{
        const first=f.users["维全"].grant
        const original=await changeGrant(admin,first,{validity:{validFrom:first.validFrom,validUntil:future(86400)}})
        const second=await post(admin,f,"维全",[A,B],"第二完整来源")
        const extension=(await impact(admin,"ReplaceGrant",original.id,{expectedVersion:original.version,validity:{validFrom:original.validFrom,validUntil:future(172800)},reason})).value.preview
        equal([extension.effectiveAdded,extension.effectiveRemoved],[[],[]],"time-only grant extension")
        const one=(await impact(admin,"RevokeGrant",original.id,{expectedVersion:original.version,reason})).value.preview
        check(!one.effectiveRemoved.includes(P[50])&&one.warnings.some(v=>v.includes("来源减少")),"alternative source missing")
        const both=(await impact(admin,"BatchRevokeGrants","",{items:[original,second].map(g=>({id:g.id,expectedVersion:g.version})),reason})).value.preview
        check(both.effectiveRemoved.includes(P[46])&&both.effectiveRemoved.includes(P[50]),"joint loss hidden")
        // Narrow only the spare sensor. Both the host and the installed
        // sensor retain all their grants, and the complete A+B role survives.
        const codes=[P[1],P[46],P[49],P[50]]
        const team=await role(admin,"第七路替换组",codes)
        const branch=ids=>draft(team,codes.map(code=>binding(code,[idScope("device.item.by_id",ids)])))
        const pair=[d.deviceId,w7.deviceId]
        const partial=await grant(admin,subject(f.users["维全"].id),branch([...pair,next.deviceId]))
        const narrowed=(await impact(admin,"ReplaceGrant",partial.id,{expectedVersion:partial.version,draft:branch(pair),reason})).value.preview
        check(!narrowed.effectiveRemoved.includes(P[50])&&narrowed.warnings.some(v=>v.includes(P[50])&&v.includes("来源减少")),
          "replacement source reduced with other complete sources retained")
        const roleZ=await role(admin,"只看空组",[P[1],P[46]])
        const proposed=draft(roleZ,[P[1],P[46]].map(code=>byGroup(code,[Z])))
        const recipient=subject(f.users["空员"].id)
        const empty=(await impact(admin,"CreateGrant","",{subject:recipient,draft:proposed,reason})).value.preview
        check(!empty.effectiveAdded.includes(P[46]),"empty group announced current access")
        await grant(admin,recipient,proposed)
        const s=await as("空员")
        await X(s,15,{deviceId:u.deviceId},404)
        const membership=(await device(admin,23,{groupId:Z,joining:true,items:[target(await get(admin,u.deviceId))]})).preview
        const affected=membership.items[0].affectedActions
        check(affected.includes(P[1])&&affected.includes(P[46]),"group preview missing affected access")
        equal((await batch(admin,24,membership)).counts.success,1,"entered Z")
        await summary(s,u)
        return {retained:one.warnings,removed:both.effectiveRemoved,narrowed:narrowed.warnings,empty:empty.warnings,affected,entered:u.deviceId}
      }
      case "A14":{
        let s=await as("空员")
        const q={deviceId:u.deviceId},codes=[P[1],P[46]]
        let r=await role(admin,"按组巡查",[P[1]])
        const proposal=(numbers,extra={})=>draft(r,numbers.map(code=>byGroup(code,[A])),extra)
        let g=await grant(admin,subject(s.user.id),proposal([P[1]]))
        const denied=()=>X(s,15,q,403,"FORBIDDEN")
        await denied()
        const ids=[]
        for(let i=0;i<2;i++){
          if(i){
            r=await config(admin,r,[P[1]])
            await denied()
          }
          r=await config(admin,r,codes)
          ids.push(r.associations[P[46]])
          await denied()
          g=await changeGrant(admin,g,{draft:proposal(codes)})
          await summary(s,u)
        }
        check(ids[0]!==ids[1],"permission generation was reused")
        g=await state(admin,g,"Suspend")
        await denied()
        g=await state(admin,g,"Resume")
        await summary(s,u)
        const userPath="/users/"+s.user.id
        const disabled=(await send("POST",userPath+"/disable",{expectedVersion:(await view(admin,userPath)).user.version},admin)).value.user
        await X(s,15,q,401,"SESSION_INVALID")
        await commit(admin,"EnableUser","POST",userPath+"/enable",s.user.id,{expectedVersion:disabled.version})
        await X(s,15,q,401,"SESSION_INVALID")
        s=await as("空员")
        await summary(s,u)
        r=(await commit(admin,"DisableRole","POST","/roles/"+r.id+"/disable",r.id,{expectedVersion:r.version,reason})).value.role
        await denied()
        await commit(admin,"EnableRole","POST","/roles/"+r.id+"/enable",r.id,{expectedVersion:r.version,reason})
        await summary(s,u)
        const deadline=future(4)
        g=await changeGrant(admin,g,{validity:{validFrom:g.validFrom,validUntil:deadline}})
        await summary(s,u)
        await wait(Math.max(0,Date.parse(deadline)-Date.now()+80))
        await denied()
        const later=await role(admin,"未来采集查看",codes)
        const futureGrant=await grant(admin,subject(s.user.id),draft(later,codes.map(code=>byGroup(code,[A])),{validFrom:future(3600)}))
        await denied()
        await state(admin,futureGrant,"Revoke")
        const fresh=await post(admin,f,"空员",[A],"通道维护","group",[1,46,47])
        const ticket=body(await preview(s,20,{target:await ref(s,u),...changeChannel(f,channel("CH01"))}))
        await state(admin,fresh,"Suspend")
        await X(s,21,ticket,403,"FORBIDDEN")
        await gap(ticket.operationId)
        equal((await pos(admin,u)).length,0,"stale ticket created a position")
        return {generations:ids,disabled:disabled.id,expiration:deadline,future:futureGrant.id,denied:ticket.operationId}
      }
      case "A15":{
        const key=idScope("device.item.by_id",[w17.deviceId])
        for(const name of ["维甲","空员"])await assign(admin,f.users[name].id,name+"成员维护",[P[1],P[15]],[
          binding(P[1],[key]),binding(P[15],[idScope("device.item.target_groups",[A]),key])
        ])
        const holder=await as("维甲"),operator=await as("空员")
        const getPeer=()=>get(admin,w17.deviceId)
        // The direct P01 grant reveals the device. Only P46 is outside A.
        const denied=()=>X(holder,15,{deviceId:w17.deviceId},403,"FORBIDDEN")
        await denied()
        const before=await getPeer()
        const blocked=await change(holder,A,true,[before])
        equal([blocked.counts.failed,blocked.items[0].reasonCode],[1,"SELF_OPERATION_FORBIDDEN"],"self referenced membership")
        await denied()
        equal((await change(operator,A,true,[before])).counts.success,1,"independent join")
        const during=await summary(holder,w17)
        equal((await change(operator,A,false,[await getPeer()])).counts.success,1,"independent leave")
        await denied()
        const after=await getPeer()
        equal(after.version,before.version,"group mutation rewrote device profile")
        equal((await links(admin,w17,{direction:"IN"})).length,0,"membership created a wire")
        return {blocked:blocked.items[0].reasonCode,deviceVersion:after.version,joined:during.target.device.expectedMembershipVersion,left:after.membershipVersion}
      }
      case "A16":{
        const simulator=await as("模拟"),security=await as("安全审"),authorization=await as("授权审")
        const ch=await firstRow(admin,d,"CH07"),w=await wireAt(admin,d,"CH07")
        const before=await rows("SELECT count(*)::int n FROM device_acquisition_events")
        const outcomes=[]
        for(const name of ["维甲","维全"]){
          const result=await simulate(simulator,await inspect(name,ch,w,false),name==="维全")
          concealed(result,next.deviceCode,w7.deviceCode,"故障换件","振弦测温")
          outcomes.push(result.decision)
        }
        equal(await rows("SELECT count(*)::int n FROM device_acquisition_events"),before,"R42 wrote a business change")
        const operationId=w.start.operationId
        const [assignment]=await rows("SELECT request_id,client_request_id FROM audit_logs WHERE grant_id=$1 AND category='AUTHORIZATION' AND result='SUCCESS' ORDER BY occurred_at LIMIT 1",[f.users["维全"].grant.id])
        check(assignment?.request_id&&assignment.client_request_id,"grant audit correlation unavailable")
        const correlation={requestId:assignment.request_id,clientRequestId:assignment.client_request_id}
        const business=auditPath("SECURITY",{operationId}),permission=auditPath("AUTHORIZATION",correlation)
        const first=await view(security,business),second=await view(authorization,permission)
        equal(first.total,"1","security audit event count")
        equal(second.total,"1","role assignment audit count")
        equal(first.events[0].action,P[50],"wrong business audit action")
        equal(second.events[0].clientRequestId,correlation.clientRequestId,"assignment client correlation")
        for(const [s,own,other,denied] of [[security,first,second,permission],[authorization,second,first,business]]){
          const detail=await view(s,"/authorization/audits/"+own.events[0].id)
          concealed([own,detail],"故障换件","振弦测温",w7.deviceCode,next.deviceCode,w7.deviceId,next.deviceId)
          await view(s,denied,403)
          await view(s,"/authorization/audits/"+other.events[0].id,[403,404])
        }
        for(const s of [simulator,security,authorization]){
          await device(s,2,{deviceId:d.deviceId},403)
          await X(s,26,{deviceId:d.deviceId},403)
          await X(s,30,{deviceId:d.deviceId},403)
          await X(s,34,{operationId},403)
        }
        return {outcomes,operationId,correlation,businessAudit:first.events[0].id,grantAudit:second.events[0].id}
      }
      case "A17":{
        const s=await as("空员"),idOnly=idScope("device.item.by_id",[u.deviceId])
        const self=[P[1],P[2],P[46]]
        await assign(admin,s.user.id,"本人实物配置",self,self.map(code=>binding(code,[scope("device.item.created_by_me")])))
        const own=await register(s,"CJ-005",f.types["数据采集仪"])
        await summary(s,own)
        await X(s,15,{deviceId:u.deviceId},404)
        const codes=[P[1],P[46]],r=await role(admin,"指定实物且在野外组",codes)
        const group=idScope("device.item.by_group",[A])
        const invalid=draft(r,[binding(P[1],[idOnly,group]),binding(P[46],[idScope("device.item.target_groups",[A])])])
        await impact(admin,"CreateGrant","",{subject:subject(s.user.id),draft:invalid,reason},400,"INVALID_ARGUMENT")
        const g=await grant(admin,subject(s.user.id),draft(r,codes.map(code=>binding(code,[idOnly,group]))))
        await summary(s,own)
        await summary(s,u)
        await X(s,15,{deviceId:d.deviceId},404)
        equal((await change(admin,A,false,[await get(admin,u.deviceId)])).counts.success,1,"owner removed designated target")
        await X(s,15,{deviceId:u.deviceId},404)
        await summary(s,own)
        return {creator:s.user.id,own:own.deviceId,grant:g.id,removed:u.deviceId}
      }
      case "A18":{
        const successor=await as("接任人"),ch=await firstRow(admin,d,"CH07")
        const req=update(ch,"UPDATE",t2,{draft:{name:"交接核验",modes:[],parameters:[]},changedFields:["CHANNEL_FIELD_NAME"]})
        const ticket=body(await preview(admin,20,{target:await ref(admin,d),...req}))
        writeFileSync(out+"/transfer-ready",admin.user.id+"\n"+successor.user.id+"\n")
        const deadline=Date.now()+90000
        while(!existsSync(out+"/transfer-done")&&Date.now()<deadline)await wait(200)
        check(existsSync(out+"/transfer-done"),"administrator transfer timed out")
        for(const s of [admin,successor])await X(s,21,ticket,401,"SESSION_INVALID")
        const prior=await login(),owner=await as("接任人")
        const after=await mine(owner),former=await mine(prior)
        check(extra.every(code=>has(after,code))&&!extra.some(code=>has(former,code)),"transferred administrator actions")
        for(const code of extra.slice(4)){
          equal(after.actions.find(x=>x.code===code).decision,"DECISION_ALLOW_ALL","owner full scope "+code)
        }
        equal((await links(owner,d)).length,32,"owner complete connection set")
        await X(prior,15,{deviceId:d.deviceId},403)
        await X(prior,21,ticket,403)
        await X(owner,21,ticket,409,"PREVIEW_STALE")
        await gap(ticket.operationId)
        equal((await firstRow(owner,d,"CH07")).version,ch.version,"transferred ticket modified a channel")
        const holders=await rows("SELECT g.user_id FROM grants g JOIN roles r ON r.id=g.role_id WHERE g.status='ACTIVE' AND r.code='identity.super_admin'")
        equal(holders.map(x=>x.user_id),[owner.user.id],"unique administrator")
        const events=await view(owner,auditPath("AUTHORIZATION",{action:"TransferAdmin"}))
        check(events.events.some(x=>x.reason==="ADMIN_TRANSFERRED"&&x.targetId===owner.user.id),"administrator handover audit")
        return {previous:prior.user.id,successor:owner.user.id,operation:ticket.operationId,transferAudit:events.events[0].id}
      }
      default:throw Error("authorization scenario missing "+id)
    }
  }
}
