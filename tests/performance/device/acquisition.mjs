// V08 and V09 use a separate instance so the pre-existing scale and SQL
// assertions continue to run on their original fixtures.
import {writeFileSync} from "node:fs"
import {run,rows,login,check} from "../../support/http.mjs"
import {out,equal,assign,byGroup,item,change,get} from "../../contract/device/client.mjs"
import {fixture,user,register,apply,manual,generation,replace,ref,verifyWrite,lifecycle,body,record,pad,X} from "../../contract/device/acquisition-seed.mjs"
const count=async sql=>Number((await rows("select count(*) n from "+sql))[0].n)
const read=(user,i,q)=>X(user,i,q,200,null,{quiet:true})
const range=n=>Array.from({length:n},(_,i)=>i+1)
const stats=a=>{
 const values=a.toSorted((a,b)=>a-b)
 return {count:a.length,p50:values[Math.ceil(a.length*.5)-1],p95:values[Math.ceil(a.length*.95)-1],max:values.at(-1),errors:0,retries:0}
}
const wire=(items,f)=>({action:"CONNECT",reason:"负载样本现场补登",rows:items.map((p,i)=>({rowNumber:i+1,peerCode:p.deviceCode,channelCode:"CH"+pad(i+1),validFrom:f.t0,purpose:"振弦测温"}))})
async function pool(values,fn){
 let next=0
 const out=[]
 await Promise.all(range(6).map(async()=>{while(next<values.length){const i=next++;out[i]=await fn(values[i])}}))
 return out
}
async function prepare(s,f){
 const {A,B}=f.groups,groups={[A]:[],[B]:[]}
 const stations=[]
 const reserve=await pool(range(20),i=>register(s,"SP-"+pad(i),f.models["VW-800"]))
 groups[A].push(...reserve);groups[B].push(...reserve)
 const monitor=[]
 for(const n of range(100)){
 const d=await register(s,"LOAD-"+pad(n,3),f.models["MC-3200"])
 const peers=await pool(range(32),i=>register(s,d.deviceCode+"-"+pad(i),f.models["VW-800"]))
 const group=n<=50?A:B
 groups[group].push(d,...peers.slice(0,31));groups[B].push(peers[31])
 if(n===50)groups[B].push(d)
 monitor.push({d,peers})
 }
 const all=[...new Map(Object.values(groups).flat().map(v=>[v.deviceId,v])).values()]
 equal(all.length,3320,"100 collectors and 3,220 peers")
 for(let i=0;i<all.length;i+=100){
 const part=all.slice(i,i+100);equal((await lifecycle(s,8,part)).counts.success,part.length,"load devices enabled")
 }
 for(const [g,devices] of Object.entries(groups)){
 for(let i=0;i<devices.length;i+=100){
 const part=await pool(devices.slice(i,i+100),d=>get(s,d.deviceId))
 equal((await change(s,g,true,part)).counts.success,part.length,"load group coverage")
 }
 }
 for(const {d,peers} of monitor){
 const created=await apply(s,24,d,generation(f))
 const c=created.rows[6].channel,metricId=created.rows[6].metrics[0].metricId
 const input=wire(peers,f);input.rows[6].peerCode=reserve[0].deviceCode
 let w=(await apply(s,28,d,input)).rows[6].connection
 for(let i=1;i<=20;i++){
 const peer=i===20?peers[6]:reserve[i]
 const validFrom=new Date(Date.parse(f.t0)+i*60000).toISOString()
 w=(await apply(s,28,d,replace(f,w,{peerCode:peer.deviceCode,validFrom}))).rows[0].connection
 }
 stations.push({deviceId:d.deviceId,channelId:c.channelId,metricId,peer:peers[6].deviceId,historicalPeer:reserve[0].deviceId,hidden:peers[31].deviceId,at:w.validFrom})
 }
 const counts=await Promise.all(["device_channels","device_metrics","device_connections","device_connections where valid_to is null"].map(count))
 equal(counts,[3200,6400,5200,3200],"V08 physical fixture")
 const readers=[]
 for(const n of range(10)){
 const u=await user(s,"reader"+pad(n),"性能读取"+n),ids=n<=5?[A]:[A,B]
 const codes=["read","history","read_acquisition","read_connection","acquisition_history"].map(item)
 await assign(s,u.id,"范围核查"+n,codes,codes.map(c=>byGroup(c,ids)))
 readers.push({session:await login(u.username),n,limit:n<=5?50:100})
 }
 const expected=await rows(`select c.device_id,count(*)::int n from device_connections c
 where valid_to is null and exists (select 1 from device_group_members where device_id=c.device_id and group_id=$1)
 and exists (select 1 from device_group_members where device_id=c.peer_id and group_id=$1) group by c.device_id`,[A])
 check(expected.length===50&&expected.every(x=>x.n===31)&&stations.slice(0,50).every(d=>expected.some(x=>x.device_id===d.deviceId)),"independent group oracle")
 writeFileSync(out+"/truth.json",JSON.stringify({counts,stations,expected,readers:readers.map(r=>r.session.user.id),A,B}))
 await rows("CREATE EXTENSION IF NOT EXISTS pg_stat_statements")
 return {stations,readers}
}
const operations=["X15","X16","X17","X26","X26-history","X26-reverse","X31","X33"]
async function query(reader,station,op,size=20){
 const {deviceId,channelId,at,metricId,peer,historicalPeer,hidden}=station
 const {session,limit}=reader,expected=limit===50?31:32
 const fields={deviceId,pageSize:size}
 const start=performance.now()
 let v
 switch(op){
 case "X15":
 v=(await read(session,15,{deviceId})).summary
 equal([v.physicalCount,v.totalMetrics,v.visibleConnections],[32,64,expected],"summary scope")
 break
 case "X16":case "X17":{
 const total=op==="X16"?32:64
 v=await read(session,Number(op.slice(1)),fields)
 check(Number(v.total)===total&&v.items.length===Math.min(size,total)&&v.items.every(x=>x.deviceId===deviceId),"page size and owner "+op)
 break}
 case "X26":
 v=await read(session,26,fields)
 equal(Number(v.total),expected,"current scope")
 break
 case "X26-history":
 v=await read(session,26,{...fields,channelId,history:true})
 equal([Number(v.total),v.items[0].peerId],[21,peer],"CH07 history")
 break
 case "X26-reverse":
 v=await read(session,26,{deviceId:historicalPeer,direction:"IN",channelId,history:true,pageSize:size})
 equal([Number(v.total),v.items[0].deviceId,v.items[0].peerId],[1,deviceId,historicalPeer],"CH07 removed peer reverse history")
 check(v.items[0].validTo&&v.items[0].segments.some(s=>s.metrics.some(m=>m.metricId===metricId)),"CH07 historical metrics")
 break
 case "X31":
 v=await read(session,31,fields)
 equal(v.restricted,limit===50,"check permissions");break
 case "X33":
 v=(await read(session,33,{deviceId,channelId,metricKey:"frequency",at})).resolution
 equal([v.metric.metricId,v.connection.peerId],[metricId,peer],"half-open boundary");break
 }
 const duration=performance.now()-start
 if(limit===50)check(!JSON.stringify(v).includes(hidden),"hidden CH32")
 return duration
}
async function compare({readers,stations}){
 const comparisons={}
 for(const key of ["X16","X17","X26","X26-history","X26-reverse","X31"]){
 const calls=[]
 for(const size of [20,100]){
 await rows("select pg_stat_statements_reset()")
 await query(readers[0],stations[0],key,size)
 const sql=await rows(`select queryid,calls from pg_stat_statements where userid=(select oid from pg_roles where rolname='stone_app')
 and query ~* 'device_(channels|connections|metrics|projection|acquisition_state|capabilities|metric_versions|channel_versions)' order by queryid`)
 calls.push(sql.reduce((n,x)=>n+Number(x.calls),0));record("sql",{key,size,sql})
 }
 check(calls[0]>0&&calls[0]===calls[1],"N+1 "+key);comparisons[key]=calls
 }
 return comparisons
}
async function readersLoop(fixture,duration,round,keepGoing=()=>false){
 const {readers,stations}=fixture
 const start=performance.now()
 const samples=Object.fromEntries(operations.map(k=>[k,[]]))
 await Promise.all(readers.map(async r=>{
 let i=r.n*7
 do{
 for(const op of operations){
 const index=i++%r.limit
 const ms=await query(r,stations[index],op)
 if(round>0){samples[op].push(ms);record("read-samples",{round,reader:r.n,station:index+1,op,ms})}
 }
 }while(performance.now()-start<duration||keepGoing())
 }))
 const elapsed=performance.now()-start
 if(round>0){
 const measured=Object.fromEntries(operations.map(k=>[k,stats(samples[k])]))
 record("reads",{round,elapsed,users:readers.length,warmup:30000,measured})
 for(const [k,v] of Object.entries(measured))check(v.count>=100&&v.p95<=(k==="X31"?2000:1000),"V08 "+k+" latency")
 console.log("V08 acquisition round",round,elapsed,JSON.stringify(measured))
 }
}
async function writeSample(s,f,label,run){
 const prefix="WRITE-"+label+"-"+pad(run)
 const [small,large]=await Promise.all([register(s,prefix+"-S",f.models["MC-3200"]),register(s,prefix+"-L",f.types["数据采集仪"])])
 const peers=await pool(range(133),i=>register(s,prefix+"-"+pad(i,3),f.models["VW-800"]))
 return {small,large,peers}
}
async function writeGroup(s,f,label,run,{small,large,peers}){
 const measure=async(i,d,input,key,expected)=>{
 const target=await ref(s,d)
 const start=performance.now()
 const {preview:p}=await X(s,i,{target,...input})
 const middle=performance.now()
 const result=await X(s,i+1,body(p))
 const end=performance.now()
 check(result.rows.every(r=>r.result==="SUCCESS"),"V09 committed every row")
 await verifyWrite(s,i,result,expected)
 const [db]=await rows(`select extract(epoch from (e.recorded_at-o.created_at))*1000 as lock_and_check_ms,
 extract(epoch from (a.occurred_at-e.recorded_at))*1000 as write_ms,e.row_count
 from device_operations o join device_acquisition_events e using(actor_id,operation_id)
 join audit_logs a on a.operation_id=o.operation_id and a.result='SUCCESS' where o.operation_id=$1`,[result.receipt.operationId])
 record("writes",{label,run,key,preview:middle-start,confirm:end-middle,operation:result.receipt.operationId,rows:result.rows.length,db})
 return result
 }
 await measure(24,small,generation(f),"generate32",32)
 const w=await measure(28,small,wire(peers.slice(0,32),f),"connect32",32)
 await measure(28,small,replace(f,w.rows[6].connection,{peerCode:peers[32].deviceCode}),"replace",1)
 await measure(24,large,manual(f,100,["frequency","temperature","voltage","current"]),"generate100",100)
 await measure(28,large,wire(peers.slice(33),f),"connect100",100)
 const [n]=await rows(`select (select count(*)::int from device_metrics where device_id=any($1::uuid[])) as metrics,
 (select count(*)::int from device_connections where device_id=any($1::uuid[])) as links`,[[small.deviceId,large.deviceId]])
 equal([n.metrics,n.links],[464,133],"V09 row conservation")
}
await run(async()=>{
 const s=await login(),f=await fixture(s,"机",[])
 const load=await prepare(s,f)
 const comparisons=await compare(load)
 writeFileSync(out+"/queries.json",JSON.stringify(comparisons))
 if(process.argv[2]==="V08"){
 for(const round of range(3)){
 await readersLoop(load,30000,0)
 await readersLoop(load,300000,round)
 }
 return
 }
 const jobs={}
 for(const label of ["idle","busy"]){
 jobs[label]=[]
 for(const n of range(20))jobs[label].push(await writeSample(s,f,label,n))
 }
 const writes=async label=>{for(const n of range(20))await writeGroup(s,f,label,n,jobs[label][n-1])}
 await writes("idle")
 for(const round of range(3)){
 await readersLoop(load,30000,0)
 if(round===2){
 let busy=true
 await Promise.all([readersLoop(load,300000,round,()=>busy),writes("busy").finally(()=>{busy=false})])
 }else await readersLoop(load,300000,round)
 }
})
