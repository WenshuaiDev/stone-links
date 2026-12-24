// Faults are injected only in the disposable performance schema. The application
// and both browser clients are the production builds, without testing hooks.
import {existsSync,writeFileSync} from "node:fs"
import {randomUUID} from "node:crypto"
import {login,run,rows,check,waitForProxy} from "../../support/http.mjs"
import {state} from "../../support/access.mjs"
import {all,assign,device,start,download,out,filter,wait,item,equal,count,confirm,modelTarget,target,upload} from "./client.mjs"

const scale={filter:filter({keyword:"idleV10-export"})}
const submit=async(user,request=scale)=>{
 const {preview}=await device(user,32,request)
 return (await device(user,33,confirm(preview,{confirmedDeviceIds:[]}))).job
}
async function until(fn,label,ms=20000){
 const end=Date.now()+ms
 for(;Date.now()<end;){
  if(await fn())return
  await wait(75)
 }
 throw Error(label+" timeout")
}
const is=(job,status)=>count("SELECT count(*) n FROM device_export_jobs where id=$1 AND status=$2",[job.exportId,status])
async function limit(){
 const full=await login("devfull")
 for(const load of ["idle","busy"]){
   equal(await count("select count(*) n from devices where name like $1 and status='ENABLED' and version=2",[load+"V10-enable%"]),200,"V10 enable")
   equal(await count("select count(*) n from devices where name like $1 and status='PENDING' and version=1",[load+"V10-import%"]),1000,"V10 import")
 }
 equal(await count("select count(*) n from device_export_jobs where row_count=10000"),2,"V10 browser jobs")
 const tooMany=await device(full,32,{filter:filter({keyword:"V10-export"})},400,"INVALID_ARGUMENT")
 check(tooMany.violations.some(x=>x.field==="filter.rowLimit"),"E08 explicit row limit")
 const job=await start(full,scale)
 equal(job.rowCount,10000,"E08 maximum export")
 check(job.parts>1,"E04 expected multiple download parts")
 await download(full,job,"limit")
 await rows("UPDATE device_export_jobs SET expires_at=now() WHERE id=$1",[job.exportId])
 await device(full,35,{exportId:job.exportId,part:1},409,"STATE_CONFLICT")
 check(await is(job,"EXPIRED"),"E05 expired task")
 console.log("E05 E08 V10 confirmed rows, size limit, expired delivery")
}
const block=async(progress)=>{
  await rows(`CREATE OR REPLACE FUNCTION verification_pause() RETURNS trigger LANGUAGE plpgsql AS $$
   BEGIN IF NEW.status='GENERATING' AND NEW.progress=${progress} THEN
     PERFORM pg_advisory_xact_lock(778232); END IF; RETURN NEW; END $$;
   CREATE OR REPLACE TRIGGER pause_export BEFORE UPDATE ON device_export_jobs
     FOR EACH ROW EXECUTE FUNCTION verification_pause();`)
  await rows("select pg_advisory_lock(778232)")
 }
 const held=()=>until(()=>count("select count(*) n from pg_locks where locktype='advisory' and objid=778232 and not granted"),"worker checkpoint")
 const release=async()=>{await rows("select pg_advisory_unlock(778232)")}
async function revocation(){
 const admin=await login(),user=await login("load0"),full=await login("devfull")
 const codes=[item("read"),item("export")]
 const authorize=label=>assign(admin,user.user.id,"导出检查"+label,codes,codes.map(all))
 // Stop the worker immediately after its first or final READ. The HTTP
 // authority transaction has ended by this point. PostgreSQL exposes a
 // waiting lock only once this exact phase has been reached.
 const [linked]=await rows("select model_id from devices where device_code='SCALE-000001'")
 const rename=async (id,suffix)=>{
  const {model}=await device(full,61,{modelId:id})
  const {preview}=await device(full,64,{target:modelTarget(model),changedFields:['MODEL_FIELD_NAME'],name:'导出时核对'+suffix,descriptionLines:[],specificationLines:[]})
  await device(full,65,confirm(preview))
 }
 const {preview:prior}=await device(full,32,scale)
 await rename(linked.model_id,'预检')
 await device(full,33,confirm(prior,{confirmedDeviceIds:[]}),409)
 for(const [label,step] of [["READ",18],["COMPLETE",90]]){
  const granted=await authorize(label)
  await block(step)
  const job=await submit(user)
  await held()
  await state(admin,granted,"Revoke")
  await release()
  await until(()=>is(job,"CANCELLED"),label)
  await device(user,35,{exportId:job.exportId,part:1},403)
  console.log("E03 E04 blocked",label)
 }
 await block(18)
 const generating=await submit(full)
 await held()
 try { await rename(linked.model_id,'生成') } finally { await release() }
 await until(()=>is(generating,'CANCELLED'),'X09 changes during generation')
 await rows("drop trigger pause_export on device_export_jobs")
 for (const part of [1,2]) {
  const job=await start(full,scale)
  if(part===2) {
   const [unrelated]=await rows("select id from device_models where code='MDL-00000001'")
   await rename(unrelated.id,'无关')
   await device(full,35,{exportId:job.exportId,part:1})
  }
  await rename(linked.model_id,'分片'+part)
  await device(full,35,{exportId:job.exportId,part},409)
  await until(()=>is(job,'CANCELLED'),'X09 selected model change')
 }
 console.log('X09 preview, generating, ready, unrelated edit and download-part checks')
 for(const [label,part] of [["DOWNLOAD",1],["SEND",2]]){
  const granted=await authorize(label)
  const job=await start(user,scale)
  if(part>1)await device(user,35,{exportId:job.exportId,part:1})
  await state(admin,granted,"Revoke")
  await device(user,35,{exportId:job.exportId,part},403)
  const replacement=await authorize(label+"新")
  await device(user,35,{exportId:job.exportId,part},409)
  await until(()=>is(job,"CANCELLED"),label)
  await state(admin,replacement,"Revoke")
  console.log("E04 blocked",label,"and equivalent replacement")
 }
}
// The restart watchdog covers the restart exercise alone. The four independent
// permission and catalog interruption paths above keep their own deadlines.
async function interruptions(){
 const full=await login("devfull")
 await rows(`CREATE FUNCTION verification_fault() RETURNS trigger LANGUAGE plpgsql AS $$
  BEGIN IF NEW.status='GENERATING' THEN RAISE EXCEPTION 'fault'; END IF; RETURN NEW; END $$;
  CREATE TRIGGER fail_progress BEFORE UPDATE ON device_export_jobs FOR EACH ROW EXECUTE FUNCTION verification_fault()`)
 const failed=await submit(full)
 await until(()=>is(failed,"CANCELLED"),"failed storage")
 await device(full,35,{exportId:failed.exportId,part:1},409)
 await rows("drop trigger fail_progress on device_export_jobs")
 const cancelled=await submit(full)
 await device(full,36,{exportId:cancelled.exportId,operationId:randomUUID()})
 await device(full,35,{exportId:cancelled.exportId,part:1},409)
 // Preserve a second independent, committed batch across the same real restart.
 const imported=await upload(full,'last')
 equal(imported.counts.success,41,'C07 create restart fixture')
 const {items}=await device(full,1,{filter:filter({keyword:'末页验证'}),pageSize:50})
 const {items:models}=await device(full,60,{keyword:'MDL-00000001'})
 const {preview:plan}=await device(full,91,{items:items.map(target),model:modelTarget(models[0])})
 const operationId=randomUUID(), batchId=plan.batchId
 const confirmations=plan.items.map(x=>({itemId:x.itemId,confirmDifference:true,confirmDuplicate:false}))
 const first={operationId,batchId,previewToken:plan.previewToken,confirmations}
 const {batch:segment}=await device(full,92,first)
 check(segment.continuation&&segment.counts.success>0&&segment.counts.success<=20,'C07 first segment')
 equal((await device(full,92,first)).batch.counts,segment.counts,'C07 duplicate initial')
 await block(18)
 const interrupted=await submit(full)
 await held()
 writeFileSync(out+"/restart","ready")
 await until(()=>existsSync(out+"/killed"),"killed",30000)
 await release()
 await until(()=>existsSync(out+"/restarted"),"restart",60000)
 await rows("drop trigger pause_export on device_export_jobs")
 check(await is(interrupted,"EXPIRED"),"restart retained job")
 await waitForProxy("E06")
 await device(full,35,{exportId:interrupted.exportId,part:1},409)
 equal(await count("select count(*) n from device_export_jobs where status in ('READY','QUEUED','GENERATING')"),0,"E06 restart cleanup")
 const command=continuation=>({operationId,batchId,continuation,confirmations:[]})
 const {batch:current}=await device(full,93,{operationId,batchId})
 equal(current.counts,segment.counts,'C07 restart retained counts')
 equal(current.continuation,segment.continuation,'C07 persisted cursor')
 const resume=command(current.continuation)
 let next=(await device(full,92,resume)).batch
 equal((await device(full,92,resume)).batch.counts,next.counts,'C07 cursor replay')
 while(next.continuation)next=(await device(full,92,command(next.continuation))).batch
 equal([next.counts.success,next.counts.total],[41,41],'C07 resume all')
 equal(await count("select count(distinct device_id) n from device_events where batch_id=$1 and event_type='BATCH_BIND_MODEL'",[batchId]),41,'C07 unique events')
 equal(await count("select count(*) n from device_events where batch_id=$1",[batchId]),41,'C07 no duplicate')
 console.log('C07 persisted batch',batchId,'operation',operationId,'41/41')
 console.log("E06 storage failure, explicit cancellation and server restart")
}
async function idle(){
 const full=await login("devfull")
 const job=await start(full,{filter:filter({keyword:"YB-00"})})
 const other=await login("devfull")
 await device(other,35,{exportId:job.exportId,part:1},404)
 for(let i=0;i<6;i++){
  await wait(2000)
  await device(other,1,{})
 }
 await until(()=>is(job,"CANCELLED"),"owner idle expiry",6000)
 await device(full,35,{exportId:job.exportId,part:1},401)
 await device(other,35,{exportId:job.exportId,part:1},404)
 console.log("E05 expired session cancelled, active second session cannot collect")
}
await run(({idle,limits:limit,revocation,interruptions})[process.argv[2]])
