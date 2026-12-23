// Independent V09 oracle. Device and membership IDs are deterministic inputs,
// never copied from an API response to establish what the API should return.
import {createHash} from "node:crypto"
import {appendFileSync,writeFileSync} from "node:fs"
import {check,rows,run,login} from "../../support/http.mjs"
import {role,draft,grant,binding,scope,subject} from "../../support/access.mjs"
import {out,equal,account,item,device,idScope,seed,filter,wait,count} from "../../contract/device/client.mjs"

const key=s=>createHash("md5").update(s).digest("hex").replace(/^(.{8})(.{4})(.{4})(.{4})(.*)$/,"$1-$2-$3-$4-$5")
const did=n=>key("dv"+n), gid=n=>key("gr"+n)
const four=["all","id","mine","overlap","none"]
const samples=Array.from({length:10},(_,index)=>({username:"load"+index,variant:four[index%5],index}))
const chosen=Array.from({length:100},(_,i)=>did(i+1))
async function prepare(){
 const {admin,full}=await seed()
 for(const s of samples)s.id=await account(admin,s.username,"负载用户"+s.index)
 // Four imported records and three pre-existing groups are part of the baseline.
 await rows(`insert into device_groups(id,name,created_by,updated_by)
 select md5('gr'||n)::uuid,'性能组'||n,$1,$1 from generate_series(1,997) n`,[full.user.id])
 await rows(`insert into devices(id,device_code,name,type_name,created_by,updated_by,created_at,updated_at,status,retired_at,retired_by,retire_reason,retired_groups)
 select md5('dv'||n)::uuid,'SCALE-'||lpad(n::text,6,'0'),
 case when n<=10000 then 'idleV10-export' when n<=20000 then 'busyV10-export'
 when n<=20200 then 'idleV10-enable' when n<=20400 then 'busyV10-enable' else '传感器' end||n,'应变计',
 ($1::uuid[])[1+n%10],$2,now()+n*interval '1 second',now()+n*interval '1 second',
 case when n>50000 and n%37=0 then 'RETIRED' else 'PENDING' end,
 case when n>50000 and n%37=0 then now() end,case when n>50000 and n%37=0 then $2::uuid end,
 case when n>50000 and n%37=0 then '验证' end,case when n>50000 and n%37=0 then '[]'::jsonb end
 from generate_series(1,99996) n`,[samples.map(s=>s.id),full.user.id])
 // 90,000 x 3 + 29,996 plus four fixture memberships. The remaining
 // devices have no group. Groups 1 and 2 overlap, 997 is deliberately empty.
 await rows(`insert into device_group_members(group_id,device_id,joined_by)
 select md5('gr'||g)::uuid, md5('dv'||n)::uuid,$1::uuid from generate_series(1,90000) n
 cross join lateral unnest(array[case when n%2=0 then 1 else 3 end,
 case when n%3=0 then 2 else 4 end,5+n%490]) g
 union all select md5('gr'||(500+n%490))::uuid,md5('dv'||n)::uuid,$1::uuid from generate_series(1,29996) n`,[full.user.id])
 await rows("update device_scope_state set revision=revision+1")
 await rows("create extension if not exists pg_stat_statements")
 await rows("analyze devices;analyze device_groups;analyze device_group_members")
 equal(await count("select count(*) n from devices"),100000,"V09 device size")
 equal(await count("select count(*) n from device_groups"),1000,"V09 group size")
 equal(await count("select count(*) n from device_group_members"),300000,"V09 membership size")
 const read=item("read"),edit=item("update")
 const r=await role(admin,"性能动作",[read,edit])
 for(const s of samples){
  const cond={all:scope(item("all")),id:idScope(item("by_id"),chosen),mine:scope(item("created_by_me")),
    overlap:idScope(item("by_group"),[gid(1),gid(2)]),none:idScope(item("by_group"),[gid(997)])}[s.variant]
  await grant(admin,subject(s.id),draft(r,[binding(read,[cond]),binding(edit,[cond])]))
 }
 const plans=[]
 for(const [label,clause,params] of [
  ["all","TRUE",[]],["mine","created_by=$1",[samples[2].id]],["id","id=ANY($1::uuid[])",[chosen]],
  ["overlap","exists(select from device_group_members m where m.device_id=d.id and m.group_id=any($1::uuid[]))",[[gid(1),gid(2)]]],
  ["none","exists(select from device_group_members m where m.device_id=d.id and m.group_id=$1)",[gid(997)]]]){
  for(const query of ["SELECT count(*) FROM devices d WHERE deleted_at IS NULL AND ","SELECT id FROM devices d WHERE deleted_at IS NULL AND "]){
   const sql=query+clause+(query.startsWith("SELECT id")?" ORDER BY created_at DESC,id LIMIT 20":"")
   const plan=await rows("EXPLAIN (ANALYZE,BUFFERS,FORMAT JSON) "+sql,params)
   plans.push({label,sql,plan})
  }
 }
 writeFileSync(out+"/plans.json",JSON.stringify(plans))
 console.log("V09 prepared 100000 devices, 1000 groups, 300000 memberships, 10 users")
}
function expectation(s,changed){
 const expected=[]
 let total=s.variant==="all"?4:0
 for(let n=99996;n>0;n--){
  if(({all:true,id:n<=100,mine:n%10===s.index,overlap:n<=90000&&(n%2===0||n%3===0)||changed&&n===99995,none:false})[s.variant]){
   total++
   if(expected.length<100)expected.push(did(n))
  }
 }
 return {expected,total}
}
const quiet={quiet:true}
async function query(s,size=20){
 const x=await device(s.session,1,{pageSize:size},200,null,quiet)
 equal(x.total,String(s.total),s.variant+" V09 total")
 equal(x.items.map(r=>r.deviceId),s.expected.slice(0,size),s.variant+" V09 order")
 for(const d of x.items)if(d.status!=="DEVICE_STATUS_RETIRED")check(d.allowedActions.includes(item("update")),"edit projection")
}
function stats(values){
 values.sort((a,b)=>a-b)
 const p=f=>Math.ceil(values[Math.ceil(values.length*f)-1])
 return {requests:values.length,p50:p(.5),p95:p(.95),p99:p(.99)}
}
async function measure(smoke){
 for(const s of samples){s.session=await login(s.username);Object.assign(s,expectation(s,false));await query(s)}
 const sample=samples[3]
 // Execute identical scope lookups with two page sizes. Count all SQL
 // statements issued by the runtime user, not merely slow statements.
 const calls=[]
 for(const size of [20,100]){
  await rows("select pg_stat_statements_reset()")
  await query(sample,size)
  calls.push(await count("select sum(calls) n from pg_stat_statements where userid=(select oid from pg_roles where rolname='stone_app')"))
 }
 equal(calls[0],calls[1],"page-size dependent SQL count")
 await rows("insert into device_group_members(group_id,device_id,joined_by) values($1,$2,$3)",[gid(1),did(99995),sample.session.user.id])
 await rows("update device_scope_state set revision=revision+1")
 for(const s of samples){Object.assign(s,expectation(s,true));await query(s)}
 const duration=smoke?6000:300000
 for(let round=1;round<=(smoke?1:3);round++){
  const list=[],detail=[],byScope=Object.fromEntries(four.map(k=>[k,[]]))
  const start=performance.now()
  let errors=0
  await Promise.all(samples.map(async s=>{
   let i=0
   while(performance.now()-start<duration){
    const t=performance.now(),isDetail=s.total>0&&++i%2===0
    try{
     if(isDetail){
      const id=s.expected[i%s.expected.length]
      const got=await device(s.session,2,{deviceId:id},200,null,quiet)
      equal(got.detail.device.deviceId,id,"detail target")
     }else await query(s)
     const ms=performance.now()-t
     if(isDetail)detail.push(ms)
     else{list.push(ms);byScope[s.variant].push(ms)}
    }catch(e){if(++errors<=3)console.log(String(e.message).slice(0,130))}
   }
  }))
  const result={round,users:samples.length,elapsed:Math.round(performance.now()-start),calls,errors,list:stats(list),detail:stats(detail),scopes:Object.fromEntries(four.map(k=>[k,stats(byScope[k])]))}
  appendFileSync(out+"/v09.ndjson",JSON.stringify(result)+"\n")
  console.log("V09",JSON.stringify(result))
  check(!errors&&result.list.p95<=800&&result.detail.p95<=400&&four.every(k=>result.scopes[k].p95<=800),"V09 performance target")
 }
}
async function concurrent(){
 const s=await login("devread")
 let n=0
 const stop=Date.now()+360000
 const {existsSync}=await import("node:fs")
 while(!existsSync(out+"/finished")&&Date.now()<stop){
  await device(s,1,{},200,null,quiet)
  n++
  if(n===1)writeFileSync(out+"/started","ready")
  await wait(50)
 }
 check(n>0,"no concurrent queries")
 console.log("V10 successful concurrent list requests",n)
}
await run(async()=>{
 switch(process.argv[2]){
 case "prepare":return prepare()
 case "measure":return measure(false)
 case "smoke":return measure(true)
 case "busy":return concurrent()
 default:throw Error("unknown step")
 }
})
