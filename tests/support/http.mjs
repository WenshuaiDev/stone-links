import { appendFileSync } from "node:fs"
import { createRequire } from "node:module"
import { randomUUID } from "node:crypto"
import { setTimeout as delay } from "node:timers/promises"

export const base = process.env.BASE_URL
export const password = process.env.ADMIN_PASSWORD
const require = createRequire("/workspace/web/package.json")
export const db = new (require("pg").Client)({connectionString:process.env.TEST_DATABASE_URL})
if (db.database !== "stone_test" || base !== "https://web") throw Error("isolated fixture required")

export function check(ok,label) {
  if (!ok) throw Error(label)
}

// Nginx may still be resolving the upstream after the backend reports ready.
// Probe only the unauthenticated read path, never replay the operation under test.
export async function waitForProxy(label) {
  const deadline=Date.now()+10000
  do {
    const reply=await fetch(base+"/api/v1/auth/me",{
      headers:{Accept:"application/protojson"},signal:AbortSignal.timeout(3000),
    })
    await reply.body?.cancel()
    if (reply.status===401 && reply.headers.has("x-request-id")) return
    check([502,503,504].includes(reply.status),"unexpected proxy response "+reply.status)
    console.log(label,"waiting for public proxy",reply.status)
    await delay(250)
  } while (Date.now()<deadline)
  throw Error(label+" public proxy unavailable after restart")
}

export async function send(method,path,body,session={},extra={},expected=200,reason) {
  const headers = {Accept:"application/protojson", ...extra}
  if (method !== "GET") {
    Object.assign(headers,{"Content-Type":"application/protojson",Origin:base,
      "X-Client-Request-Id":randomUUID(),"X-Stone-Client":"web","X-CSRF-Token":session.csrf,...extra})
  }
  if (session.cookie) headers.Cookie=session.cookie
  for (const key in headers) if (headers[key]==null) delete headers[key]
  const response=await fetch(base+"/api/v1"+path,{
    method,headers,body:body===undefined?undefined:typeof body==="string"?body:JSON.stringify(body),
    signal:AbortSignal.timeout(10000), redirect:"manual",
  })
  const status=response.status, request=response.headers.get("x-request-id")
  const value=await response.json()
  const error=value.reason?.replace("ERROR_REASON_","")
  if (process.env.EVIDENCE_DIR && !["performance","authorization"].includes(process.argv[2])) {
    appendFileSync(process.env.EVIDENCE_DIR+"/http.ndjson",JSON.stringify({at:new Date(),method,path:path.split("?")[0],status,error,request,client:headers["X-Client-Request-Id"],actor:session.user?.id})+"\n")
  }
  const details=[method,path.split("?")[0],status,error,request].join(" ")
  check((Array.isArray(expected)?expected.includes(status):status===expected) && (!reason || reason===error),details)
  check(request && (status===200 || (request===value.requestId && status===value.code && Array.isArray(value.violations))),"request ID "+details)
  check(response.headers.get("cache-control")?.includes("no-store"),"no-store "+details)
  return {status,value,request,client:headers["X-Client-Request-Id"],error,headers:response.headers}
}

export async function login(username="admin",pass=password,old={}) {
  const r=await send("POST","/auth/login",{username,password:pass},old)
  const cookie=r.headers.get("set-cookie")
  check(/^__Host-admin_sid=[\w-]{43};/.test(cookie)&&["HttpOnly","Secure","Path=/","SameSite=Lax"].every(k=>cookie.includes(k))&&!/domain=/i.test(cookie),"production cookie")
  return {cookie:cookie.split(";")[0],csrf:r.value.session.csrfToken,user:r.value.session.user,request:r.request}
}
export async function rows(sql,values) {return (await db.query(sql,values)).rows}
export async function run(task) {
  try {await db.connect();await task()}
  catch(error){
    // Assertions never include raw requests or responses. Suppress DB diagnostics.
    console.error(error.code ? "dependency failure "+error.code : String(error.message).slice(0,160))
    process.exitCode=1
  } finally {await db.end()}
}
