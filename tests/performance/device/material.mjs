// TLS-only V10. Browser and contract cases check buttons and authorization;
// this test measures real simultaneous traffic and verifies every returned byte.
import { appendFileSync, readFileSync } from 'node:fs'
import { createHash, randomUUID as uuid } from 'node:crypto'
import { login, rows, check } from '../../support/http.mjs'
import { role, grant, subject, draft, binding, scope, state } from '../../support/access.mjs'
import { account, assign, all, device, out, equal } from '../../contract/device/client.mjs'
import { stage, publish, fetchContent } from '../../contract/device/material.mjs'

const rpc = (user,n,...args)=>device(user,40+n,...args)
const sha = data=>createHash('sha256').update(data).digest('hex')
const sample = async()=> (await rows(`
    SELECT pg_database_size(current_database())::bigint AS db_bytes,
      (SELECT coalesce(sum(received_bytes),0) FROM device_material_uploads WHERE cleaned_at IS NULL AND state<>'PUBLISHED') AS staged,
      (SELECT coalesce(sum(size_bytes),0) FROM device_material_objects WHERE kind='PREVIEW') AS preview,
      (SELECT coalesce(sum(size_bytes),0) FROM device_material_objects WHERE kind='ORIGINAL') AS originals,
      (SELECT count(*) FROM device_material_uploads WHERE state='CHECKING' AND claimed_at IS NOT NULL) AS active`))[0]
const start=async(user,source,target,preview=false)=>
  (await rpc(user,preview?58:60,{operationId:uuid(),source,target,historical:false})).delivery

export async function materialLoad({full,models,label}){
  const admin=await login()
  models=await Promise.all(models.slice(0,3).map(async model=>(await device(full,61,{modelId:model.modelId})).model))
  const checks=[]
  const codes=['device.material.download','device.material.preview']
  const profile=await role(admin,'资料并发核验',['device.model.read','device.material.manage',...codes])
  const actors=[]
  for(let i=0;i<3;i++){
    const username='fileload'+i
    const id=await account(admin,username,'资料并发'+i)
    const assigned=await grant(admin,subject(id),draft(profile,codes.map(code=>binding(code,[scope('device.model.library')]))))
    actors.push({user:await login(username),assigned})
  }
  const files=[['pdf','material-20m.pdf'],['png','material-8m.png']].map(([kind,name])=>({kind,bytes:readFileSync('/fixture/'+name)}))
  equal(files[0].bytes.length,20<<20,'20 MiB PDF')
  check(files[1].bytes.length>7.9*1024*1024&&files[1].bytes.length<=8<<20,'near 8 MiB PNG')
  check(new Set(models.slice(0,3).map(m=>m.modelId)).size===3,'V10 distinct models')
  const initial=await sample()
  let peak=0,concurrency=0,peakDB=Number(initial.db_bytes)
  const observe=async()=>{
    const row=await sample()
    peak=Math.max(peak,Number(row.staged))
    peakDB=Math.max(peakDB,Number(row.db_bytes))
    concurrency=Math.max(concurrency,Number(row.active))
  }
  const timer=setInterval(()=>void observe().catch(()=>{}),125)
  const prepared=[]
  try{
    for(const {kind,bytes} of files){
      // Synchronize stages so preview and download also have three live readers.
      const assets=await Promise.all(actors.map(async({user},i)=>{
        const model=models[i],source={source:'L1',modelId:model.modelId}
        const started=performance.now()
        const uploadId=await stage(user,model,bytes,kind)
        const elapsed=performance.now()-started
        const info=(await rows(`SELECT worker_peak_kib,extract(epoch FROM checked_at-claimed_at)*1000 AS ms FROM device_material_uploads WHERE id=$1`,[uploadId]))[0]
        check(Number(info.worker_peak_kib)>0&&Number(info.worker_peak_kib)<=512*1024&&Number(info.ms)>0&&Number(info.ms)<=120000,'V10 conversion resources')
        const metadata={title:'并发核验 '+kind,category:'MATERIAL_CATEGORY_'+(kind==='png'?'IMAGE':'MANUAL')}
        const first=await publish(user,model,metadata,{uploadId})
        const current=await publish(user,model,{...metadata,versionLabel:'归档核对'},{keepContent:true},first)
        return {source,target:current,user,measurement:{kind,actor:user.user.id,assetId:current.assetId,bytes:bytes.length,sha256:sha(bytes),
          workerPeakKiB:Number(info.worker_peak_kib),prepareMs:Number(info.ms),uploadAndCheckMs:Math.ceil(elapsed)}}
      }))
      await Promise.all(assets.map(async({source,target,user,measurement})=>{
        const before=performance.now()
        const delivery=await start(user,source,target,true)
        const image=await fetchContent(user,delivery,1)
        measurement.previewMs=Math.ceil(performance.now()-before)
        measurement.previewSha256=sha(image)
        check(measurement.previewSha256!==measurement.sha256,'V10 rendered rendition')
        await rpc(user,59,{deliveryId:delivery.deliveryId,ticket:delivery.ticket,cancel:true,operationId:uuid()})
      }))
      await Promise.all(assets.map(async({source,target,user,measurement})=>{
        const before=performance.now()
        const data=await fetchContent(user,await start(user,source,target))
        check(data.equals(bytes),'V10 multichunk download')
        measurement.downloadMs=Math.ceil(performance.now()-before)
        checks.push(measurement)
      }))
      prepared.push(...assets)
    }
  }finally{clearInterval(timer)}
  const {source,target,user}=prepared[0]
  // V09 has bound two batches of 200 devices to this model. Each device
  // uses its own L2 grant projection and resolves the very same revision.
  const linked=await rows('SELECT id FROM devices WHERE model_id=$1 AND deleted_at IS NULL ORDER BY id LIMIT 300',[source.modelId])
  equal(linked.length,300,'H14 shared model sample')
  const userId=await account(admin,'sharedmanual','设备资料查阅')
  await assign(admin,userId,'经设备查阅资料',['device.item.read','device.material.download'],
    [all('device.item.read'),binding('device.material.download',[scope('device.model.via_device')])])
  const viewer=await login('sharedmanual')
  for(const {id} of linked.slice(0,20)){
    const {list}=await rpc(viewer,55,{source:{source:'L2',sourceDeviceId:id,modelId:source.modelId}})
    equal(list.items.find(x=>x.assetId===target.assetId)?.revisionId,target.revisionId,'H01 H14 shared revision')
  }
  const shared=await rows(`SELECT count(DISTINCT v.object_id) AS originals,count(DISTINCT d.id) AS devices
    FROM device_material_versions v JOIN devices d ON d.model_id=v.model_id
    WHERE v.asset_id=$1 AND d.id=ANY($2::uuid[])`,[target.assetId,linked.map(r=>r.id)])
  equal([Number(shared[0].originals),Number(shared[0].devices)],[1,300],'H14 one immutable file shared by 300 devices')
  const delivery=await start(user,source,target)
  const read=part=>({deliveryId:delivery.deliveryId,ticket:delivery.ticket,part,operationId:uuid()})
  await rpc(user,61,read(1))
  await state(admin,actors[0].assigned,'Revoke')
  await rpc(user,61,read(2),403,'FORBIDDEN')
  const row=await sample()
  const times=checks.map(m=>m.previewMs).sort((a,b)=>a-b)
  const p95=times[Math.ceil(.95*times.length)-1]
  // Create a real interrupted task. The shell phase calls the production
  // cleanup command before comparing an independent restored database.
  const bytes=files[1].bytes.subarray(0,128<<10)
  const x=models[0]
  const {upload}=await rpc(full,63,{operationId:uuid(),model:{modelId:x.modelId,expectedVersion:x.version,catalogStamp:x.catalogStamp},
    fileName:'临时图片.png',mediaType:'image/png',size:String(files[1].bytes.length),sha256:sha(files[1].bytes)})
  await rpc(full,64,{operationId:uuid(),uploadId:upload.uploadId,part:1,sha256:sha(bytes),contentBase64:bytes.toString('base64')})
  await rows("UPDATE device_material_uploads SET expires_at=clock_timestamp()-interval '1 second' WHERE id=$1",[upload.uploadId])
  const report={label,users:3,initial,peakStaged:peak,peakDB,peakWorkers:concurrency,final:row,firstPageP95:p95,checks,revokedAfterFirstPart:true,expiredUpload:upload.uploadId,l2Lists:20,shared:shared[0]}
  appendFileSync(out+'/v10.ndjson',JSON.stringify(report)+'\n')
  console.log('V10',JSON.stringify(report))
  check(concurrency<=2&&peak>=bytes.length&&checks.length===6&&p95<=2000,'V10 concurrency and first-page budget')
}
