import {preview} from "./access.mjs"
import {run,rows,login,check,send} from "./http.mjs"
await run(async()=>{
 const a=await login("ops.release")
 check(a.user.platformAdmin && a.user.username==="ops.release","CLI administrator login")
 const roles=await send("GET","/roles",undefined,a)
 check(roles.value.roles.length===2&&roles.value.roles.every(x=>x.type==="ROLE_TYPE_BUILTIN"),"builtins")
 const permissions=await send("GET","/permissions?pageSize=100",undefined,a)
 check(permissions.value.permissions.length===29&&permissions.value.permissions.every(p=>p.module==="identity"),"base catalog")
 const [counts]=await rows(`select (select count(*) from users)::int as users,
  (select count(*) from grants g join roles r on r.id=g.role_id where g.user_id=$1 and g.kind='ADMIN'
   and g.status='ACTIVE' and g.valid_until is null and r.code='identity.admin')::int as admins,
  (select count(*) from audit_logs where target_id=$1 and source='CLI' and action='BootstrapAdmin'
   and category='AUTHORIZATION' and result='SUCCESS')::int as audits`,[a.user.id])
 check(counts.users===1&&counts.admins===1&&counts.audits===1,"CLI role and audit")
 const isolated=(await send("POST","/roles",{name:"目录隔离核验"},a)).value.role
 for(const module of ["sample_a","sample_b"]){
  await preview(a,"SetRolePermissions",isolated.id,{expectedVersion:isolated.version,permissionCodes:[module+".record.read"],reason:"未登记权限"},400)

  const r=await fetch("https://web/api/"+module+"/v1/"+(module==="sample_a"?"records":"entries"),{headers:{Accept:"application/protojson",Cookie:a.cookie}})
  check(r.status===404,"unexpected fixture endpoint")
 }
 const after=(await send("GET","/roles/"+isolated.id,undefined,a)).value.role
 check(after.version==="1"&&after.permissionCount===0,"unknown permission changed state")
 console.log("P03 P04 P05 P06 live release 29 actions, 2 roles, 1 administrator, 0 fixture endpoints")
})
