// A separate population keeps the user benchmark unchanged. The reference
// sets in this file do not call the service's scope resolver.
import {send,login,rows,check} from "../../support/http.mjs"
import {preview,draft,selected,userAction,subject,grant,role,ordinary,copyInitial} from "../../support/access.mjs"
import {writeFileSync} from "node:fs"

async function populate(admin) {
 const template=await ordinary(admin,"bench10000","普通账号10000")
 await rows("update users set password_hash=u.password_hash from users u where users.id=$1 and u.id=$2",[template.id,admin.user.id])
 await rows(`insert into users(id,username,display_name,status,password_hash)
 select md5('scale:'||i)::uuid,'bench'||lpad(i::text,5,'0'),
 case when i<=120 then '筛选对象' else '普通账号' end||i,'USER_STATUS_ENABLED',u.password_hash
 from generate_series(1,9999) i cross join users u where u.username='admin'`)
 const accounts=await rows("select id from users where username like 'bench%' and id<>$1",[template.id])
 await copyInitial(template,accounts.map(x=>x.id))
 await rows(`insert into roles(id,code,type,status,name,normalized_name)
 select md5('scale-role:'||i)::uuid,'custom.'||md5('scale-role:'||i),
 'CUSTOM','ENABLED','基准角色'||i,'基准角色'||i from generate_series(1,95)i`)
 await rows(`insert into role_permissions(role_id,permission_id,introduced_version)
 select r.id,p.id,r.version from roles r cross join permissions p where r.type='CUSTOM' and p.code='identity.user.read' and p.status='ACTIVE'`)
 await rows(`insert into grants(id,subject_kind,issuer,subject_id,user_id,role_id,accepted_role_version,status,valid_from,valid_until,remark)
 select md5('scale-grant:'||i)::uuid,'USER','identity',uid::text,uid,md5('scale-role:'||(1+i%95))::uuid,1,'ACTIVE',
 '2025-01-01',case when i%13=0 then '2025-02-01'::timestamptz end,'基准'
 from (select i,md5('scale:'||(2+i%9998))::uuid uid from generate_series(1,19986)i) seed`)
 await rows(`insert into grant_scope_groups(grant_id,role_id,role_permission_id,permission_id,scope_domain,position)
 select g.id,g.role_id,r.id,r.permission_id,'identity.user',1 from grants g
 join role_permissions r on r.role_id=g.role_id where g.remark='基准'`)
 await rows(`insert into grant_scope_conditions(group_id,scope_code,scope_version,parameters,position)
 select sg.id,'identity.user.created_by_me',2,'{"none":{}}'::jsonb,1 from grant_scope_groups sg join grants g on g.id=sg.grant_id where g.remark='基准'`)
 await rows(`update grants set version=version+1,status='SUSPENDED' where remark='基准' and subject_id like '1%'`)
 await rows("update authorization_state set revision=revision+1")
 for(const table of ["roles","grants","users","role_permissions","grant_scope_groups","grant_scope_conditions"])await rows("analyze "+table)
 return template.count
}
async function sizes(){
 return (await rows("select (select count(*) from users)::int users,(select count(*) from roles)::int roles,(select count(*) from grants)::int grants"))[0]
}
export async function scale(admin,measure){
 const baseline=await sizes()
 const perUser=await populate(admin)
 const ids=(await rows("select id from users where username like 'bench%' order by username limit 1120")).map(x=>x.id)
 const operator=await login("bench00001")
 const recipient=subject(ids[0])
 const roles=[]
 for(let i=0;i<5;i++)roles.push(await role(admin,"正式授权"+i,[userAction("read")]))
 for(let i=0;i<12;i++){
  const r=roles[i%5]
  await grant(admin,recipient,draft(r,[selected("read",ids.slice(i+1,i+22))]))
 }
 for(const i of [12,13]){
  const r=roles[i%5]
  const g=await grant(admin,recipient,draft(r,[selected("read",[ids[50+i]])]))
  if(i===12)await rows("update grants set version=version+1,status='SUSPENDED' where id=$1",[g.id])
  else await rows("update grants set version=version+1,valid_from='2025-01-01',valid_until='2025-02-01' where id=$1",[g.id])
 }
 const counts=await sizes()
 check(counts.users-baseline.users===10000&&counts.roles-baseline.roles===100&&
   counts.grants-baseline.grants===10000*perUser+20000,"scale dataset")
 const query="kind=SUBJECT_KIND_USER&issuer=identity&subjectId="+recipient.id
 const read=async(s,url)=>(await send("GET",url,undefined,s)).value
 const page=async(s,url,key,total)=>{
  const result=await read(s,url)
  check(result.total===String(total)&&result[key].length===Math.min(total,20),"page "+key)
  return result[key]
 }
 const expected=ids.slice(1,33)
 const list=async(path,filtered)=>{
  const data=await page(operator,path,"users",32)
  check(data.every(x=>expected.includes(x.id)&&(!filtered||x.displayName.includes("筛选对象")))&&new Set(data.map(x=>x.id)).size===20,"authorized list")
 }
 const samples=[
  ["R03_authorized",async()=>check((await read(operator,"/auth/me")).session.permissions.includes(userAction("read")),"authorized session")],
  ["R06_scope",()=>list("/users",false)],
  ["R06_scope_filtered",()=>list("/users?status=USER_STATUS_ENABLED&keyword="+encodeURIComponent("筛选对象"),true)],
  ["R15",()=>page(admin,"/roles","roles",counts.roles)],
  ["R15_filtered",()=>page(admin,"/roles?type=ROLE_TYPE_CUSTOM&status=ROLE_STATUS_ENABLED","roles",100)],
  ["R30",()=>page(admin,"/grants","grants",counts.grants)],
  ["R30_filtered",()=>page(admin,"/grants?"+query+"&roleId="+roles[0].id,"grants",3)],
  ["R41",async()=>{
   const {access}=await read(admin,"/authorization/effective-permissions?"+query)
   check(access.actions.find(x=>x.code===userAction("read"))?.sources.length===12,"12 active sources")
  }],
 ]
 for(const [label,fn]of samples){
   for(let i=0;i<50;i++)await fn()
   await measure(label,500,10,500,fn)
 }
 const plan=draft(roles[1],[selected("read",[ids[1]])])
 const durations={preview:[],create:[],batch:[]}
 const before=(await rows("select count(*) n from grants"))[0].n
 const extra={reason:"性能抽样",draft:plan}
 for(let i=0;i<120;i++){
  const batch=i>=100
  const start=20+100+(i-100)*50
  const body=batch?{...extra,subjects:ids.slice(start,start+50).map(subject)}:{...extra,subject:subject(ids[i+20])}
  const tick=performance.now()
  const {value:{preview:p}}=await preview(admin,batch?"BatchCreateGrants":"CreateGrant","",body)
  const write=performance.now()
  if(!batch)durations.preview.push(write-tick)
  const reply=await send("POST",batch?"/grants/batch":"/grants",{...body,previewToken:p.previewToken},admin)
  durations[batch?"batch":"create"].push(performance.now()-write)
  const [events]=await rows("select count(*)::int n from audit_logs where request_id=$1 and result='SUCCESS'",[reply.request])
  check(events.n===(batch?50:1),"committed batch audit")
 }
 check(BigInt((await rows("select count(*) n from grants"))[0].n)-BigInt(before)===1100n,"write cardinality")
 const stats={}
 for(const [k,series] of Object.entries(durations)){
  const data=[...series].sort((a,b)=>a-b),n=data.length
  stats[k]={count:n,p50:data[Math.ceil(.5*n)-1],p95:data[Math.ceil(.95*n)-1],max:data.at(-1),errors:0}
  console.log(JSON.stringify({label:k,...stats[k]}))
 }
 writeFileSync("/evidence/writes.json",JSON.stringify({counts,baseline,perUser,durations,stats,authorizedIDs:expected}))
 check(stats.batch.p95<=3000&&stats.create.p95<=1000&&stats.preview.p95<=1000,"write latency")
}
