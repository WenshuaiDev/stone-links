import {start,download,all,assign} from "./client.mjs"
import {randomUUID as uuid} from "node:crypto"
import {readFileSync,writeFileSync} from "node:fs"
import {check,login,rows,run,send} from "../../support/http.mjs"
import {subject,grant,draft,role,state} from "../../support/access.mjs"
import {out,device,detail,equal,filter,seed,change,get,list,target,confirm,batch,item,file,save,upload,count,wait,ok,rejected,byGroup} from "./client.mjs"
import {methods} from "./contract.mjs"

let directType
const profile=(deviceCode,{manufacturer,...extra}={})=>({name:"临时设备",direct:{typeId:directType,manufacturer},deviceCode,...extra})
const patch=values=>({...values,changedFields:Object.keys(values).map(k=>"DEVICE_FIELD_"+k.replace(/[A-Z]/g,c=>"_"+c).toUpperCase())})
const pending="DEVICE_STATUS_PENDING"
const register=async(s,input)=>{
 const {preview}=await device(s,4,{input})
 const body=confirm(preview,{confirmDuplicate:preview.duplicate})
 const result=await device(s,5,body)
 return {...result,body}
}
const transition=async(s,i,ds,options={})=>{
 const {preview}=await device(s,i,{items:ds.map(target),...options})
 return batch(s,i+1,preview)
}
const verify=async(f)=>{
 const {z,full,ids,A,B,svc}=f
 const session=(await send("GET","/auth/me",undefined,z)).value.session
 const initial=await device(z,1,{filter:filter({groupIds:[A,B]})},200,null,{revision:session.accessRevision})
 equal(initial.total,"3","U06 group union")
 equal(initial.items.map(r=>r.deviceId).sort(),ids.slice(0,3).sort(),"U06 exact IDs")
 const inspector=await login("devsimulate")
 for(const [i,id] of ids.entries()){
  const row=initial.items.find(d=>d.deviceId===id)
  for(const [key,allowed] of [["read",i!==3],["update",i<2],["export",i===1||i===2]]){
   equal(key==="read"?!!row:!!row?.allowedActions.includes(item(key)),allowed,"A14 listed "+key)
   const q={subject:subject(svc.devzhang),permissionCode:item(key),targetRef:{domain:"device.item",id}}
   const {inspection}=(await send("POST","/authorization/inspect",q,inspector)).value
   equal(inspection.decision,"INSPECTION_DECISION_"+(allowed?"ALLOW":"DENY"),"A14 "+key)
   detail("A14",{device:id,key,allowed,decision:inspection.decision})
  }
 }
 for(const id of [ids[3],uuid()])await device(z,2,{deviceId:id},404,"TARGET_NOT_FOUND")
 await device(z,3,{deviceId:ids[1]},403,"FORBIDDEN")
 const d3=await get(z,ids[2])
 await device(z,6,{target:target(d3),input:patch({name:"临时设备"})},403,"FORBIDDEN")
 await device(z,1,{filter:filter({groupIds:[f.C]})},400,"INVALID_ARGUMENT")
 equal((await list(z,{keyword:"00001"})).total,"1","serial literal")
 equal((await list(z,{keyword:"%"})).total,"0","wildcard is literal")
 const restricted=await login("devgroups")
 const group=(await device(restricted,17,{groupId:A}))
 check(!Object.hasOwn(group.group,"visibleCount")&&!group.items.length,"G02 no member count")
 equal((await device(full,16)).total,"3","G01")
 equal((await device(z,25)).items.map(x=>x.groupId).sort(),[A,B].sort(),"filter group labels")
 const options=await device(full,22,{joining:true,groupId:f.C})
 equal(options.devices.map(x=>x.deviceId).sort(),ids.toSorted(),"membership options")
 console.log("A14 U06 U08 G01 G02 12 decisions, allowed actions, visible IDs and counts match")
}

async function accessChange({z,full,ids,A,B}){
 const [,id,,spare]=ids
 const before=await get(z,id)
 const old=(await device(z,6,{target:target(before),input:patch({name:"不能保存"})})).preview
 const once=await change(full,B,true,[before])
 equal(once.counts.skipped,1,"G06 already in B")
 const removed=await change(full,A,false,[before])
 equal(removed.counts.success,1,"remove A")
 const progress=await device(full,37,{batchId:removed.batchId})
 equal(progress.batch.items[0].deviceId,id,"membership results")
 await device(z,7,confirm(old),403,"FORBIDDEN")
 let after=await get(z,id)
 check(!after.allowedActions.includes(item("update"))&&after.allowedActions.includes(item("export")),"G08 edit gone export remains")
 equal(after.version,before.version,"no profile change")
 equal((await change(full,A,false,[after])).counts.skipped,1,"G06 absent")
 await change(full,A,true,[await get(full,spare)])
 equal((await list(z)).items.filter(r=>r.allowedActions.includes(item("update"))).map(r=>r.deviceId).sort(),[ids[0],spare].sort(),"G07 edit set")
 await change(full,B,false,[after])
 await device(z,2,{deviceId:id},404,"TARGET_NOT_FOUND")
 await change(full,A,false,[await get(full,spare)])
 await change(full,A,true,[await get(full,id)])
 await change(full,B,true,[await get(full,id)])
 const events=await device(full,3,{deviceId:id})
 check(events.items.some(e=>e.batchId===removed.batchId&&e.eventType==="LEAVE"),"U10 history")
 console.log("G06 G07 G08 U10 post-transfer old confirmation refused; one source retained, then none")
}

async function groups({full,A,admin,ids}){
 const creator=await login("devcreate")
 const create={name:" 观测一组 ",operationId:uuid()}
 const {receipt}=await device(creator,18,create)
 const groupId=receipt.targetId
 await device(creator,16,{},403,"FORBIDDEN")
 equal((await device(creator,40,{operationId:create.operationId})).receipt.targetId,groupId,"only creator receipt")
 await device(await login("devnone"),40,{operationId:create.operationId},403,"FORBIDDEN")
 await device(admin,40,{operationId:create.operationId},404,"TARGET_NOT_FOUND")
 const collision=await device(full,18,{...create,operationId:uuid(),name:"观测一组"},409)
 equal(collision.detailCode,"GROUP_NAME_TAKEN","group name conflict")
 const update={groupId,expectedVersion:"1",name:"观测二组",description:"描述",operationId:uuid()}
 const saved=await device(full,19,update)
 equal(saved.group.version,"2","group version")
 equal((await device(full,39,{operationId:update.operationId})).receipt.targetId,groupId,"group receipt")
 await device(full,19,{...update,name:"过期",operationId:uuid()},409,"VERSION_CONFLICT")
 await device(full,20,{groupId:A,expectedVersion:"1",expectedMemberRevision:"3"},409)
 const {preview}=await device(full,20,{groupId,expectedVersion:"2",expectedMemberRevision:"1"})
 await device(full,21,confirm(preview))
 await device(full,17,{groupId},404,"TARGET_NOT_FOUND")
 const next=(await device(full,18,{...create,name:"观测二组",operationId:uuid()})).receipt
 check(next.targetId!==groupId,"G05 no ID reuse")
 const fresh={groupId:next.targetId,joining:true}
 await device(full,22,fresh,404,"TARGET_NOT_FOUND")
 const available=await device(admin,22,fresh)
 check(available.devices.some(d=>d.deviceId===ids[3]),"new group and another operator's device")
 equal((await change(admin,next.targetId,true,[await get(admin,ids[3])])).counts.success,1,"managed join")
 equal((await change(admin,next.targetId,false,[await get(admin,ids[3])])).counts.success,1,"managed leave")
 console.log("G01 G04 G05 group version, stable ID, occupied and deleted groups")
}

async function lifecycle({full,z}){
 const reason="模拟退役"
 for(const invalid of [{status:"DEVICE_STATUS_ENABLED"},{name:" "},{name:"名".repeat(101)},{typeName:" "},{typeName:"类".repeat(65)},{deviceCode:"-a"},{status:pending}])
  await device(full,4,{input:profile("x",invalid)},400,"INVALID_ARGUMENT")
 const codeTaken=await device(full,4,{input:profile(" cj-001 ")},409)
 equal(codeTaken.detailCode,"CODE_TAKEN","U03 collision")
 const malformed=await device(full,4,{input:profile("BAD-STATUS")})
 await device(full,5,{...confirm(malformed.preview),status:"DEVICE_STATUS_ENABLED"},400,"INVALID_ARGUMENT")
 equal(await count("select count(*) n from devices where device_code='BAD-STATUS'"),0,"U11 no status injection")
 const data=profile(" mo-1 ",{name:"名".repeat(100),manufacturer:"可清空"})
 const {device:d,body}=await register(full,data)
 equal(d.deviceCode,"MO-1","normalized code")
 equal((await device(full,5,body)).device.deviceId,d.deviceId,"U01 replay")
 await device(full,5,{...body,operationId:uuid()},409)
 await device(full,5,{...body,previewToken:uuid()},409)
 equal((await device(full,38,{operationId:body.operationId})).receipt.targetId,d.deviceId,"C07 lookup")
 await device(z,38,{operationId:body.operationId},404)
 const edit={input:patch({deviceCode:"MO-2",name:"临时设备",remark:"备注",directManufacturer:""}),target:target(d)}
 const changed=await device(full,7,confirm((await device(full,6,edit)).preview))
 const next=changed.device
 check(next.deviceId===d.deviceId&&next.version==="2"&&!next.manufacturer,"U09 edit")
 await device(full,6,edit,409,"VERSION_CONFLICT")
 await device(full,6,{...edit,target:target(next)},400)
 const x=(await register(full,profile("MO-1"))).device
 const pendingDelete=await transition(full,14,[x])
 equal(pendingDelete.counts.success,1,"U15 delete")
 await device(full,2,{deviceId:x.deviceId},404)
 const reused=(await register(full,profile("MO-1"))).device
 check(reused.deviceId!==x.deviceId,"deleted id not reused")
 const retired=(await transition(full,12,[reused],{reason}))
 equal(retired.counts.success,1,"U14 direct retirement")
 const start=await transition(full,8,[next,await get(full,reused.deviceId)])
 equal([start.counts.success,start.counts.failed],[1,1],"mixed enable")
 const first=(await device(full,2,{deviceId:d.deviceId})).detail
 check(first.firstEnabledAt&&first.device.status==="DEVICE_STATUS_ENABLED","U11 first enable")
 equal((await transition(full,12,[first.device],{reason})).counts.failed,1,"U13 cannot retire enabled")
 for(const i of [10,8,10])equal((await transition(full,i,[await get(full,d.deviceId)])).counts.success,1,"U12 state")
 const stopped=(await device(full,2,{deviceId:d.deviceId})).detail
 equal(first.firstEnabledAt,stopped.firstEnabledAt,"U12 first time unchanged")
 equal((await device(full,6,{target:target(stopped.device),input:patch({deviceCode:"NO"})},409)).detailCode,"CODE_LOCKED","locked code")
 await device(full,12,{items:[target(stopped.device)],reason:" "},400)
 equal((await transition(full,12,[stopped.device],{reason})).counts.success,1,"U13 retire disabled")
 const terminal=(await device(full,2,{deviceId:d.deviceId})).detail
 equal(terminal.retireReason,reason,"retire reason")
 for(const i of [8,10,12,14])equal((await transition(full,i,[terminal.device],i===12?{reason}:{})).counts.failed,1,"U14 terminal state")
 await device(full,4,{input:profile("MO-2")},409,"STATE_CONFLICT")
 const history=await device(full,3,{deviceId:d.deviceId})
 equal(history.items.map(x=>x.eventType),["RETIRE","DISABLE","RE_ENABLE","DISABLE","FIRST_ENABLE","UPDATE","REGISTER"],"U10 exact history")
 const reserved=(await register(full,profile("DEV-00000001"))).device
 const a=(await register(full,profile(undefined))).device
 const b=(await register(full,profile(undefined))).device
 check(a.deviceCode!==reserved.deviceCode&&a.deviceCode!==b.deviceCode,"U04 auto")
 const input=profile(undefined,{manufacturer:"厂商甲",serialNumber:"00001"})
 const duplicate=(await device(full,4,{input})).preview
 check(duplicate.duplicate&&duplicate.matches.length===1,"U05 duplicate")
 await device(full,5,confirm(duplicate),409,"STATE_CONFLICT")
 for(const v of [{manufacturer:""},{serialNumber:""},{serialNumber:"1"},{manufacturer:"厂商乙"}])check(!(await device(full,4,{input:profile(undefined,{manufacturer:"厂商甲",serialNumber:"00001",...v})})).preview.duplicate,"U05 non-duplicates")
 console.log("U02–U05 U09–U15 C07 validation, identity, version conflicts, lock, transitions and history")
}

async function imports({registrar:reg,full}){
 save("template",(await device(reg,26)).workbook)
 for(const f of ["old-seven","empty","wrong","external","macro","hidden","large","encrypted","merged","bad-column","extra-sheet"])await device(reg,27,file(f),400)
 for(const binary of [Buffer.alloc(64),Buffer.alloc(200,1)])await device(reg,27,{fileName:"broken.xlsx",contentBase64:binary.toString("base64")},400)
 await device(reg,27,{fileName:"oversize.xlsx",contentBase64:Buffer.alloc(2097153,17).toString("base64")},413,"PAYLOAD_TOO_LARGE")
 for(const f of ["illegal","number"]){
  const {preview}=await device(reg,27,file(f))
  check(preview.counts.failed>0&&preview.counts.ready===1&&preview.items[0].rowNumber===2,"B07 "+f)
 }
 const {preview}=await device(reg,27,file("mixed"))
 equal([preview.counts.ready,preview.counts.duplicate,preview.counts.failed],[1,1,2],"B08 mix")
 const {batchId}=preview
 const rows=await device(reg,28,{batchId,problem:"DUPLICATE"})
 equal(rows.items.map(x=>x.rowNumber),[3],"D28 problem")
 const x=await batch(reg,29,preview,{confirmedRowNumbers:[3]})
 equal([x.counts.success,x.counts.failed],[2,2],"B08 outcome")
 save("failures",(await device(reg,31,{batchId})).workbook)
 await device(full,30,{batchId},404)
 equal((await upload(reg,"fixed")).counts.success,2,"B11 corrected")
 for(const k of [1,2]){
  const r=await upload(reg,"pairs"+k,k===1?[2]:[2,3])
  equal([r.counts.success,r.counts.skipped],[k,2-k],"B09 siblings")
 }
 const pair=(await device(reg,27,file("pairs3"))).preview
 await register(full,profile(undefined,{manufacturer:"同厂商3",serialNumber:"001"}))
 const stale=await batch(reg,29,pair,{confirmedRowNumbers:[2,3]})
 equal(stale.counts.failed,2,"B09 external change")
 console.log("B06 B07 B08 B09 B11 template, file checks, duplicate confirmations, failure-only workbook")
}

async function exportsCheck({z,ids,A,B,full}){
 const selection={selection:{deviceIds:ids.slice(0,3)}}
 const matched={filter:filter({groupIds:[A,B]})}
 const membership=(await device(full,23,{items:[target(await get(full,ids[3]))],groupId:A,joining:true})).preview
 const command=confirm(membership,{batchId:membership.batchId})
 for(const extra of [{joining:false},{groupId:B},{items:[target(await get(full,ids[1]))]}]){
  await device(full,24,{...command,...extra},400,"INVALID_ARGUMENT")
 }
 equal(await count("select count(*) n from device_group_members where device_id=$1",[ids[3]]),0,"B04 overridden membership")
 const e=await device(z,32,selection)
 equal([e.eligibleCount,e.preview.items[0].reasonCode],[2,"FORBIDDEN"],"E01 reject D1")
 await device(z,33,confirm(e.preview,{confirmedDeviceIds:ids.slice(0,3)}),409)
 const chosen=await start(z,selection,ids.slice(1,3))
 const projected=await start(z,matched)
 await download(z,chosen,"selection")
 await download(z,projected,"filter")
 const {exportId}=chosen
 for(const other of [full,await login("devzhang")]){
  await device(other,35,{exportId,part:1},404,"TARGET_NOT_FOUND")
  await device(other,34,{exportId},404,"TARGET_NOT_FOUND")
 }
 await device(z,35,{exportId,part:chosen.parts+1},400)
 const cancel={exportId,operationId:uuid()}
 await device(z,36,cancel)
 await device(z,36,cancel)
 const closed=(await device(z,34,{exportId})).job
 check(closed.status==="CANCELLED"&&!closed.reasonCode,"E06 explicit cancellation mislabeled")
 await device(z,35,{exportId,part:1},409)
 await change(full,B,true,[await get(full,ids[3])])
 await download(z,projected,"filter")
 await change(full,B,false,[await get(full,ids[3])])
 await change(full,B,false,[await get(full,ids[2])])
 await device(z,35,{exportId:projected.exportId,part:1},409)
 await change(full,B,true,[await get(full,ids[2])])
 await device(z,35,{exportId:projected.exportId,part:1},409)
 const zero=await device(z,32,{filter:filter({keyword:"无匹配XYZ"})})
 equal(zero.eligibleCount,0,"E08 empty")
 console.log("E01 E02 E03 E05 E06 E07 E08 no expansion or lost-target reuse, owner, bounds, cancel and empty")
}

async function swap({admin,svc,ids,A,B}){
 const commands=[item("read"),item("export")],grants=[]
 for(const [group,label] of [[A,"甲"],[B,"乙"]]){
  grants.push(await assign(admin,svc.devread,"交换来源"+label,commands,[all(item("read")),byGroup(item("export"),[group])]))
 }
 const actor=await login("devread")
 const selected=[ids[0],ids[2]]
 const request={selection:{deviceIds:selected}}
 const original=await start(actor,request,selected)
 const swap=async()=>rows(`UPDATE device_group_members SET group_id=CASE WHEN group_id=$1::uuid THEN $2::uuid ELSE $1::uuid END
  WHERE device_id=ANY($3::uuid[]) AND group_id IN ($1,$2)`,[A,B,selected])
 // Change both owner relationships atomically so there is no point at which
 // either the union of IDs or the union of grants changes.
 await swap()
 equal((await device(actor,32,request)).eligibleCount,2,"E04 both still eligible")
 await device(actor,35,{exportId:original.exportId,part:1},409)
 await swap()
 await device(actor,35,{exportId:original.exportId,part:1},409)
 const one=await start(actor,{selection:{deviceIds:[ids[0]]}},[ids[0]])
 await state(admin,grants[1],"Revoke")
 equal((await device(actor,34,{exportId:one.exportId})).job.status,"READY","E04 unrelated grant loss")
 await device(actor,35,{exportId:one.exportId,part:1})
 console.log("E04 unrelated revoked source does not block delivery")
 console.log("E04 same target and grant sets, original source lost per device")
}

async function protocol({full,ids}){
 for(const direct of [false,true]){
  const options={direct}
  await device(full,1,{},401,"SESSION_INVALID",{direct,headers:{Authorization:"Bearer test.invalid"}})
  await device(full,1,{},200,null,options)
  await device(full,4," ".repeat(16385),413,"PAYLOAD_TOO_LARGE",options)
  await device(full,27," ".repeat(3*1024*1024+1),413,"PAYLOAD_TOO_LARGE",options)
  await device(full,1," ".repeat(262145),413,"PAYLOAD_TOO_LARGE",options)
  for(const x of ["{",'{"page":1,"page":2}',{page:null},{secret:"bad"}])await device(full,1,x,400,"INVALID_ARGUMENT",options)
  await device(full,2,{},400,"INVALID_ARGUMENT",{direct,qs:"?deviceId="+ids[0]+"&deviceId="+ids[0]})
  for(const [headers,status] of [[{"Content-Type":"application/json"},415],[{"Content-Encoding":"gzip"},415],[{Cookie:undefined},401],[{"X-Client-Request-Id":undefined},400],[{"X-CSRF-Token":undefined},403],[{Origin:"https://other.invalid"},403]])await device(full,1,{},status,null,{direct,headers})
 }
 const {exerciseMethods}=await import("./acquisition-seed.mjs")
 await exerciseMethods(await login())
 const requests=[],ordinary=await login("devnone")
 const {session}=(await send("GET","/auth/me",undefined,ordinary)).value
 check(!session.permissions.some(code=>code.startsWith("device.")),"no implicit device grant for ordinary signup")
 for(let i=1;i<=148;i++){
  const sample=ok.get(i)
  check(sample,"missing D"+i+" "+methods[i].name)
  requests.push(sample)
  await device(ordinary,i,sample.input,403,"FORBIDDEN")
 }
 equal(rejected.size,148,"all 148 denied")
 writeFileSync(out+"/requests.json",JSON.stringify(requests))
 equal(await count("select count(*) n from device_events e where (select count(*) from audit_logs a where a.operation_id=e.operation_id and a.target_id=e.device_id and a.request_id=e.request_id::text and a.result='SUCCESS')<>1"),0,"V07 success audit count")
 equal(await count("select count(*) n from audit_logs where source='MODULE' and change_summary::text ~ '00001|previewToken|contentBase64|厂商甲'"),0,"V07 sensitive audit")
 console.log("V04 V05 V07 148 successful and 148 denied methods, direct and TLS negative checks, event correlation")
}

async function invalidate({full,z,admin,zg,B,A,svc}){
 const job=await start(z,{filter:filter()})
 const another=await role(admin,"等价来源",[item("read"),item("export")])
 await grant(admin,subject(svc.devzhang),draft(another,[byGroup(item("read"),[A,B]),byGroup(item("export"),[B])]))
 await state(admin,zg,"Revoke")
 await device(z,35,{exportId:job.exportId,part:1},409)
 const old=await start(z,{filter:filter()})
 await send("POST","/auth/logout",{},z)
 await wait(4600)
 equal(await count("select count(*) n from device_export_jobs where id=$1 and status='CANCELLED'",[old.exportId]),1,"E05 idle session revoked")
 await device(full,35,{exportId:old.exportId,part:1},404)
 console.log("E04 E05 old source lost despite equivalent grant; passive logout cancellation")
}
await run(async()=>{
 const {accessChecks,auditChecks,seedCatalogMatrix}=await import("./catalog-access.mjs")
 const {linkChecks,seven,selectionExamples,scaleVisibility}=await import("./links.mjs")
 const stage=process.argv[2]
 const sample=out+'/walkthrough.json'
 if(stage==='matrix'||stage==='visibility'){
  const f={...JSON.parse(readFileSync(sample)),admin:await login(),full:await login('devfull'),registrar:await login('devregister')}
  if(stage==='visibility') return scaleVisibility(f,true)
  await seedCatalogMatrix(f)
  await selectionExamples(f)
  return
 }
 const f=await seed()
 if(stage==="coexist")return
 directType=f.types.应变计.typeId
 if(stage==="seed"){
  const {A,B,C,ids}=await seven(f)
  writeFileSync(sample,JSON.stringify({sevenData:{A,B,C,ids},types:{计:f.types.计},svc:{devfull:f.svc.devfull}}))
  return
 }
 const {materialChecks}=await import("./material.mjs")
 const {effectChecks}=await import("./link-effects.mjs")
 const {catalogChecks}=await import("./catalog.mjs")
 for(const part of [verify,exportsCheck,swap,accessChange,groups,lifecycle,imports,linkChecks,catalogChecks,materialChecks,accessChecks,auditChecks,effectChecks,protocol,invalidate])await part(f)
})
