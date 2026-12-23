import {login,send,check,rows,run} from "./http.mjs"
import {randomUUID,randomBytes} from "node:crypto"
import {writeFileSync} from "node:fs"
const counted=[]
function retain(code,label,reply){
 counted.push({code,label,status:reply.status,reason:reply.error,requestId:reply.request,operationId:reply.client})
}
await run(async()=>{
 const a=await login()
 const role="INITIAL_IDENTITY_MEMBER"
 const input={username:"sample.probe",initialIdentity:role,displayName:"同名_应%加+反\\"}
 const record=await send("POST","/users",input,a)
 const id=record.value.user.id
 const path="/users/"+id
 // A combining mark or filler by itself does not make a visible name.
 for(const value of [0x034f,0xfe0f,0x115f,0x1160,0x3164,0xffa0,0x2800]){
   const label="U+"+value.toString(16).toUpperCase().padStart(4,"0")
   const displayName=String.fromCodePoint(value)
   for(const [op,target,payload] of [
     ["POST","/users",{username:"empty.name",initialIdentity:role,displayName}],
     ["PATCH",path,{expectedVersion:"1",displayName}]
   ]){
     const reply=await send(op,target,payload,a,{},400,"INVALID_ARGUMENT")
     check(reply.value.violations.some(item=>item.field==="displayName"),"U02 field")
     retain("U02",op+" "+label,reply)
   }
 }
 const [state]=await rows(`select (select count(*) from users)::int users,
   (select count(*) from password_tokens)::int grants,
   (select count(*) from audit_logs where result='SUCCESS' and action in ('CreateUser','UpdateUser'))::int writes`)
 check(state.users===2 && state.grants===1 && state.writes===1,"U02 unexpected write")
 const control=await send("POST","/users",{username:"visible.name",displayName:"甲\ufe0f",initialIdentity:role},a)
 retain("U02","POST visible base and variation selector",control)
 retain("U02","PATCH combining sequence",await send("PATCH","/users/"+control.value.user.id,{expectedVersion:"1",displayName:"e\u0301"},a))
 for(const [query,page,size,expected] of [["",1,20,3],["page=1&pageSize=1",1,1,1],["page=1000000&pageSize=100",1000000,100,0]]){
    const result=await send("GET","/users"+(query?"?"+query:""),undefined,a)
    const r=result.value
    check(r.page===page&&r.pageSize===size&&r.total==="3"&&r.users.length===expected,"Q01-Q02 default and boundary")
    retain("Q01-Q02",query||"default",result)
 }
 for (const key of ["page","pageSize"]){
   for (const value of ["0","01","-1","1.5","","99999999999999999999999999","1&"+key+"=1",key==="page"?"1000001":"101"]){
      retain("Q02",key+"="+value,await send("GET","/users?"+key+"="+value,undefined,a,{},400,"INVALID_ARGUMENT"))
   }
 }
 for(const v of ["extra=1","role=1","role=USER_ROLE_UNSPECIFIED","status=USER_STATUS_UNSPECIFIED","role=","status=",
   "status=1","role=ADMIN","keyword=%FF","keyword=%FG","keyword=x&keyword=y","status=USER_STATUS_ENABLED&status=USER_STATUS_DISABLED"]){
   retain("Q02-Q04",v,await send("GET","/users?"+v,undefined,a,{},400,"INVALID_ARGUMENT"))
 }
 for (const word of ["%","_","+","\\","同名","SaMpLe.PrObE","中".repeat(64)," "]){
   const r=await send("GET","/users?keyword="+encodeURIComponent(word)+"&platformAdmin=false&status=USER_STATUS_ENABLED",undefined,a)
   check(r.value.total===(word.length===64?"0":word===" "?"2":"1"),"Q03-Q04 literal filter")
   retain("Q03-Q04",word.length===64?"64":word,r)
 }
 retain("Q03","65",await send("GET","/users?keyword="+encodeURIComponent("中".repeat(65)),undefined,a,{},400,"INVALID_ARGUMENT"))
 for(const key of ["username","role","status","passwordHash","createdBy"]){
   retain("U08",key,await send("PATCH",path,{expectedVersion:"1",displayName:"变更被拒",[key]:randomUUID()},a,{},400,"INVALID_ARGUMENT"))
 }
 const [u]=await rows("select version,auth_version,display_name from users where id=$1",[id])
 check(u.version==="1"&&u.auth_version==="1"&&u.display_name===input.displayName,"unexpected state")
 await rows("update password_tokens set issued_at=clock_timestamp()-interval '31 minutes',expires_at=clock_timestamp()-interval '1 second' where user_id=$1",[id])
 retain("U04","expired",await send("POST","/auth/set-password",{token:record.value.grant.token,newPassword:randomBytes(24).toString("hex")},{},{},400,"INVALID_PASSWORD_TOKEN"))
 writeFileSync("/evidence/boundaries.ndjson",counted.map(x=>JSON.stringify(x)).join("\n")+"\n")
 console.log("U02 Q01 Q02 Q03 Q04 U04 U08 real TLS probes="+counted.length)
})
