import {preview} from "../support/access.mjs"
import {run,rows,login,check,send} from "../support/http.mjs"
await run(async()=>{
 const a=await login("ops.release")
 check(a.user.username==="ops.release","CLI first login")
 const catalog=async path=>{
  const values=[]
  for(let page=1;;page++){
   const {value}=await send("GET","/"+path+"?pageSize=100&page="+page,undefined,a)
   check(value[path].length,"empty directory page")
   values.push(...value[path])
   if(BigInt(values.length)>=BigInt(value.total))return values
  }
 }
 const roles=await catalog("roles"),permissions=await catalog("permissions")
 const groups=await fetch(process.env.BASE_URL+"/api/device/v1/groups/list",{headers:{Accept:"application/protojson",Cookie:a.cookie}})
 check(groups.status===403&&(await groups.json()).reason==="ERROR_REASON_FORBIDDEN","registered device route without implicit grant")
 check(permissions.filter(p=>p.module==="device").length===41,"device permissions")
 const migrations=await rows("select version_id::int as version from device_db_version where version_id>0 and is_applied order by version_id")
 check(migrations.map(m=>m.version).join(",")==="1,2,3","device migrations")
 check((await rows("select count(*)::int as n from devices"))[0].n===0,"empty device ledger")
 console.log("V01 production device routes, schema, permissions and explicit authorization")
 const stored=await rows(`select r.id,r.version,r.code,array_agg(p.code order by p.code) as actions
 from roles r join role_permissions rp on rp.role_id=r.id and rp.retired_at is null
 join permissions p on p.id=rp.permission_id and p.status='ACTIVE'
 where r.type='BUILTIN' and r.status='ENABLED' group by r.id`)
 check(stored.length===roles.length&&roles.every(x=>x.type==="ROLE_TYPE_BUILTIN"),"installed definitions")
 for(const expected of stored){
  const {value}=await send("GET","/roles/"+expected.id+"/permissions",undefined,a)
  check(value.role.code===expected.code&&value.role.version===expected.version&&
   JSON.stringify(value.permissions.map(p=>p.code).sort())===JSON.stringify(expected.actions.sort()),"role associations")
 }
 const defined=await rows("select code,module from permissions where status='ACTIVE'")
 check(permissions.length===defined.length&&permissions.every(p=>["identity","device"].includes(p.module)&&defined.some(x=>x.code===p.code&&x.module===p.module)),"product catalog")
 const [counts]=await rows(`select (select count(*) from users)::int as users,
  (select count(*) from grants g join roles r on r.id=g.role_id where g.user_id=$1 and r.status='ENABLED'
   and g.status='ACTIVE' and g.valid_until is null and g.accepted_role_version=r.version)::int as bindings,
  (select count(*) from audit_logs where target_id=$1 and source='CLI' and action='BootstrapAdmin'
   and category='AUTHORIZATION' and result='SUCCESS')::int as audits`,[a.user.id])
 check(counts.users===1&&counts.bindings>0&&counts.bindings===a.user.roles.length&&counts.audits===1,"CLI bindings and audit")
 const effective=(await send("GET","/auth/me",undefined,a)).value.session.permissions
 for(const code of ["identity.user.read","identity.grant.create","identity.grant.manage_protected"])check(effective.includes(code),"maintenance capability")
 const isolated=(await send("POST","/roles",{name:"目录隔离核验"},a)).value.role
 for(const module of ["sample_a","sample_b"]){
  await preview(a,"SetRolePermissions",isolated.id,{expectedVersion:isolated.version,permissionCodes:[module+".record.read"],reason:"未登记权限"},400)

  const r=await fetch("https://web/api/"+module+"/v1/"+(module==="sample_a"?"records":"entries"),{headers:{Accept:"application/protojson",Cookie:a.cookie}})
  check(r.status===404,"unexpected fixture endpoint")
 }
 const after=(await send("GET","/roles/"+isolated.id,undefined,a)).value.role
 check(after.version==="1"&&after.permissionCount===0,"unknown permission changed state")
 console.log("P03 P04 P05 P06 live release",permissions.length,"actions",roles.length,"roles",counts.bindings,"initial bindings, 0 fixture endpoints")
})
