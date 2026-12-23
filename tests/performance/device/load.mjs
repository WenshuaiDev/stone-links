// Independent V09 oracle. Device and membership IDs are deterministic inputs,
// never copied from an API response to establish what the API should return.
import {createHash} from "node:crypto"
import {appendFileSync,writeFileSync} from "node:fs"
import {check,rows,run,login} from "../../support/http.mjs"
import {role,draft,grant,binding,scope,subject} from "../../support/access.mjs"
import {catalogLoad,catalogScale} from "./catalog.mjs"
import {materialLoad} from "./material.mjs"
import {batch,modelTarget,target,out,equal,account,item,device,idScope,seed,filter,wait,count} from "../../contract/device/client.mjs"

const key=s=>createHash("md5").update(s).digest("hex").replace(/^(.{8})(.{4})(.{4})(.{4})(.*)$/,"$1-$2-$3-$4-$5")
const did=n=>key("dv"+n), gid=n=>key("gr"+n)
const four=["all","id","mine","overlap","none"]
const samples=Array.from({length:10},(_,index)=>({username:"load"+index,variant:four[index%5],index}))
const chosen=Array.from({length:100},(_,i)=>did(i+1))
async function prepare(){
 const fixture=await seed()
 const {admin,full}=fixture
 const {typeIds,modelIds}=await catalogScale(fixture)
 for(const s of samples)s.id=await account(admin,s.username,"负载用户"+s.index)
 // Four imported records and three pre-existing groups are part of the baseline.
 await rows(`insert into device_groups(id,name,created_by,updated_by)
 select md5('gr'||n)::uuid,'性能组'||n,$1,$1 from generate_series(1,997) n`,[full.user.id])
 // Insert each model reference and its first-use event within one transaction.
 await rows("BEGIN")
 await rows(`insert into devices(id,device_code,name,direct_type_id,model_id,created_by,updated_by,created_at,updated_at,status,retired_at,retired_by,retire_reason,retired_groups,retired_catalog)
 select md5('dv'||n)::uuid,'SCALE-'||lpad(n::text,6,'0'),
 case when n<=10000 then 'idleV10-export' when n<=20000 then 'busyV10-export'
 when n<=20200 then 'idleV10-enable' when n<=20400 then 'busyV10-enable'
 when n<=20600 then 'idleV09-link' when n<=20800 then 'busyV09-link' else '传感器' end||n,
 case when not linked then t.id end,case when linked then md5('model'||(1001+n%$4::int))::uuid end,
 ($1::uuid[])[1+n%10],$2,now()+n*interval '1 second',now()+n*interval '1 second',
 case when retired then 'RETIRED' else 'PENDING' end,
 case when retired then now() end,case when retired then $2::uuid end,case when retired then '验证' end,
 case when retired then '[]'::jsonb end,case when retired then jsonb_build_object('typeId',t.id,'pathIds',t.path_ids,'pathNames',t.path_names,'stamp',t.tree_stamp,'manufacturer','','updatedAt',t.path_updated_at) end
 from (select n,n>50000 and n%37=0 retired,n%37<>0 and n%3<>0 and n not between 20401 and 20800 linked from generate_series(1,99996) n) s
 join device_type_view t on t.id=md5('type'||(15+n%$3::int))::uuid`,[samples.map(s=>s.id),full.user.id,typeIds.length-14,modelIds.length-1000])
 await rows(`insert into device_events(device_id,event_type,actor_id,actor_name,source,changes,version,membership_version,operation_id,request_id,client_request_id)
 select id,'REGISTER',created_by,'性能样本','MANUAL','[]',1,1,gen_random_uuid(),gen_random_uuid(),gen_random_uuid()
 from devices where model_id is not null`)
 await rows("COMMIT")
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
 equal((await device(admin,1,{})).total,"100000","managed account sees devices added after bootstrap")
 const last=await device(admin,22,{joining:true,page:10,pageSize:100})
 equal([last.total,last.groups.length],["1000",100],"dynamic target groups exceed the identifier-list limit")
 equal((await device(full,22,{joining:true})).total,"3","ordinary membership grant stays limited to its original targets")
 const read=item("read"),edit=item("update")
 const r=await role(admin,"性能动作",[read,edit,"device.type.read","device.model.read"])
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
 for(const [label,clause,arg] of [["type","((d.status='RETIRED' AND (d.retired_catalog->'pathIds') ?| ($1::uuid[])::text[]) OR (d.status<>'RETIRED' AND (d.direct_type_id IN (SELECT descendant_id FROM device_type_paths WHERE ancestor_id=ANY($1::uuid[])) OR d.model_id IN (SELECT id FROM device_models WHERE type_id IN (SELECT descendant_id FROM device_type_paths WHERE ancestor_id=ANY($1::uuid[]))))))",[typeIds[14]]],["model","d.model_id=ANY($1::uuid[])",[modelIds[1001]]]]){
  const sql="SELECT d.id,d.model_code,d.path_names FROM device_projection d WHERE d.deleted_at IS NULL AND "+clause+" ORDER BY d.created_at DESC,d.id LIMIT 20"
  plans.push({label,sql,plan:await rows("EXPLAIN (ANALYZE,BUFFERS,FORMAT JSON) "+sql,[arg])})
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
const operations={
 list:query,
 detail:async s=>{
  if(!s.expected.length)return query(s)
  const id=s.expected[0],got=await device(s.session,2,{deviceId:id},200,null,quiet)
  equal(got.detail.device.deviceId,id,"detail target")
 },
 tree:async(s,pageSize=20)=>{
  const x=await device(s.session,41,{parentId:key("type1"),pageSize},200,null,quiet)
  check(Number(x.total)>1900&&x.items.length===pageSize,"V08 type count")
 },
 models:async(s,pageSize=20)=>{
  const x=await device(s.session,60,{keyword:"SCALE-M-01",pageSize},200,null,quiet)
  equal([x.total,x.items.length],["1000",pageSize],"V08 model count")
 },
 byType:async(s,pageSize=20)=>filtered(s,{typeIds:[key("type15")]},pageSize),
 byModel:async(s,pageSize=20)=>filtered(s,{modelIds:[key("model1002")]},pageSize)
}
async function filtered(s,params,pageSize){
 const x=await device(s.session,1,{filter:filter(params),pageSize},200,null,quiet)
 equal(Object.values(x.distribution).reduce((total,n)=>total+Number(n),0),Number(x.total),"V08 distribution")
 check(Number(x.total)<=s.total&&x.items.every(d=>params.typeIds?d.effectiveType.pathIds.includes(params.typeIds[0]):d.modelSummary?.modelId===params.modelIds[0]),"V08 predicate")
}
async function measure(smoke){
 for(const s of samples){s.session=await login(s.username);Object.assign(s,expectation(s,false));await query(s)}
 const sample=samples[3]
 // Execute identical scope lookups with two page sizes. Count all SQL
 // statements issued by the runtime user, not merely slow statements.
 const comparisons={}
 for(const key of ["list","tree","models","byType","byModel"]){
  const calls=[]
  for(const size of [20,100]){
   await rows("select pg_stat_statements_reset()")
   await operations[key](sample,size)
   const sql=await rows(`select queryid,query,calls from pg_stat_statements where userid=(select oid from pg_roles where rolname='stone_app')
     and query !~* '^(begin|commit|rollback|end|set |start transaction)' and query !~* 'device_material|pg_try_advisory_xact_lock|device_clean_materials|device_export_jobs' order by queryid`)
   appendFileSync(out+"/v08-sql.ndjson",JSON.stringify({key,size,sql})+"\n")
   calls.push(sql.reduce((sum,x)=>sum+Number(x.calls),0))
  }
  comparisons[key]=calls
  equal(calls[0],calls[1],"page-size dependent SQL count "+key+" "+calls)
 }
 const calls=comparisons.list
 await rows("insert into device_group_members(group_id,device_id,joined_by) values($1,$2,$3)",[gid(1),did(99995),sample.session.user.id])
 await rows("update device_scope_state set revision=revision+1")
 for(const s of samples){Object.assign(s,expectation(s,true));await query(s)}
 const duration=smoke?6000:300000
 for(let round=1;round<=(smoke?1:3);round++){
  const timing=Object.fromEntries(Object.keys(operations).map(k=>[k,[]])),byScope=Object.fromEntries(four.map(k=>[k,[]]))
  const start=performance.now()
  let errors=0
  await Promise.all(samples.map(async s=>{
   let i=s.index
   const plan=["list","tree","detail","models","list","byType","detail","byModel"]
   while(performance.now()-start<duration){
    const t=performance.now(),name=plan[i++%plan.length]
    const key=!s.total&&name==="detail"?"list":name
    try{
     await operations[key](s)
     const ms=performance.now()-t
     timing[key].push(ms)
     if(key==="list")byScope[s.variant].push(ms)
    }catch(e){if(++errors<=3)console.log(String(e.message).slice(0,130))}
   }
  }))
  const result={round,users:samples.length,elapsed:Math.round(performance.now()-start),calls,comparisons,errors,...Object.fromEntries(Object.entries(timing).map(([k,v])=>[k,stats(v)])),scopes:Object.fromEntries(four.map(k=>[k,stats(byScope[k])]))}
  const waits=await rows("SELECT wait_event_type,wait_event,count(*) FROM pg_stat_activity GROUP BY wait_event_type,wait_event")
  const slow=await rows("SELECT queryid,calls,max_exec_time,total_exec_time,rows FROM pg_stat_statements ORDER BY max_exec_time DESC LIMIT 20")
  appendFileSync(out+"/v08-db.ndjson",JSON.stringify({round,waits,slow})+"\n")
  appendFileSync(out+"/v09.ndjson",JSON.stringify(result)+"\n")
  console.log("V09",JSON.stringify(result))
  check(!errors&&result.tree.p95<=500&&result.models.p95<=500&&result.byType.p95<=800&&result.byModel.p95<=800&&result.list.p95<=800&&result.detail.p95<=400&&four.every(k=>result.scopes[k].p95<=800),"V09 performance target")
 }
}
async function writeLoad(label){
 const full=await login("devfull")
 const models=(await device(full,60,{keyword:"MDL-"})).items.sort((a,b)=>a.code.localeCompare(b.code))
 await catalogLoad({full,models,label})
 const items=[]
 for(const page of [1,2])items.push(...(await device(full,1,{filter:filter({keyword:label+"V09-link"}),page,pageSize:100})).items.map(target))
 equal(items.length,200,"V09 selected direct devices")
 const {preview}=await device(full,91,{model:modelTarget(models[0]),items})
 const confirmations=preview.items.filter(x=>x.result==="DUPLICATE").map(x=>({itemId:x.itemId,confirmDifference:true,confirmDuplicate:true}))
 const start=performance.now()
 const result=await batch(full,92,preview,{confirmations})
 const elapsed=Math.round(performance.now()-start)
 appendFileSync(out+"/v09-links.ndjson",JSON.stringify({label,elapsed,batch:result.batchId,counts:result.counts})+"\n")
 check(result.counts.success===200&&elapsed<=30000,"V09 200 devices "+JSON.stringify(result.counts)+" "+elapsed)
 if(label==="busy")await materialLoad({full,models,label})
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
 case "write":return writeLoad(process.argv[3])
 case "busy":return concurrent()
 default:throw Error("unknown step")
 }
})
