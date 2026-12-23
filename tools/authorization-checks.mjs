import {randomUUID} from "node:crypto"
import {appendFileSync} from "node:fs"
import {send,check,rows} from "./http.mjs"
import {grant,role,state,preview,commit,selected,draft,userAction,subject} from "./access.mjs"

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
 const valid=plan.bindings[0]
 for(const bindings of [[],[valid,valid],[{...valid,groups:[]}],[{...valid,groups:[{conditions:[]}]}],[{...valid,mode:"BINDING_MODE_GLOBAL"}],[selected("update",[targets[2]])]]){
  await preview(admin,"CreateGrant","",{...original,draft:{...plan,bindings}},400)
 }
 const proposed=await preview(admin,"CreateGrant","",original)
 const denied={...original,previewToken:proposed.value.preview.previewToken}
 await send("POST","/grants",denied,operator,{},403)
 const future=await grant(admin,receiver,plan)
 const url="/grants/"+future.id
 const narrow={...plan,bindings:[selected("read",[targets[0],targets[2]])],validUntil:new Date(Date.now()+5400000).toISOString()}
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
 const audit="/authorization/audits?category=AUDIT_CATEGORY_"
 for(const cat of ["AUTHORIZATION","SECURITY"]){
  const endpoint=audit+cat
  const pages=await Promise.all([1,2].map(i=>get(admin,endpoint+"&pageSize=10&page="+i)))
  const events=pages.flatMap(p=>p.value.events)
  check(events.length===20&&new Set(events.map(e=>e.id)).size===20&&events.every(e=>e.category==="AUDIT_CATEGORY_"+cat),"audit pages "+cat)
  const none=await get(admin,endpoint+"&requestId="+randomUUID())
  check(none.value.events.length===0&&none.value.total==="0","audit empty")
  await get(member,"/authorization/audits/"+events[0].id,403)
  record("AX05 AX08 AX09",{cat,ids:events.map(e=>e.id),requests:pages.map(p=>p.request)})
 }
 const [secrets]=await rows(`select has_table_privilege('stone_catalog','users','SELECT') as accounts,
 has_table_privilege('stone_catalog','grants','UPDATE') as assignment,
 has_table_privilege('stone_catalog','audit_logs','SELECT') as logs,
 has_table_privilege('stone_app','permissions','INSERT') as install`)
 check(Object.values(secrets).every(x=>!x),"DB privilege split")
 console.log("RL01 RL02 RL04 RL06 GR03 GR05 GR08 GR10 GR16 AX05 AX09 targeted controls passed")
}
