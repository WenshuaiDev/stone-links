// The verifier calls the same wire contract as the browser. A preview is
// always requested separately, never stored with the evidence.
import {send,check,rows} from "./http.mjs"
export const member="INITIAL_IDENTITY_MEMBER"
export const subject=id=>({kind:"SUBJECT_KIND_USER",issuer:"identity",id})
export const userAction=action=>"identity.user."+action
export const scope=(scopeCode,parameters={none:{}})=>({scopeCode,scopeVersion:1,parameters})
export const binding=(permissionCode,...groups)=>({permissionCode,mode:"BINDING_MODE_SCOPED",groups:groups.map(conditions=>({conditions}))})
export const selected=(code,values)=>binding(userAction(code),[scope("identity.user.by_id",{identifierList:{values}})])
export const draft=(role,bindings,extra={})=>({roleId:role.id,expectedRoleVersion:role.version,bindings,...extra})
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
 return result.value.role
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
export async function seed(count,prefix){
 // Only in a dedicated test project. Password material stays in PostgreSQL.
 const data=await rows(`insert into users(username,display_name,status,created_at,password_hash,created_by)
 select $2||lpad(n::text,3,'0'),case when n in (9,21) then '同名' else '对象'||n end,
 'USER_STATUS_ENABLED','2026-01-01T00:00:00Z',u.password_hash,u.id
 from users u cross join generate_series(1,$1) n where u.username='admin' returning id,username`,[count,prefix])
 check(data.length===count,"seed count")
 return data.sort((a,b)=>a.username.localeCompare(b.username)).map(x=>x.id)
}
