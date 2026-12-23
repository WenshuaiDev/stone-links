import { randomUUID, randomBytes, createHash } from "node:crypto"
import { createConnection } from "node:net"
import { setTimeout as delay } from "node:timers/promises"
import { check,send,login,rows,run,password,base } from "../../support/http.mjs"
const input={username:"member",displayName:"<b title='姓名'>张三</b>"}
const create=(data,s)=>send("POST","/users",data,s)
const random=()=>randomBytes(32).toString("base64url")
// Only integer replies on the disposable verify instance. Never print a key.
function sessionTTL(session, shorten=false){
 const digest=createHash("sha256").update(session.cookie.split("=")[1]).digest("hex")
 const key="admin:verify:identity:v1:session:"+digest
 return new Promise((resolve,reject)=>{
   const client=createConnection({host:"redis",port:6379})
   client.setTimeout(1500,()=>client.destroy(Error("TTL probe timeout")))
   client.on("error",reject)
   client.once("connect",()=>client.write((shorten?"PEXPIRE "+key+" 30":"PTTL "+key)+"\r\n"))
   let reply=""
   client.on("data",data=>{
     reply+=data
     if(reply.endsWith("\r\n")){
       client.end()
       if(!/^:-?[0-9]+\r\n$/.test(reply))return reject(Error("unexpected TTL reply"))
       resolve(Number(reply.slice(1)))
     }
   })
 })
}
const verify=async(r,action)=>{
 const [record]=await rows("select request_id,action,result from audit_logs where client_request_id=$1",[r.client])
 check(record?.request_id===r.request&&record?.action===action&&record.result==="SUCCESS","audit link "+action)
 console.log(action,"200 request_id="+r.request,"client_id="+r.client)
}
await run(async()=>{
 const a=await login("admin",password,{cookie:"__Host-admin_sid="+random()})
 const b=await login()
 check(a.csrf!==b.csrf && a.cookie!==b.cookie,"S07 distinct sessions")
 const c=await create(input,a)
 await verify(c,"CreateUser")
 const id=c.value.user.id
 const first=random()
 const setup=await send("POST","/auth/set-password",{token:c.value.grant.token,newPassword:first})
 await verify(setup,"SetPassword")
 const u=await login("member",first)
 const other=await create({...input,username:"other"},a)
 const ended=await login("member",first)
 const logout=await send("POST","/auth/logout",{},ended)
 await verify(logout,"Logout")
 check(/Max-Age=0/.test(logout.headers.get("set-cookie")),"clear cookie")
 const expired=await login("member",first)
 const ttl=await sessionTTL(expired)
 check(ttl>1790000&&ttl<=1800000&&await sessionTTL(expired,true)===1,"initial TTL")
 for(let i=0;i<50&&await sessionTTL(expired)!==-2;i++)await delay(10)
 check(await sessionTTL(expired)===-2,"expired Redis key")
 console.log("S01 independent login PTTL="+ttl+"ms, shortened to 30ms, verified PTTL=-2")
 const action={expectedVersion:"2"}
 function operations(target){
   const path="/users/"+target
   return [
     ["POST","/auth/logout",{}],["GET","/auth/me",undefined],
     ["POST","/auth/change-password",{currentPassword:first,newPassword:random()}],
     ["GET","/users?keyword=%25",undefined],["GET",path,undefined],
     ["POST","/users",{...input,username:"forbidden"}],
     ["PATCH",path,{...action,email:""}],["POST",path+"/enable",{...action,previewToken:random()}],
     ["POST",path+"/disable",action],
     ["POST",path+"/reset-password",action],["POST",path+"/revoke-sessions",action],
   ]
 }
 const before=async()=>JSON.stringify(await rows("select id,version,auth_version from users order by id"))
 const state=await before()
 let probes=0
 for(const op of operations(id)){
   for(const s of [{},{cookie:"__Host-admin_sid="+random()},ended,expired]){
     await send(...op,s,{},401,"SESSION_INVALID");probes++
   }
 }
 for (const target of [id,other.value.user.id,a.user.id,randomUUID()]){
    for (const op of operations(target).filter(([,path])=>path.startsWith("/users"))){
       await send(...op,u,{"X-Role":"admin","X-Actor-Id":a.user.id},403,"FORBIDDEN");probes++
    }
 }
 for (const op of operations(a.user.id).filter(([,path])=>/\/(enable|disable|reset-password)$/.test(path)))await send(...op,a,{},403,"SELF_OPERATION_FORBIDDEN")
 await send("GET","/auth/me?id="+id,undefined,a,{},400,"INVALID_ARGUMENT")
 await send("POST","/auth/change-password",{currentPassword:first,newPassword:random(),id},u,{},400,"INVALID_ARGUMENT")
 console.log("S01-S03 anonymous/member denied="+probes+"; self=3; forged fields=2")
 const fresh=await login("member",first,expired)
 check(fresh.cookie!==expired.cookie&&fresh.csrf!==expired.csrf,"A09 expired cookie reuse")
 const publicOps=[["POST","/auth/login",{username:"admin",password}],["POST","/auth/set-password",{token:other.value.grant.token,newPassword:random()}]]
 const writes=operations(id).filter(v=>v[0]!=="GET")
 for (const op of [...publicOps,...writes]){
   const loggedIn=!publicOps.includes(op)
   for (const origin of [null,"null","https://foreign.invalid","https://web.evil","https://web:8443"]){
      await send(...op,loggedIn?a:{},{Origin:origin},403,"CSRF_REJECTED")
   }
   const preflight=await fetch(base+"/api/v1"+op[1],{method:"OPTIONS",headers:{Origin:"https://foreign.invalid","Access-Control-Request-Method":op[0]}})
   check(preflight.status===403&&!preflight.headers.has("access-control-allow-origin"),"preflight")
   if(loggedIn){
     for(const value of [null,random(),b.csrf])await send(...op,a,{"X-CSRF-Token":value},403,"CSRF_REJECTED")
   }else await send(...op,{},{"X-Stone-Client":null},403,"CSRF_REJECTED")
 }
 await send("PUT","/users/"+id+"/platform-admin",{},a,{},404,"ROUTE_NOT_FOUND")
 for (const injected of [{permissions:[]},{initialIdentity:"INITIAL_IDENTITY_ADMIN"},{platformAdmin:true},{roles:[]},{previewToken:random()}]) {
   await send("POST","/users",{...input,username:"injected",...injected},a,{},400)
 }
 check(state===await before(),"security probes modified rows")
 console.log(`S04-S07 origin=${(writes.length+publicOps.length)*5} preflight=${writes.length+publicOps.length} csrf=${writes.length*3} client=${publicOps.length} cookie attributes and distinct sessions`)
 const detail=await send("GET","/users/"+id,undefined,a)
 const user=detail.value.user
 check(user.displayName===input.displayName&&Object.keys(user).sort().join(",")==="allowedActions,createdAt,displayName,email,id,lastLoginAt,passwordSet,phone,roles,status,updatedAt,username,version","S09/S10 user whitelist")
 for (const keyword of ["%","_","' OR '1'='1","\\","+"]){
    const r=await send("GET","/users?keyword="+encodeURIComponent(keyword),undefined,a)
    check(r.value.total==="0","literal keyword")
 }
 await send("DELETE","/users/"+id,{},a,{},405,"METHOD_NOT_ALLOWED")
 for (const name of ["recover-admin","bootstrap-admin","admin/initialize","users/"+id+"/delete"]){
    await send("POST","/"+name,{},a,{},404,"ROUTE_NOT_FOUND")
 }
 check((await rows("select count(*)::int n from audit_logs where action='CreateUser' and result='SUCCESS'"))[0].n===2,"S12 denied audit")
 console.log("S09 S10 S12 no extra fields or writes; maintenance blocked")
 let release
 const gate=new Promise(resolve=>{release=resolve})
 const concurrent=Array.from({length:20},async(_,i)=>{
    await gate
    return send("POST","/users",{...input,username:i%2?"  DupUser ":"dupuser"},a,{},[200,409])
 })
 release()
 const results=await Promise.all(concurrent)
 check(results.filter(x=>x.status===200).length===1&&results.filter(x=>x.error==="USERNAME_TAKEN").length===19,"X01 responses")
 const winner=results.find(x=>x.status===200)
 await verify(winner,"CreateUser")
 const [persisted]=await rows(`select count(distinct u.id)::int as n,count(t.id)::int as tokens,count(a.id)::int as audits from users u
 join password_tokens t on t.user_id=u.id join audit_logs a on a.target_id=u.id and a.result='SUCCESS'
 where username='dupuser' and u.version=1 and u.auth_version=1`)
 check(persisted.n===1&&persisted.tokens===1&&persisted.audits===1,"X01 persistence")
 console.log("X01 20-way barrier: 1 committed, 19 conflicts, one token and one success audit")
 const forced=await send("POST","/users/"+a.user.id+"/revoke-sessions",{expectedVersion:a.user.version},a)
 await verify(forced,"RevokeUserSessions")
 check(/Max-Age=0/.test(forced.headers.get("set-cookie")),"U16 cookie")
 for (const s of [a,b])await send("GET","/auth/me",undefined,s,{},401,"SESSION_INVALID")
 await send("GET","/auth/me",undefined,u)
 await login()
 console.log("U16 actor and second device invalid, member unaffected, login restored")
 // The first successful R05 consumed one IP slot. Cross-site requests did not.
 for(let i=2;i<=31;i++){
   const last=i===31
   const ip="192.0.2."+i
   const attempt=await send("POST","/auth/set-password",{token:random(),newPassword:random()}, {},
     {"X-Real-IP":ip,"X-Forwarded-For":ip},last?429:400,last?"RATE_LIMITED":"INVALID_PASSWORD_TOKEN")
   if(last)check(Number(attempt.headers.get("retry-after"))>0,"A07 Retry-After")
 }
 console.log("A07 R05 through TLS, 30 allowed, forged forwarding headers still limited at 31")
})
