// Deterministic oracle independent of module predicates and SQL.
import {writeFileSync} from "node:fs"
import {createHash} from "node:crypto"
import {base,rows,run,login,check} from "../../support/http.mjs"
import {binding,draft,grant,role,scope,state,subject} from "../../support/access.mjs"
const expected=Array.from({length:50000},(_,i)=>"S"+String(i*2+1).padStart(6,"0"))
const act="sample_a.record.read"
const save=(name,value)=>writeFileSync("/evidence/"+name+".json",JSON.stringify(value))
const digest=x=>createHash("sha256").update(JSON.stringify(x)).digest("hex")
await run(async()=>{
 save("oracle",{count:expected.length,sha256:digest(expected),first:expected.slice(0,100),last:expected.at(-1)})
 const admin=await login(),owner=await login("viewer003"),second=await login("viewer003")
 check((await rows("select count(*) n from sample_a.records"))[0].n==="0","clean reinstall")
 await rows(`insert into sample_a.records(id,name,category_id,owner_id,created_at)
 select 'S'||lpad(i::text,6,'0'),'object-'||i,case when i%2=1 then 'X' else 'Y' end,$1,'2026-01-01T00:00:00Z'
 from generate_series(1,100000)i`,[owner.user.id])
 await rows("analyze sample_a.records")
 const selected=await rows("select id from sample_a.records where category_id='X' order by id")
 check(digest(selected.map(x=>x.id))===digest(expected),"expected ids")
 const r=await role(admin,"分类查询基准",[act])
 const g=await grant(admin,subject(owner.user.id),draft(r,[binding(act,[scope("sample_a.record.by_category",{identifierList:{values:["X"]}})])]))
 const read=async(size,session=owner,status=200)=>{
  const response=await fetch(base+"/api/sample_a/v1/records?pageSize="+size,{
   headers:{Cookie:session.cookie,Accept:"application/protojson"},signal:AbortSignal.timeout(10000)})
  const data=await response.json()
  check(response.status===status,"HTTP "+response.status+" "+data.reason)
  if(status!==200)return
  check(data.total==="50000"&&data.records.length===size&&data.records.every((r,i)=>r.id===expected[i]&&r.allowedActions.length===1&&r.allowedActions[0]===act),"scoped page")
 }
 await read(20)
 await rows("CREATE EXTENSION pg_stat_statements WITH SCHEMA fixture_apps")
 const counts=[]
 for(const size of [10,20,100]){
  await rows("SELECT fixture_apps.pg_stat_statements_reset()")
  await read(size)
  const statements=await rows(`SELECT queryid::text id, regexp_replace(query,'[[:space:]]+',' ','g') as sql,calls::int calls
   FROM fixture_apps.pg_stat_statements where userid=(select oid from pg_roles where rolname='stone_app') order by queryid`)
  const budget=statements.filter(s=>!/^\s*(begin|commit|rollback|set transaction|start transaction)\b/i.test(s.sql)).reduce((a,s)=>a+s.calls,0)
  const plan=await rows(`EXPLAIN (ANALYZE,BUFFERS,FORMAT JSON) SELECT id,name,count(*) OVER (),
    array_to_string(array_remove(ARRAY[$2::text],NULL),',') FROM sample_a.records
    WHERE status='active' AND category_id=ANY($1::text[]) ORDER BY id LIMIT $3`,[["X"],act,size])
  save("sql-"+size,{size,budget,statements,plan})
  console.log("page",size,"SQL",budget)
  counts.push(budget)
  check(budget>0&&budget<=12&&statements.some(s=>s.sql.includes("FROM sample_a.records")&&s.calls===1),"query budget "+budget)
 }
 check(new Set(counts).size===1,"per-row round trips")
 const many=async(n,record)=>{
  const durations=[],failures=[]
  await Promise.all(Array.from({length:10},async(_,k)=>{
   for(let i=k;i<n;i+=10){
    const start=performance.now()
    try{await read(20)}catch(e){failures.push({i,reason:e.name})}
    durations[i]=Math.round((performance.now()-start)*1000)/1000
   }
  }))
  const t=durations.slice().sort((a,b)=>a-b)
  const stats={count:n,concurrency:10,errors:failures.length,p50:t[Math.ceil(.5*n)-1],p95:t[Math.ceil(.95*n)-1],max:t.at(-1)}
  save(record,{...stats,durations,failures,counts})
  console.log(record,JSON.stringify(stats))
  check(!failures.length&&t.length===n&&stats.p95<=1000,record)
 }
 await many(50,"warmup")
 await many(500,"filter")
 await state(admin,g,"Revoke")
 for(let i=0;i<10;i++)await Promise.all([read(20,owner,403),read(20,second,403)])
 await rows("DROP EXTENSION pg_stat_statements")
 console.log("sample_a 100000 rows, 50000 matches, no access from either session after revoke")
})
