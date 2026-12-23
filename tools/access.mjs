// The verifier calls the same wire contract as the browser. A preview is
// always requested separately, never stored with the evidence.
import {send,check,rows} from "./http.mjs"
export const subject=id=>({kind:"SUBJECT_KIND_USER",issuer:"identity",id})
export const userAction=action=>"identity.user."+action
export const scope=(scopeCode,parameters={none:{}})=>({
 scopeCode,scopeVersion:["identity.user.all","identity.user.by_id","identity.user.created_by_me"].includes(scopeCode)?2:1,parameters
})
export const binding=(permissionCode,...groups)=>({permissionCode,groups:groups.map(conditions=>({conditions}))})
export const selected=(code,values)=>binding(userAction(code),[scope("identity.user.by_id",{identifierList:{values}})])
export const draft=(role,bindings=[],extra={})=>({
 roleId:role.id,expectedRoleVersion:role.version,
 scopes:bindings.map(({permissionCode,groups})=>({rolePermissionId:role.associations[permissionCode],groups})),
 ...extra
})
export const request=(name,id,change)=>({
 operation:"CHANGE_OPERATION_"+name.replace(/([a-z])([A-Z])/g,"$1_$2").toUpperCase(),
 [name[0].toLowerCase()+name.slice(1)]:id?{id,change}:change
})
export function preview(actor,name,id,change,status=200,error){
 return send("POST","/authorization/preview",request(name,id,change),actor,{},status,error)
}
export async function commit(actor,name,method,path,id,change){
 const {value:{preview:p}}=await preview(actor,name,id,change)
 check(p.expiresAt && p.previewToken && p.authorizationVersion,"preview metadata")
 return send(method,path,{...change,previewToken:p.previewToken},actor)
}
export async function config(actor,role,permissionCodes) {
 const result=await commit(actor,"SetRolePermissions","PUT","/roles/"+role.id+"/permissions",role.id,
  {expectedVersion:role.version,permissionCodes,reason:"职责调整"})
 const current=(await send("GET","/roles/"+role.id+"/permissions",undefined,actor)).value
 const associations=Object.fromEntries(current.permissions.map(p=>[p.code,p.rolePermissionId]))
 check(permissionCodes.every(code=>associations[code]),"missing association")
 return {...result.value.role,associations}
}
export async function role(actor,name,codes) {
 const created=await send("POST","/roles",{name},actor)
 return config(actor,created.value.role,codes)
}
export async function grant(actor,recipient,draft){
 const result=await commit(actor,"CreateGrant","POST","/grants","",{subject:recipient,draft,reason:"授权核验"})
 return result.value.grant
}
export async function state(actor,g,verb) {
 return (await commit(actor,verb+"Grant","POST","/grants/"+g.id+"/"+verb.toLowerCase(),g.id,
  {expectedVersion:g.version,reason:"核验状态转换"})).value.grant
}
export const revision=async()=> (await rows("select revision from authorization_state where id=1"))[0].revision
// Derive the fixture template from an actual signup. Never infer it from a
// particular role code or from the number of installed definitions.
export async function ordinary(actor,username,displayName){
 const {user}=(await send("POST","/users",{username,displayName},actor)).value
 const [first]=await rows("select count(*)::int n from grants where user_id=$1",[user.id])
 check(first.n>0,"missing initial grants")
 await rows("update password_tokens set revoked_at=clock_timestamp() where user_id=$1",[user.id])
 return {id:user.id,count:first.n}
}

export async function copyInitial(template,ids){
 const inserted=await rows(`insert into grants(subject_kind,issuer,subject_id,user_id,role_id,accepted_role_version,status,remark)
 select 'USER','identity',uid::text,uid,g.role_id,g.accepted_role_version,'ACTIVE','验收开户'
 from unnest($1::uuid[]) uid cross join grants g where g.user_id=$2 returning id`,[ids,template.id])
 check(inserted.length===ids.length*template.count,"initial grants")
}

export async function seed(count,prefix,actor,firstId){
 check(actor && count>1,"seed needs creator and at least two users")
 const template=await ordinary(actor,prefix+String(count).padStart(3,"0"),"对象"+count)
 await rows(`update users set password_hash=u.password_hash,created_at='2026-01-01T00:00:00Z'
 from users u where users.id=$1 and u.id=$2`,[template.id,actor.user.id])
 const data=await rows(`insert into users(id,username,display_name,status,created_at,password_hash,created_by)
 select case when n=1 then coalesce($4::uuid,gen_random_uuid()) else gen_random_uuid() end,
 $2||lpad(n::text,3,'0'),case when n in (9,21) then '同名' else '对象'||n end,
 'USER_STATUS_ENABLED','2026-01-01T00:00:00Z',u.password_hash,u.id
 from users u cross join generate_series(1,$1) n where u.id=$3 returning id,username`,[count-1,prefix,actor.user.id,firstId])
 check(data.length===count-1,"seed count")
 const ids=data.sort((a,b)=>a.username.localeCompare(b.username)).map(x=>x.id)
 await copyInitial(template,ids)
 return [...ids,template.id]
}
