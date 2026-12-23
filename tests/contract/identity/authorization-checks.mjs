import {randomUUID} from "node:crypto"
import {appendFileSync} from "node:fs"
import {send,check,rows} from "../../support/http.mjs"
import {grant,role,state,preview,commit,selected,draft,userAction,subject} from "../../support/access.mjs"

export async function extraChecks(admin,operator,member,protectedRoles,targets){
 const record=(cases,detail)=>appendFileSync("/evidence/scenarios.ndjson",JSON.stringify({cases,detail})+"\n")
 const get=(session,path,status=200)=>send("GET",path,undefined,session,{},status)
 const reason="职责复核",read=userAction("read"),receiver=subject(member.user.id)
 const size64="甲".repeat(64)
 for(const role of protectedRoles){
  for(const op of ["EnableRole","DisableRole","DeleteRole"]){
   await preview(admin,op,role.id,{reason,expectedVersion:role.version},403,"PROTECTED_OPERATION")
  }
 }
 const one=await send("POST","/roles",{name:"单",description:""},admin)
 const created=await send("POST","/roles",{name:size64,description:"明".repeat(256)},admin)
 const data=created.value.role,path="/roles/"+data.id
 check([one,created].every(r=>r.value.role.version==="1"&&r.value.role.status==="ROLE_STATUS_ENABLED"&&r.value.role.permissionCount===0),"new role")
 await send("POST","/roles",{name:"超出说明",description:"明".repeat(257)},admin,{},400)
 for(const delta of [{},{name:size64},{status:"ROLE_STATUS_DISABLED"},{code:"bad"},{permissionCodes:[read]}]){
  await send("PATCH",path,{expectedVersion:"1",...delta},admin,{},400)
 }
 const renamed=(await send("PATCH",path,{expectedVersion:"1",name:"复核甲"},admin)).value.role
 const cleared=(await send("PATCH",path,{expectedVersion:"2",description:""},admin)).value.role
 check(renamed.description.length===256&&cleared.name===renamed.name&&!cleared.description&&cleared.version==="3","role patch")
 await send("POST",path+"/copy",{expectedVersion:"2",name:"不应复制"},admin,{},409,"VERSION_CONFLICT")
 record("RL01 RL02 RL04 RL06",{id:data.id,version:cleared.version})
 const main=await role(admin,"未来安排",[read])
 const start=new Date(Date.now()+3600000).toISOString(),end=new Date(Date.now()+7200000).toISOString()
 const plan=draft(main,[selected("read",[targets[2]])],{validFrom:start,validUntil:end})
 const original={subject:receiver,draft:plan,reason}
 for(const reason of [""," \t","事".repeat(257)])await preview(admin,"CreateGrant","",{...original,reason},400)
 for(const reason of ["核","事".repeat(256)])await preview(admin,"CreateGrant","",{...original,reason})
 const valid=plan.scopes[0]
 for(const extra of [{bindings:[]},{permissionCodes:[read]},{permissions:[]},{acceptedRoleVersion:"1"},{roleId:randomUUID(),expectedRoleVersion:"1"}]){
  await preview(admin,"CreateGrant","",{...original,draft:{...plan,...extra}},extra.roleId?404:400)
 }
 for(const scopes of [[],[valid,valid],[{...valid,groups:[]}],[{...valid,groups:[{conditions:[]}]}],[{...valid,mode:"BINDING_MODE_GLOBAL"}],[{...valid,rolePermissionId:randomUUID()}]]){
  await preview(admin,"CreateGrant","",{...original,draft:{...plan,scopes}},400)
 }
 const proposed=await preview(admin,"CreateGrant","",original)
 const denied={...original,previewToken:proposed.value.preview.previewToken}
 await send("POST","/grants",denied,operator,{},403)
 const future=await grant(admin,receiver,plan)
 // Every editing helper is tied to a real binding, even when the actor
 // could also create a fresh binding and view the full role catalog.
 const edit={intent:"INTENT_UPDATE",grantId:future.id}
 const condition=valid.groups[0].conditions[0]
 const scopePath="/scope-definitions/"+condition.scopeCode
 const editing=async(fields,status)=>{
  const request={permissionCode:read,...fields}
  await get(admin,"/scope-definitions?"+new URLSearchParams(request),status)
  const options={...request,scopeVersion:condition.scopeVersion}
  await get(admin,scopePath+"/options?"+new URLSearchParams(options),status)
  return send("POST",scopePath+"/validate",{...options,subject:receiver,parameters:condition.parameters},admin,{},status)
 }
 const subjects=(fields,status)=>get(admin,"/grant-subjects?"+new URLSearchParams({
  kind:receiver.kind,issuer:receiver.issuer,...fields}),status)
 const checked=await editing(edit,200)
 const locked=(await subjects(edit,200)).value
 check(locked.total==="1"&&locked.subjects.length===1&&locked.subjects[0].id===receiver.id,"R29 locked subject")
 for(const fields of [{intent:edit.intent},{...edit,intent:"INTENT_CREATE"}]){
  await subjects(fields,400)
  await editing(fields,400)
 }
 await subjects({...edit,issuer:"elsewhere"},400)
 await subjects({...edit,kind:"SUBJECT_KIND_APPLICATION"},400)
 await editing({...edit,permissionCode:userAction("update")},404)
 for(const who of [undefined,subject(targets[0])]){
  await send("POST",scopePath+"/validate",{...edit,permissionCode:read,scopeVersion:condition.scopeVersion,
   subject:who,parameters:condition.parameters},admin,{},400)
 }
 record("CT09",{grantId:future.id,request:checked.request})
 const url="/grants/"+future.id
 const narrow=draft(main,[selected("read",[targets[0],targets[2]])],{validFrom:start,validUntil:new Date(Date.now()+5400000).toISOString()})
 const replaced=(await commit(admin,"ReplaceGrant","PUT",url,future.id,{expectedVersion:future.version,reason,draft:narrow})).value.grant
 check(replaced.id===future.id&&replaced.version==="2","GR08 future version")
 await get(member,"/users",403)
 const filters=new URLSearchParams({kind:receiver.kind,issuer:receiver.issuer,subjectId:receiver.id,roleId:main.id,scopeCode:"identity.user.by_id",status:"GRANT_STATUS_ACTIVE",from:new Date(Date.now()-60000).toISOString(),until:new Date(Date.now()+60000).toISOString(),expiresBefore:end})
 const matching=(await get(admin,"/grants?"+filters)).value
 check(matching.total==="1"&&matching.grants[0].id===replaced.id,"combined grant filters")
 const paused=await state(admin,replaced,"Suspend")
 await preview(admin,"ReplaceGrant",paused.id,{expectedVersion:paused.version,reason,draft:plan},409)
 await state(admin,paused,"Revoke")
 await get(member,"/users",403)
 record("GR03 GR05 GR08 GR10 GR16",{id:future.id,roleId:main.id,count:matching.total})
 const simulation={subject:receiver,permissionCode:read,targetRef:{domain:"identity.user",id:targets[0]}}
 const api="/authorization/inspect"
 await send("POST",api,simulation,member,{},403)
 for(const body of [{...simulation,targetRef:undefined},{...simulation,permissionCode:userAction("create")},{...simulation,targetRef:{...simulation.targetRef,domain:"unknown.record"}},{...simulation,rawQuery:"forbidden"},{...simulation,context:[{name:"unsafe",value:{stringValue:"<script>"}}]}])await send("POST",api,body,admin,{},400)
 for(const id of [targets[0],randomUUID(),admin.user.id]){
  const r=await send("POST",api,{...simulation,targetRef:{...simulation.targetRef,id}},admin)
  check(r.value.inspection.decision==="INSPECTION_DECISION_DENY","non-disclosing denial")
 }
 const audit="/authorization/audits?category=AUDIT_CATEGORY_",sample={}
 for(const cat of ["AUTHORIZATION","SECURITY"]){
  const endpoint=audit+cat
  const pages=await Promise.all([1,2].map(i=>get(admin,endpoint+"&pageSize=10&page="+i)))
  const events=pages.flatMap(p=>p.value.events)
  sample[cat]=events[0].id
  check(events.length===20&&new Set(events.map(e=>e.id)).size===20&&events.every(e=>e.category==="AUDIT_CATEGORY_"+cat),"audit pages "+cat)
  const none=await get(admin,endpoint+"&requestId="+randomUUID())
  check(none.value.events.length===0&&none.value.total==="0","audit empty")
  await get(member,"/authorization/audits/"+events[0].id,403)
  record("AX05 AX08 AX09",{cat,ids:events.map(e=>e.id),requests:pages.map(p=>p.request)})
 }
 // Keep the same SID throughout. Remove all default business and optional
 // self capabilities, leaving just the two required to stay signed in.
 const initial=await rows("select id,version from grants where user_id=$1 and status='ACTIVE'",[receiver.id])
 const required=["identity.self.read","identity.self.logout"]
 await grant(admin,receiver,draft(await role(admin,"会话存续",required)))
 for(const item of initial)await state(admin,item,"Revoke")
 const withRight=async(code,verify)=>{
  const only=await role(admin,"仅限 "+code,["identity."+code])
  const issued=await grant(admin,receiver,draft(only))
  const {session}=(await get(member,"/auth/me")).value
  check(JSON.stringify(session.permissions.sort())===JSON.stringify([...required,"identity."+code].sort()),"single capability "+code)
  await verify(only)
  await state(admin,issued,"Revoke")
 }
 const detail="/authorization/audits/"
 for(const cat of Object.keys(sample)){
  const other=cat==="AUTHORIZATION"?"SECURITY":"AUTHORIZATION"
  await get(member,audit+cat,403)
  await withRight("audit."+cat.toLowerCase()+".read",async()=>{
   const visible=(await get(member,audit+cat)).value.events
   check(visible.length&&visible.every(e=>e.category==="AUDIT_CATEGORY_"+cat),"audit isolation")
   await get(member,audit+other,403)
   check((await get(member,detail+sample[cat])).value.event.id===sample[cat],"visible audit")
   const hidden=await get(member,detail+sample[other],404)
   const absent=await get(member,detail+randomUUID(),404)
   check(hidden.error===absent.error&&!hidden.value.event&&!JSON.stringify(hidden.value).includes(other),"hidden audit")
   record("A09",{cat,hidden:hidden.request,absent:absent.request})
  })
 }
 const permissions="/roles/"+main.id+"/permissions"
 const subjectQuery="/grant-subjects?kind=SUBJECT_KIND_USER&issuer=identity&intent=INTENT_"
 const target=subject(targets[0]),proposal={subject:target,draft:draft(main,[selected("read",[targets[1]])]),reason}
 const editable=await grant(admin,target,draft(main,[selected("read",[targets[3]])]))
 const updateQuery="?intent=INTENT_UPDATE&grantId="+editable.id
 const inspect="/authorization/effective-permissions?"+new URLSearchParams({kind:target.kind,issuer:target.issuer,subjectId:target.id})
 for(const action of ["role.read","role.create","grant.create","grant.update","grant.inspect","grant.simulate","grant.manage_protected"]){
  await withRight(action,async(only)=>{
   const canRead=action==="role.read",canCreate=action==="grant.create",canSimulate=action==="grant.simulate",canInspect=action==="grant.inspect"
   for(const path of ["/roles","/roles/"+main.id,permissions,"/permissions"])await get(member,path,canRead?200:403)
   await send("POST","/roles",{name:"独立建角"},member,{},action==="role.create"?200:403)
   await send("POST","/roles/"+main.id+"/copy",{name:"独立复制",expectedVersion:main.version},member,{},403)
   await preview(member,"SetRolePermissions",main.id,{expectedVersion:main.version,permissionCodes:[],reason},403)
   const canUpdate=action==="grant.update"
   for(const [intent,ok] of [["CREATE",canCreate],["UPDATE&grantId="+editable.id,canUpdate],["INSPECT",canInspect],["SIMULATE",canSimulate]]){
    const response=await get(member,subjectQuery+intent,ok?200:403)
    if(ok&&intent.startsWith("UPDATE"))check(response.value.total==="1"&&response.value.subjects[0].id===target.id,"edit subject restricted")
   }
   await get(member,permissions+updateQuery,canUpdate?200:403)
   await get(member,"/scope-definitions"+updateQuery+"&permissionCode="+read,canUpdate?200:403)
   if(canUpdate){
    await get(member,"/grants/"+editable.id,403)
    await get(member,"/scope-definitions"+updateQuery+"&permissionCode="+userAction("update"),404)
   }
   const {value:list}=await get(member,"/roles?intent=INTENT_CREATE&keyword="+encodeURIComponent(main.name),canCreate?200:403)
   const {value:assoc}=await get(member,permissions+"?intent=INTENT_CREATE",canCreate?200:403)
   const {value:sim}=await get(member,"/permissions?intent=INTENT_SIMULATE",canSimulate?200:403)
   if(canSimulate){
    check(!sim.permissions.length&&sim.candidates.length&&sim.candidates.every(x=>Object.keys(x).every(k=>["code","name","scopeDomain","inspectionMode","contextFields","scopeRequired","targetDomain"].includes(k))),"simulation projection")
   }
   await get(member,inspect,canInspect?200:403)
   await send("POST",api,{...simulation,subject:target},member,{},canSimulate?200:403)
   if(canCreate){
    check(list.candidates.length===1&&!list.roles.length&&Object.keys(list.candidates[0]).sort().join(",")==="id,name,version","role candidate projection")
    check(assoc.candidate.id===main.id&&!assoc.role&&!assoc.permissions.length&&assoc.candidates[0].rolePermissionId===main.associations[read]&&Object.keys(assoc.candidates[0]).every(k=>["rolePermissionId","code","name","scopeDomain","scopeRequired","version"].includes(k)),"binding candidate projection")
    await get(member,"/roles/"+only.id+"/permissions?intent=INTENT_CREATE",404)
    const result=await commit(member,"CreateGrant","POST","/grants","",proposal)
    await state(admin,result.value.grant,"Revoke")
   }else{
    await preview(member,"CreateGrant","",proposal,403)
    const p=await preview(admin,"CreateGrant","",proposal)
    await send("POST","/grants",{...proposal,previewToken:p.value.preview.previewToken},member,{},403)
   }
   record("A10",{action,roleId:only.id})
  })
 }
 await state(admin,editable,"Revoke")
 const [secrets]=await rows(`select has_table_privilege('stone_catalog','users','SELECT') as accounts,
 has_table_privilege('stone_catalog','grants','UPDATE') as assignment,
 has_table_privilege('stone_catalog','audit_logs','SELECT') as logs,
 has_table_privilege('stone_app','permissions','INSERT') as install`)
 check(Object.values(secrets).every(x=>!x),"DB privilege split")
 console.log("RL01 RL02 RL04 RL06 GR03 GR05 GR08 GR10 GR16 AX05 AX09 targeted controls passed")
}
