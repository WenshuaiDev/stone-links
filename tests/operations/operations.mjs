import { existsSync,writeFileSync,readFileSync } from "node:fs"
import { setTimeout as delay } from "node:timers/promises"
import {grant,role,subject,draft,selected,state} from "../support/access.mjs"
import { check,login,send,password,base,run,rows,waitForProxy } from "../support/http.mjs"

const root=process.env.EVIDENCE_DIR
const stage=async name=>{
  writeFileSync(root+"/wait-"+name,"")
  for (let i=0;i<600;i++){
    if(existsSync(root+"/done-"+name))return
    await delay(200)
  }
  throw Error("control timeout "+name)
}
const status=async (path,expected)=>{
  const r=await fetch(path,{signal:AbortSignal.timeout(4000)})
  check(r.status===expected,path+" response "+r.status)
  return r
}
const health=async ready=>{
  await status("http://server:8080/healthz",200)
  await status("http://server:8080/readyz",ready)
}
const me=(s,code=200)=>send("GET","/auth/me",undefined,s,{},code)
async function handover(holder){
  const next=(await send("POST","/users",{username:"successor",displayName:"交接演练"},holder)).value
  await send("POST","/auth/set-password",{token:next.grant.token,newPassword:password})
  const ordinary=await login("successor")
  await send("GET","/users",undefined,ordinary,{},403)
  await stage("transfer")
  await me(holder,401)
  await me(ordinary,401)
  const former=await login()
  const promoted=await login("successor")
  await send("GET","/users",undefined,former,{},403)
  await send("GET","/users",undefined,promoted)
  await stage("handback")
  await me(former,401)
  await me(promoted,401)
  await send("GET","/users",undefined,await login("successor"),{},403)
  const restored=await login()
  await send("GET","/users",undefined,restored)
  console.log("A15 verified two handovers, old sessions invalidated and access recalculated")
  return restored
}
async function drainWithActiveWrite(actor,id){
  await rows("BEGIN")
  await rows("SELECT id FROM identity_guard WHERE id=1 FOR UPDATE")
  const write=send("PATCH","/users/"+id,{displayName:"排空验证",expectedVersion:"2"},actor)
  // Observe the actual blocker pair before asking Docker to send SIGTERM.
  const started=Date.now()
  let blocked
  while(!blocked && Date.now()-started<1200){
    await rows("SELECT pg_stat_clear_snapshot()")
    ;[blocked]=await rows("SELECT pid FROM pg_stat_activity WHERE pg_backend_pid()=any(pg_blocking_pids(pid))")
    if(!blocked)await delay(10)
  }
  check(blocked,"write did not wait on guard")
  writeFileSync(root+"/wait-drain","")
  let offline=false
  while(!offline && Date.now()-started<1700){
    try {
      const r=await fetch("http://server:8080/readyz",{headers:{Connection:"close"},signal:AbortSignal.timeout(300)})
      offline=r.status===503
    } catch(e){offline=e.cause?.code==="ECONNREFUSED" || e.cause?.code==="UND_ERR_SOCKET"}
    if(!offline)await delay(15)
  }
  await rows("COMMIT")
  const result=await write
  check(offline&&result.value.user.version==="3","drain response")
  const [audit]=await rows("SELECT count(*)::int n FROM audit_logs WHERE request_id=$1 AND result='SUCCESS'",[result.request])
  check(audit.n===1,"drain audit")
  console.log("F08 waiting backend",blocked.pid,"then unready, commit version 3, audit=1, request",result.request)
}
async function main(){
  const html=await (await status(base+"/system/users/00000000-0000-0000-0000-000000000001",200)).text()
  const asset=html.match(/src="(\/assets\/[^"]+\.js)"/)?.[1]
  check(asset,"missing JS asset")
  check((await status(base+asset,200)).headers.get("cache-control").includes("max-age"),"asset cache")
  for (const p of ["metrics","healthz","readyz"])await status(base+"/"+p,404)
  await send("GET","/unknown",undefined,{}, {},404,"ROUTE_NOT_FOUND")
  await health(200)
  const previous=readFileSync("/fixture/previous","utf8").trim()
  const original=await login("admin",previous)
  await stage("recover")
  await me(original,401)
  await send("POST","/auth/login",{username:"admin",password:previous},{},{},401,"INVALID_CREDENTIALS")
  const holder=await login()
  check(holder.user.id===original.user.id&&holder.user.version==="2","recovery identity")
  console.log("A02 previously valid password and session rejected, recovery sign-in",holder.request)
  const a=await handover(holder)
  const created=await send("POST","/users",{username:"restore-check",displayName:"回档测试"},a)
  console.log("F02 TLS deep link, cache, API 404, ops private; fixture request",created.request)
  await stage("restart")
  await health(200);await me(a)
  for(const name of ["postgres","redis"]){
    await stage(name+"-down")
    await health(503)
    const r=await me(a,503)
    check(r.error==="DEPENDENCY_UNAVAILABLE","dependency reason")
    const bad=await send("POST","/auth/login",{username:"admin",password}, {},{},503)
    check(!bad.headers.has("set-cookie"),"unexpected cookie")
    console.log("G02 F05",name,"503 request",r.request,"liveness 200")
    await stage(name+"-up")
    await health(200)
    await me(a,name==="postgres"?200:401)
  }
  const metrics=await (await status("http://server:8080/metrics",200)).text()
  for(const metric of ["db_open","db_busy","redis_idle","redis_total","duration_seconds_sum","dependency_failures_total"]){
    check(metrics.includes("stone_"+metric),"missing "+metric)
  }
  check(Number(metrics.match(/stone_dependency_failures_total (\d+)/)?.[1])>=4,"missing outage count")
  writeFileSync(root+"/outage-metrics.txt",metrics)
  const b=await login()
  await stage("rebuild")
  await health(200)
  await me(b,401)
  const c=await login()
  const pending=(await send("POST","/users",{username:"reconcile",displayName:"待核对账号"},c)).value
  await send("POST","/auth/set-password",{token:pending.grant.token,newPassword:password})
  const watch=await login("reconcile")
  const temporary=await role(c,"待复核权限",["identity.user.read"])
  const access=await grant(c,subject(watch.user.id),draft(temporary,[selected("read",[created.value.user.id])]))
  await send("GET","/users",undefined,watch)
  await stage("backup")
  await state(c,access,"Revoke")
  await send("GET","/users",undefined,watch,{},403)
  console.log("MG10 revocation after backup",access.id)
  await send("POST","/users/"+created.value.user.id+"/disable",{expectedVersion:"1"},c)
  await run(()=>drainWithActiveWrite(c,created.value.user.id))
  if(process.exitCode) return
  await stage("restore")
  await health(200)
  await waitForProxy("F06")
  await me(c,401)
  await send("POST","/auth/set-password",{token:created.value.grant.token,newPassword:password},{},{},400,"INVALID_PASSWORD_TOKEN")
  const recovered=await login()
  await me(watch,401)
  const restored=(await send("GET","/grants/"+access.id,undefined,recovered)).value.grant
  check(restored.status==="GRANT_STATUS_ACTIVE","restore must identify divergence before traffic")
  const corrected=await state(recovered,restored,"Revoke")
  check(corrected.status==="GRANT_STATUS_REVOKED","restore reconcile")
  await send("GET","/users",undefined,await login("reconcile"),{},403)
  console.log("MG10 closed environment reconciliation",access.id,"replayed revocation, new login 403")
  const user=await send("GET","/users/"+created.value.user.id,undefined,recovered)
  check(user.value.user.status==="USER_STATUS_ENABLED"&&user.value.user.version==="1","backup point")
  console.log("F06 restored version=1, old session=401, pre-restore grant=400; request",user.request)
}
main().catch(e=>{console.error(e.message.slice(0,150));process.exitCode=1})
