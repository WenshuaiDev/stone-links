import {readFileSync,writeFileSync} from "node:fs"
import {base,send,rows,run,login,check} from "../../support/http.mjs"
import {scope,binding,draft,grant,state,role,seed,preview,subject,selected,revision} from "../../support/access.mjs"
const [phase,selection]=process.argv.slice(2)
const a="sample_a.record",b="sample_b.entry"
const required=selection==="product"?[]:selection==="both"?["a","b"]:[selection]
const ids={a:["A2","A3","A6","A7"],b:["B2","B3","B6"]}
const audit=[]
const eq=(x,y,label)=>check(JSON.stringify(x)===JSON.stringify(y),label)
const list=(code,...values)=>scope(a+"."+code,{identifierList:{values}})
const byID=(...values)=>list("by_id",...values)
const category=(...values)=>list("by_category",...values)
const between=(from,until)=>scope(a+".created_between",{timeRange:{from,until}})
const level=enumValue=>scope(b+".by_level",{enumValue})
const red=scope(b+".by_attribute",{stringValue:"red"})
const score=scope(b+".score_between",{numberRange:{from:"10",until:"20"}})
const t0="2026-01-01T00:00:00Z",t1="2026-02-01T00:00:00Z",t2="2026-03-01T00:00:00Z"
const app=issuer=>({kind:"SUBJECT_KIND_APPLICATION",issuer,id:"shared/alpha+%"})
async function query(s,module,path,status,body){
 const headers={Accept:"application/protojson"}
 if(s.issuer){
  const key=readFileSync("/fixture/"+(s.twin?"partner_twin":s.issuer),"utf8").trim()
  headers.Authorization="Bearer "+s.issuer+":"+(s.invalid?"untrusted":key)
 }else{
  headers.Cookie=s.cookie
  if(body)headers["X-CSRF-Token"]=s.csrf
 }
 if(body)Object.assign(headers,{Origin:base,"Content-Type":"application/protojson","X-Client-Request-Id":crypto.randomUUID()})
 const res=await fetch(base+"/api/sample_"+module+"/v1/"+path,{method:body?"POST":"GET",headers,body:body&&JSON.stringify(body)})
 check((Array.isArray(status)?status:[status]).includes(res.status),phase+" "+module+" "+path+" "+res.status)
 const value=await res.json()
 audit.push({module,path,status:res.status,reason:value.reason,request:res.headers.get("x-request-id"),client:headers["X-Client-Request-Id"]})
 return value
}
const entries=async(s,m,expected)=>{
 const key=m==="a"?"records":"entries"
 const page=await query(s,m,key,200)
 eq(page[key].map(x=>x.id),expected,"unexpected "+m+" scoped set")
 eq(page.total,String(expected.length),"unique count")
 audit.push({module:m,ids:expected,total:page.total})
}
await run(async()=>{
 const admin=await login()
 if(phase==="F0"||phase==="F2")await seed(3,"viewer",admin,phase==="F0"?"00000000-0000-4000-8000-000000000001":undefined)
 const lin=await login("viewer001"),ordinary=await login("viewer003")
 const user=subject(lin.user.id)
 const [white]=(await rows("select id from users where username='viewer002'"))
 const modules=await rows("select distinct module from permissions where status='ACTIVE' order by module")
 eq(modules.map(r=>r.module),["device","identity",...required.map(x=>"sample_"+x)],"active modules")
 const me=await send("GET","/auth/me",undefined,admin)
 const human=await rows("select code from permissions where status='ACTIVE' and 'USER'=any(subject_kinds)")
 eq([...me.value.session.permissions].sort(),human.map(p=>p.code).sort(),"managed permissions follow installed modules")
 check(admin.user.roles.some(r=>r.systemManaged),"managed owner")
 const add=async(name,sub,...bindings)=>{
  const r=await role(admin,name,bindings.map(x=>x.permissionCode))
  return grant(admin,sub,draft(r,bindings))
 }
 for(const m of ["a","b"]){
  await query(admin,m,m==="a"?"records":"entries",required.includes(m)?200:404)
  await query(ordinary,m,m==="a"?"records":"entries",required.includes(m)?403:404)
 }
 const inspect=async(domain,action,id,expected)=>{
  const result=await send("POST","/authorization/inspect",{subject:user,permissionCode:domain+"."+action,targetRef:{domain,id}},admin)
  eq(result.value.inspection.decision,"INSPECTION_DECISION_"+(expected?"ALLOW":"DENY"),"simulation "+id)
  audit.push({id,action,decision:result.value.inspection.decision,sources:result.value.inspection.matchedSources.map(x=>x.grantId),request:result.request})
  return result.value.inspection
 }
 if(phase==="F1"){
  await rows(`insert into sample_a.records(id,name,category_id,owner_id,created_at)
   select 'A'||n,'记录'||n,case when n<=4 then 'X' else 'Y' end,case when n in(1,3,4,5,7) then $1 else $2 end,
   (array['2025-12-31T23:59:59.999999Z','2026-01-01T00:00:00Z','2026-01-31T23:59:59.999999Z','2026-02-01T00:00:00Z',
   '2026-01-01T00:00:00Z','2026-02-01T00:00:00Z','2026-02-28T23:59:59.999999Z','2026-03-01T00:00:00Z'])[n]::timestamptz
   from generate_series(1,8)n`,[lin.user.id,white.id])
  const act=a+".read"
  const endpoint="/scope-definitions/"+a+".by_id/options?intent=INTENT_CREATE&scopeVersion=1&permissionCode="+act
  eq((await send("GET",endpoint,undefined,admin)).value.total,"8","A candidates")
  const owned=await add("归属测试",user,binding(act,[scope(a+".owned_by_me")]))
  await entries(lin,"a",["A1","A3","A4","A5","A7"])
  await state(admin,owned,"Revoke")
  await add("第一段记录",user,binding(act,[category("X"),between(t0,t1)]),binding(a+".update",[byID("A2")]))
  await add("第二段记录",user,binding(act,[category("Y"),between(t1,t2)]))
  const exportable=await add("独立导出",user,binding(act,[byID("A3")]),binding(a+".export",[byID("A3")]))
  await entries(lin,"a",ids.a)
  const page=await query(lin,"a","records",200)
  for(const item of page.records)eq(item.allowedActions,[act,...(item.id==="A2"?[a+".update"]:item.id==="A3"?[a+".export"]:[])],"allowed actions "+item.id)
  const period=await query(lin,"a","records?createdFrom="+t1+"&createdUntil="+t2,200)
  eq(period.records.map(r=>r.id),["A6","A7"],"intersection of caller filter and authorized set")
  eq((await query(lin,"a","records?createdFrom="+t2,200)).records,[],"empty legal page")
  for(let i=1;i<=8;i++){
   const id="A"+i,allowed=ids.a.includes(id)
   await query(lin,"a","records?recordId="+id,allowed?200:404)
   await query(lin,"a","update",i===2?200:404,{recordId:id,name:"已复核"})
   const decision=await inspect(a,"read",id,allowed)
   if(i===3)eq(decision.matchedSources.length,2,"A3 overlap")
  }
  eq((await query(lin,"a","export",200)).records.map(x=>x.id),["A3"],"export")
  await query(lin,"a","delete",403,{recordId:"A2"})
  await state(admin,exportable,"Revoke")
  await query(lin,"a","export",403)
  await entries(lin,"a",ids.a)
  const guest=await login("viewer002"),target=subject(white.id)
  const all=scope(a+".all")
  const full=await add("显式全量",target,binding(act,[all]))
  const decision=async()=> (await send("GET","/auth/my-permissions",undefined,guest)).value.access.actions.find(x=>x.code===act)?.decision
  eq(await decision(),"DECISION_ALLOW_ALL","explicit all")
  await entries(guest,"a",Array.from({length:8},(_,i)=>"A"+(i+1)))
  await state(admin,full,"Revoke")
  const limited=await add("全量限定时间",target,binding(act,[all,between(t1,t2)]))
  eq(await decision(),"DECISION_RESTRICTED","all AND window")
  await entries(guest,"a",["A4","A6","A7"])
  await state(admin,limited,"Revoke")
  for(const order of [["X","Y"],["Y","X"]]){
   const grants=[]
   for(const key of order){
    const bindings=[binding(act,[category(key)])]
    if(key==="X")bindings.push(binding(a+".update",[category("X","Y")]))
    grants.push(await add("条件顺序"+order.join("")+key,target,...bindings))
   }
   const data=await query(guest,"a","records",200)
   eq(data.records.filter(x=>x.allowedActions.includes(a+".update")).map(x=>x.id),["A1","A2","A3","A4"],"dependency within one grant")
   await query(guest,"a","update",404,{recordId:"A5",name:"不能借用其他读授权"})
   for(const item of grants)await state(admin,item,"Revoke")
  }
  const options=await add("组合中移除候选",target,binding(act,[category("Y"),byID("A5")],[byID("A7")]))
  await entries(guest,"a",["A5","A7"])
  const changeRole=await role(admin,"动态成员校验",[act])
  const change={subject:target,draft:draft(changeRole,[binding(act,[byID("A5")])]),reason:"候选切换"}
  const reference=(await preview(admin,"CreateGrant","",change)).value.preview.previewToken
  await rows("update sample_a.records set status='deleted' where id='A5'")
  await rows("insert into sample_a.records(id,name,category_id,owner_id,created_at) select 'shadow',name,category_id,owner_id,created_at from sample_a.records where id='A5'")
  await rows("update sample_a.facts set revision=revision+1")
  await entries(guest,"a",["A7"])
  await send("POST","/grants",{...change,previewToken:reference},admin,{},409)
  await state(admin,options,"Revoke")
  await rows("delete from sample_a.records where id='shadow'")
  await rows("update sample_a.records set status='active' where id='A5'")
  await rows("update sample_a.facts set revision=revision+1")
  const create=await add("分类新增",user,binding(a+".create",[category("X")]))
  await query(lin,"a","create",404,{category:"Y",name:"拒绝"})
  await query(lin,"a","create",200,{category:"X",name:"允许"})
  await state(admin,create,"Revoke")
  const readAll=binding(act,[category("X","Y")])
  for(const [test,update,transfer,ok] of [["原属",["Y"],["X","Y"],false],["新属",["X","Y"],["X"],false],["缺项",["X","Y"],[],false],["完整",["X","Y"],["X","Y"],true]]){
   const g=await add("转移"+test,user,readAll,binding(a+".update",[category(...update)]),...(transfer.length?[binding(a+".transfer",[category(...transfer)])]:[]))
   await query(lin,"a","transfer",ok?200:transfer.length?404:403,{recordId:"A2",category:"Y"})
   eq((await rows("select category_id from sample_a.records where id='A2'"))[0].category_id,ok?"Y":"X","transfer consistency")
   if(ok)await query(lin,"a","transfer",200,{recordId:"A2",category:"X"})
   await state(admin,g,"Revoke")
  }
 }
 if(["F2","F3"].includes(phase)){
  await add("条目操作",user,binding(b+".read",[level("L1"),score],[level("L2"),red]),binding(b+".update",[level("L1"),score,red]))
  for(let i=1;i<=6;i++){
   const id="B"+i
   await query(lin,"b","update",i===3?200:404,{entryId:id,title:"已复核"})
   await inspect(b,"update",id,i===3)
  }
 }
 if(phase==="F3"){
  await entries(lin,"a",ids.a)
  // A3 is allowed only in A, B3 only in B despite matching target IDs.
  await rows("insert into sample_a.records(id,name,category_id,owner_id,created_at) values('B3','same','X',$1,$2)",[lin.user.id,t2])
  await rows("insert into sample_b.entries values('A3','same','L1',9,jsonb_build_object('color','blue'))")
  await query(lin,"a","records?recordId=B3",404)
  await query(lin,"b","entries?entryId=A3",404)
  await inspect(a,"read","B3",false)
  await inspect(b,"read","A3",false)
  const foreign=await role(admin,"跨域尝试",[b+".read"])
  await preview(admin,"CreateGrant","",{subject:user,draft:draft(foreign,[binding(b+".read",[byID("A3")])]),reason:"错误类别"},400)
  const first=app("partner_one"),second=app("partner_two")
  const appAssignment=await add("应用甲记录",first,binding(a+".read",[byID("A2")]))
  const editQuery="?intent=INTENT_UPDATE&grantId="+appAssignment.id
  const edit=(await send("GET","/roles/"+appAssignment.role.id+"/permissions"+editQuery,undefined,admin)).value
  eq(edit.candidate.id,appAssignment.role.id,"application grant can load its own editable role")
  await add("应用乙记录",second,binding(a+".read",[byID("A6")]))
  const twin={...first,id:lin.user.id}
  await add("同号不同种类",twin,binding(a+".read",[byID("A6")]))
  await entries({...twin,twin:true},"a",["A6"])
  await entries(lin,"a",ids.a)
  for(const [actor,id] of [[first,"A2"],[second,"A6"]]){
   await entries(actor,"a",[id])
   await query(actor,"a","update",403,{recordId:id,name:"拒绝"})
   await query(actor,"b","entries",403)
   await query({...actor,invalid:true},"a","records",[401,403])
   const auth={Authorization:"Bearer "+actor.issuer+":"+readFileSync("/fixture/"+actor.issuer,"utf8").trim()}
   for(const endpoint of ["/users","/auth/me","/roles"])await send("GET",endpoint,undefined,{},auth,401)
   const events=(await send("GET","/authorization/audits?"+new URLSearchParams({category:"AUDIT_CATEGORY_AUTHORIZATION",subjectKind:actor.kind,subjectIssuer:actor.issuer,subjectId:actor.id}),undefined,admin)).value
   check(Number(events.total)>=1,"actor audit and encoding")
   const q=new URLSearchParams({kind:actor.kind,issuer:actor.issuer,subjectId:actor.id})
   const access=(await send("GET","/authorization/effective-permissions?"+q,undefined,admin)).value.access
   eq(access.actions.map(x=>x.code),[a+".read"],"application identity")
  }
  await add("应用甲条目",first,binding(b+".read",[level("L2")]))
  await entries(first,"b",["B5","B6"])
  await rows("update fixture_apps.identities set version=version+1,enabled=false where issuer='partner_one'")
  await query(first,"a","records",[401,403])
  await entries(second,"a",["A6"])
 }
 if(required.includes("b"))await entries(lin,"b",ids.b)
 if(phase==="reinstall"){
  await query(lin,"a","records",403)
  const [checkRow]=await rows("select count(*)::int n from role_permissions rp join permissions p on p.id=rp.permission_id where module='sample_a' and retired_at is null and not exists(select 1 from roles r where r.id=rp.role_id and r.system_managed)")
  eq(checkRow.n,0,"reinstalled A must not recover ordinary grants")
 }
 if(phase==="F5"){
  await send("GET","/users",undefined,lin,{},403)
  const g=await add("底座回归",user,selected("read",[white.id]))
  eq((await send("GET","/users",undefined,lin)).value.users.map(x=>x.id),[white.id],"F5 delegated user")
  await state(admin,g,"Revoke")
  await send("GET","/users",undefined,lin,{},403)
  const auditPage=(await send("GET","/authorization/audits?category=AUDIT_CATEGORY_AUTHORIZATION&action=SyncCatalog",undefined,admin)).value
  check(BigInt(auditPage.total)>=4n,"catalog history")
 }
 writeFileSync("/evidence/probes.json",JSON.stringify({phase,selection,revision:await revision(),audit},null,2))
 console.log(phase,"verified",audit.length,"requests and scoped sets")
})
