import {ordinary,copyInitial} from "../../support/access.mjs"
import {scale} from "./scale.mjs"
import { performance } from "node:perf_hooks"
import { writeFileSync } from "node:fs"
import { send,login,check,run,rows } from "../../support/http.mjs"
import { setTimeout as sleep } from "node:timers/promises"
const directory=process.env.EVIDENCE_DIR
const samples=[]
const seed=20261222
const report={seed,measurements:samples}
async function measure(label,count,concurrency,limit,call){
 const durations=[],errors={}
 let i=0
 const clients=Array.from({length:concurrency},async()=>{
   for(;;){
      const k=i++
      if(k>=count)return
      const t=performance.now()
      try {await call(k)}catch(e){
        const code=e.message.match(/\b[45]\d\d\b/)?.[0]??"transport-or-content"
        errors[code]=(errors[code]||0)+1
      }finally{durations.push(+(performance.now()-t).toFixed(3))}
   }
 })
 await Promise.all(clients)
 const sorted=durations.slice().sort((a,b)=>a-b)
 const percentile=p=>sorted[Math.ceil(sorted.length*p/100)-1]
 const stats={label,count,concurrency,errors,p50:percentile(50),p95:percentile(95),p99:percentile(99),max:percentile(100),limit}
 console.log(JSON.stringify(stats))
 samples.push({...stats,durations})
 writeFileSync(directory+"/performance.json",JSON.stringify(report))
}
async function resources(phase){
 const [db]=await rows(`select count(*) filter (where wait_event_type='Lock')::int waiting,
  count(*) filter (where xact_start is not null)::int transactions
  from pg_stat_activity where datname=current_database() and pid<>pg_backend_pid()`)
 const metrics=await (await fetch("http://server:8080/metrics")).text()
 const stat=name=>Number(metrics.match(new RegExp("^stone_"+name+" (\\d+)","m"))?.[1])
 const entry={phase,...db,dbOpen:stat("db_open"),dbBusy:stat("db_busy"),redis:stat("redis_total")}
 console.log(entry)
 writeFileSync(directory+"/metrics-"+phase+".txt",metrics)
 report[phase]=entry
 if(phase==="after"){
   check(!db.waiting&&!db.transactions&&!entry.dbBusy&&entry.dbOpen<=8&&entry.redis<=25,"resource cleanup failed")
 }
}
await run(async()=>{
 const a=await login()
 if(process.argv[2]==="authorization"){
   await resources("before")
   await scale(a,measure)
   await resources("immediate")
   await sleep(60000)
   await resources("after")
   writeFileSync(directory+"/performance.json",JSON.stringify(report))
   check(samples.length===8&&samples.every(s=>s.p95<=s.limit&&!Object.keys(s.errors).length&&s.count===500),"authorization performance threshold")
   return
 }
 const [initial]=await rows("select count(*)::int n from users")
 check(initial.n===1,"D0 required")
 const template=await ordinary(a,"fixed09999","姓名9999")
 await rows(`insert into users(id,username,display_name,status)
 select md5($1::text||':'||i)::uuid,'fixed'||lpad(i::text,5,'0'),
 case when i<=120 then '基准对象' else '姓名' end||i,'USER_STATUS_ENABLED'
 from generate_series(1,9998) as i`,[seed])
 await rows(`insert into users(username,display_name,status,password_hash)
 select 'sample'||i,'独立登录'||i,'USER_STATUS_ENABLED',u.password_hash
 from users u cross join generate_series(0,21) i where u.username='admin'`)
 const seeded=await rows("select id from users where id<>$1 and id<>$2",[template.id,a.user.id])
 check(seeded.length===9998+22,"user fixture size")
 await copyInitial(template,seeded.map(x=>x.id))
 const users=await rows("select id from users where username like 'fixed%' order by id limit 105")
 check(users.length===105,"R09 fixture")
 const reads=[
   ["R03",async()=>check((await send("GET","/auth/me",undefined,a)).value.session.user.id===a.user.id,"me")],
   ["R06_all",async()=>{const {value}=await send("GET","/users",undefined,a);check(value.total===String(initial.n+seeded.length+1)&&value.users.length===20,"total")}],
   ["R06_filtered",async()=>{const {value}=await send("GET","/users?keyword="+encodeURIComponent("基准对象")+"&status=USER_STATUS_ENABLED",undefined,a);check(value.total==="120"&&value.users.every(x=>x.displayName.includes("基准对象")),"filters")}],
   ["R07",async i=>{const id=users[i%100].id;check((await send("GET","/users/"+id,undefined,a)).value.user.id===id,"detail")}],
 ]
 const update=async i=>check((await send("PATCH","/users/"+users[i].id,{expectedVersion:"1",displayName:"编辑样本"+i},a)).value.user.version==="2","version")
 const signin=async i=>check((await login("sample"+i)).user.username==="sample"+i,"login")
 console.log("D4 seed="+seed+" rows=10000 hits=120 independent-logins=22; login IP total=23")
 await resources("before")
 for(const [label,call] of reads){
   for(let i=0;i<50;i++)await call(i)
   await measure(label,500,10,500,call)
 }
 for(let i=100;i<105;i++)await update(i)
 await measure("R09",100,5,1000,update)
 await signin(20);await signin(21)
 await measure("R01",20,2,2000,signin)
 await resources("immediate")
 await sleep(60000)
 await resources("after")
 writeFileSync(directory+"/performance.json",JSON.stringify(report))
 check(samples.length===6&&samples.every(s=>s.p95<=s.limit&&!Object.keys(s.errors).length&&s.durations.length===s.count),"performance or correctness threshold missed")
})
