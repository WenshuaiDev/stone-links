import {extraChecks} from "./authorization-checks.mjs"
import {appendFileSync} from "node:fs"
import {randomUUID} from "node:crypto"
import {send,rows,run,login,check,base} from "../../support/http.mjs"
import {subject,userAction,scope,binding,selected,draft,preview,commit,role,config,grant,state,revision,seed} from "../../support/access.mjs"
const record=(cases,detail)=>appendFileSync("/evidence/scenarios.ndjson",JSON.stringify({cases,detail})+"\n")
const eq=(got,want,why)=>check(JSON.stringify(got)===JSON.stringify(want),why)
const get=(s,path,status=200,reason)=>send("GET",path,undefined,s,{},status,reason)
const actions=["read","update"].map(userAction)
const reason="核验授权"
const idSort=(a,b)=>b.localeCompare(a)
const audit="/authorization/audits?category=AUDIT_CATEGORY_AUTHORIZATION"
const inspect=(s,sub,action,id)=>send("POST","/authorization/inspect",{
 subject:sub,permissionCode:userAction(action),targetRef:{domain:"identity.user",id}
},s)
await run(async()=>{
 const admin=await login()
 const ids=await seed(52,"unit",admin)
 const [lin,bai,blocked,pending,...others]=ids.slice(45)
 const u=ids.slice(0,45)
 await rows("update users set status='USER_STATUS_DISABLED' where id=$1",[blocked])
 await rows("update users set password_hash=null where id=$1",[pending])
 const a=await login("unit046"), b=await login("unit046"), white=await login("unit047")
 check(a.user.id===lin&&white.user.id===bai,"S1")
 const alice=subject(lin)
 const abi=(await get(a,"/auth/me")).value.session
 await get(a,"/users",403,"FORBIDDEN")
 await get(white,"/users",403,"FORBIDDEN")
 await get(white,"/roles",403,"FORBIDDEN")
 await get(a,"/auth/my-permissions?subjectId="+bai,400)
 await get(a,"/auth/my-permissions")
 await get(a,"/authorization/effective-permissions?"+new URLSearchParams({kind:alice.kind,issuer:alice.issuer,subjectId:lin}),403)
 const unregistered=await fetch(base+"/api/v2/users",{headers:{Accept:"application/protojson",Cookie:admin.cookie},redirect:"manual"})
 check(unregistered.status===404,"only the v1 identity API may be exposed")
 await send("PUT","/users/"+lin+"/role",{},admin,{},404)
 const roles=[]
 for(let page=1;;page++){
  const r=(await get(admin,"/roles?pageSize=100&page="+page)).value
  roles.push(...r.roles)
  if(BigInt(roles.length)>=BigInt(r.total))break
  check(r.roles.length,"missing role page")
 }
 const declared=await rows("select id from roles where type='BUILTIN' and status='ENABLED'")
 check(roles.length>0,"empty catalog")
 eq(roles.map(x=>x.id).sort(),declared.map(x=>x.id).sort(),"installed roles")
 for(const r of roles){
  await send("PATCH","/roles/"+r.id,{name:"伪造",expectedVersion:r.version},admin,{},403,"PROTECTED_OPERATION")
  await send("POST","/roles/"+r.id+"/copy",{name:"伪造",expectedVersion:r.version},admin,{},403,"PROTECTED_OPERATION")
 }
 for(const name of [""," ","\u0000","\u034f","名".repeat(65)])await send("POST","/roles",{name},admin,{},400)
 const duplicate=await Promise.all(Array.from({length:20},(_,i)=>send("POST","/roles",{name:i%2?"  É   test ":"e\u0301 TEST"},admin,{},[200,409])))
 eq(duplicate.filter(x=>x.status===200).length,1,"concurrent canonical name")
 eq(duplicate.filter(x=>x.error==="ROLE_NAME_TAKEN").length,19,"role duplicates")
 record("RL01 RL02 RL03 XC01",duplicate.map(x=>[x.request,x.status,x.error]))
 let maint=await role(admin,"资料维护员",actions)
 const read=await role(admin,"资料只读",[actions[0]])
 const copy=(await send("POST","/roles/"+read.id+"/copy",{name:"独立副本",expectedVersion:read.version},admin)).value.role
 check(copy.status==="ROLE_STATUS_DISABLED"&&copy.permissionCount===1&&copy.grantCount==="0"&&copy.id!==read.id,"copy")
 await commit(admin,"DeleteRole","POST","/roles/"+copy.id+"/delete",copy.id,{expectedVersion:copy.version,reason})
 await get(admin,"/roles/"+copy.id,404,"TARGET_NOT_FOUND")
 await send("POST","/roles",{name:copy.name},admin,{},409,"ROLE_NAME_TAKEN")
 for(const codes of [[actions[1]],[actions[0],actions[0]],["unknown.test"]]){
  await preview(admin,"SetRolePermissions",read.id,{expectedVersion:read.version,permissionCodes:codes,reason},400)
 }
 const initial=await revision()
 const g1=await grant(admin,alice,draft(maint,[selected("read",u.slice(0,10)),selected("update",u.slice(0,10))]))
 const g2=await grant(admin,alice,draft(read,[selected("read",u.slice(10,30))]))
 const g3=await grant(admin,alice,draft(read,[selected("read",[u[4]])]))
 eq(BigInt(await revision())-BigInt(initial)===3n,true,"three revisions")
 const current=(await get(a,"/auth/me")).value.session
 check(current.accessRevision!==abi.accessRevision&&current.permissions.includes(actions[1]),"old session permissions")
 const list=async(session,visible,editable,label)=>{
  const pages=await Promise.all([1,2,3].map(i=>get(session,"/users?page="+i)))
  const expected=[...visible].sort(idSort)
  for(const [i,p] of pages.entries()){
   eq(p.value.total,String(expected.length),"total "+label)
   eq(p.value.users.map(x=>x.id),expected.slice(i*20,i*20+20),"ids "+label)
  }
  const users=pages.flatMap(p=>p.value.users)
  const changes=users.filter(x=>x.allowedActions.includes(actions[1])).map(x=>x.id)
  eq(changes,[...editable].sort(idSort),"editable "+label)
  check(users.every(x=>x.roles.length===0&&!("platformAdmin" in x)),"limited user projection")
  record(label,{ids:expected,editable:changes,pages:pages.map(x=>[x.request,x.value.users.length])})
 }
 await list(a,u.slice(0,30),u.slice(0,10),"B09 US01 US10")
 await list(b,u.slice(0,30),u.slice(0,10),"XC07")
 for(const [text,total] of [["unit005",1],["unit015",1],["unit035",0],["同名",2],["%",0],["_",0]]){
  const r=await get(a,"/users?pageSize=50&status=USER_STATUS_ENABLED&keyword="+encodeURIComponent(text))
  eq(r.value.total,String(total),"US02 search")
 }
 for(const filter of ["roleId="+read.id,"roleId="+roles[0].id])await get(a,"/users?"+filter,403,"FORBIDDEN")
 const matches=await inspect(admin,alice,"read",u[4])
 eq(matches.value.inspection.matchedSources.map(x=>x.grantId).sort(),[g1.id,g3.id].sort(),"two read sources")
 for(const [i,status] of [[4,200],[14,404],[34,404],[45,404]]){
  const id=u[i]??randomUUID()
  const decision=(await inspect(admin,alice,"update",id)).value.inspection
  eq(decision.decision,status===200?"INSPECTION_DECISION_ALLOW":"INSPECTION_DECISION_DENY","AX03 decision")
  const target=await get(a,"/users/"+id,i<30?200:404)
  const update=await send("PATCH","/users/"+id,{displayName:"修改后",expectedVersion:"1"},a,{},status,status===404?"TARGET_NOT_FOUND":undefined)
  record("US03 AX03 AX04",{id,decision:decision.decision,detail:target.status,status:update.status,requestId:update.request})
 }
 for(const key of ["platformAdmin","actor","createdBy","roles","permissions","allowedActions","status"]){
  await send("PATCH","/users/"+u[4],{expectedVersion:"2",displayName:"无效",[key]:true},a,{},400)
 }
 const grants=(await get(admin,"/grants?roleId="+read.id)).value
 check(grants.total==="2"&&grants.grants.every(g=>!("bindings" in g)),"grant summary")
 const linked=(await get(admin,"/roles/"+read.id)).value.role
 check(linked.subjectCount==="1"&&linked.grantCount==="2","RL05 distinct")
 const duplicateDraft=draft(read,[selected("read",u.slice(10,30).reverse())])
 await preview(admin,"CreateGrant","",{subject:alice,draft:duplicateDraft,reason},409,"DUPLICATE_GRANT")
 const missing=draft(maint,[selected("read",[u[4]])])
 await preview(admin,"CreateGrant","",{subject:alice,draft:missing,reason},400)
 for(const id of [blocked,pending,randomUUID(),admin.user.id]){
  await preview(admin,"CreateGrant","",{subject:subject(id),draft:draft(read,[selected("read",[u[0]])]),reason},[403,404,409])
 }
 const extra=await role(admin,"新增同事",[actions[0],userAction("create")])
 const own=await grant(admin,alice,draft(extra,[binding(actions[0],[scope("identity.user.created_by_me")])]))
 for(const [session,name] of [[a,"v01"],[admin,"v02"]])await send("POST","/users",{username:name,displayName:name},session)
 eq((await get(a,"/users")).value.total,"31","US06 S3")
 eq((await get(a,"/users?keyword=v02")).value.total,"0","US06 unrelated")
 await state(admin,own,"Revoke")
 const sa={expectedVersion:g1.version,reason}
 const pre=(await preview(admin,"RevokeGrant",g1.id,sa)).value.preview
 await send("POST","/grants/"+g1.id+"/revoke",{...sa,reason:"已变化",previewToken:pre.previewToken},admin,{},409,"PREVIEW_STALE")
 await list(a,u.slice(0,30),u.slice(0,10),"GR10")
 maint=await config(admin,maint,[actions[0]])
 await list(a,u.slice(0,30),[],"RL08 US05 remove update")
 maint=await config(admin,maint,actions)
 await list(b,u.slice(0,30),[],"RL09 no resurrection")
 const partial=(await get(admin,"/grants/"+g1.id)).value.grant
 check(partial.missingPermissions.includes(actions[1]),"incomplete")
 const repaired=(await commit(admin,"ReplaceGrant","PUT","/grants/"+g1.id,g1.id,{reason,expectedVersion:g1.version,draft:draft(maint,[selected("read",u.slice(0,10)),selected("update",u.slice(0,10))],{validFrom:g1.validFrom})})).value.grant
 await list(a,u.slice(0,30),u.slice(0,10),"GR08 rebind")
 await state(admin,repaired,"Revoke")
 for(const session of [a,b]){
  await list(session,[u[4],...u.slice(10,30)],[],"US05 XC07 after G1")
  await send("PATCH","/users/"+u[4],{displayName:"被拒",expectedVersion:"2"},session,{},403)
 }
 eq((await inspect(admin,alice,"read",u[4])).value.inspection.matchedSources.length,1,"AX02")
 await state(admin,g2,"Revoke")
 const paused=await state(admin,g3,"Suspend")
 await get(a,"/users",403)
 const resumed=await state(admin,paused,"Resume")
 await list(a,[u[4]],[],"GR09 resume")
 await state(admin,resumed,"Revoke")
 await get(a,"/users",403)
 const batchUsers=[...u,lin,bai,...others]
 eq(batchUsers.length,50,"S1 batch cardinality")
 const batch={subjects:batchUsers.map(subject),draft:draft(read,[selected("read",[pending])]),reason}
 const before=await revision()
 for(const subjects of [[alice,alice],[],[...batch.subjects,subject(blocked)]])await preview(admin,"BatchCreateGrants","",{...batch,subjects},400)
 const created=await commit(admin,"BatchCreateGrants","POST","/grants/batch","",batch)
 eq(created.value.grants.map(g=>g.subject.id),batchUsers,"GR11 input order")
 const items=created.value.grants.map(x=>({id:x.id,expectedVersion:x.version}))
 await preview(admin,"BatchRevokeGrants","",{items:[...items.slice(0,-1),{...items.at(-1),expectedVersion:"8"}],reason},409,"VERSION_CONFLICT")
 const revoked=await commit(admin,"BatchRevokeGrants","POST","/grants/batch-revoke","",{items,reason})
 check(BigInt(await revision())===BigInt(before)+2n&&revoked.value.grants.every(x=>x.version==="2"&&x.status==="GRANT_STATUS_REVOKED"),"GR12 atomicity")
 for(const r of [created,revoked]){
  const events=(await get(admin,audit+"&pageSize=100&batchId="+r.value.batchId+"&requestId="+r.request+"&clientRequestId="+r.client)).value.events
  eq(events.length,50,"AX08")
  eq(new Set(events.map(x=>x.targetId)).size,50,"AX08 unique targets")
  record("GR11 GR12 AX08",{batch:r.value.batchId,events:events.length,request:r.request,client:r.client})
 }
 await get(admin,audit+"&from=2026-01-01T00:00:00Z&until=2026-04-02T00:00:00Z",400)
 const rights=await rows("select has_table_privilege('stone_app','audit_logs',priv) ok from unnest(array['SELECT','UPDATE','DELETE']) priv")
 check(rights.every(x=>!x.ok),"AX10 raw audit privileges")
 await extraChecks(admin,a,white,roles,u)
 const one=JSON.stringify(requestBody())
 function requestBody(){return {operation:"CHANGE_OPERATION_ENABLE_USER",enableUser:{id:blocked,change:{expectedVersion:"1"}}}}
 for(const [path,body,size] of [["/roles",JSON.stringify({name:"请求大小"}),16384],["/authorization/preview",one,262144]]){
  await send("POST",path,body+" ".repeat(size-Buffer.byteLength(body)),admin)
  await send("POST",path,body+" ".repeat(size+1-Buffer.byteLength(body)),admin,{},413,"PAYLOAD_TOO_LARGE")
 }
 console.log("B09 US01-US06 US10 RL01-RL09 GR08-GR12 AX02 AX08 AX10 CT04 S2 S3 30/10 -> 21/0 -> denied, batches 50/50")
})
