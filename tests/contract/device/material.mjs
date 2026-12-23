import { createHash, randomUUID as uuid } from 'node:crypto'
import { readFileSync } from 'node:fs'
import { crc32, deflateSync } from 'node:zlib'
import { check, login, rows, send } from '../../support/http.mjs'
import { binding, scope } from '../../support/access.mjs'
import { account, all, assign, byGroup, change, device, detail, equal, get, idScope, item, wait } from './client.mjs'

const sha = data => createHash('sha256').update(data).digest('hex')
const target = model => ({modelId:model.modelId,expectedVersion:model.version,catalogStamp:model.catalogStamp})
const reference = row => ({assetId:row.assetId,revisionId:row.revisionId,expectedVersion:row.version})
const category = kind => 'MATERIAL_CATEGORY_' + kind
const confirm = preview => ({operationId:uuid(), previewToken:preview.previewToken, summary:preview.summary})
const rpc = (actor,n,...args) => device(actor,40+n,...args)
const partLimit = 128*1024

// Valid, deterministic PDF with a multichunk metadata comment and a genuine xref.
export function manual(size=150000, pages=2) {
  const objects = [
    '<< /Type /Catalog /Pages 2 0 R >>',
    '<< /Type /Pages /Count '+pages+' /Kids ['+Array.from({length:pages},(_,i)=>(3+i)+' 0 R').join(' ')+'] >>',
    ...Array.from({length:pages},(_,i)=>'<< /Type /Page /Parent 2 0 R /MediaBox [0 0 '+(500+i)+' 720] /Resources << >> >>'),
  ]
  let s='%PDF-1.4\n'
  const offsets=[]
  for(const [i,obj] of objects.entries()){
    offsets.push(s.length)
    s+=(i+1)+' 0 obj\n'+obj+'\nendobj\n'
  }
  const xref=s.length
  s+='xref\n0 '+(objects.length+1)+'\n0000000000 65535 f \n'+offsets.map(n=>String(n).padStart(10,'0')+' 00000 n \n').join('')
  s+='trailer\n<< /Root 1 0 R /Size '+(objects.length+1)+' >>\nstartxref\n'+xref+'\n'
  const padding=Math.max(0,size-6-s.length)
  // Insert padding before the cross-reference table, not after startxref.
  if(padding>2){
    s=s.slice(0,xref)+'%'+'.'.repeat(padding-2)+'\n'+s.slice(xref).replace('startxref\n'+xref+'\n','startxref\n'+(xref+padding)+'\n')
  }
  return Buffer.from(s+'%%EOF\n')
}

function image(width=16,height=10){
  const u32=n=>{const b=Buffer.alloc(4);b.writeUInt32BE(n);return b}
  const chunk=(name,body)=>{
    const data=Buffer.concat([Buffer.from(name),body])
    return Buffer.concat([u32(body.length),data,u32(crc32(data))])
  }
  const header=Buffer.concat([u32(width),u32(height),Buffer.from([8,2,0,0,0])])
  const pixels=Buffer.alloc(Math.min(65536,(width*3+1)*height))
  return Buffer.concat([Buffer.from('89504e470d0a1a0a','hex'),chunk('IHDR',header),chunk('IDAT',deflateSync(pixels)),chunk('IEND',Buffer.alloc(0))])
}

export async function stage(full,model,data,kind='pdf',options={}){
  const mediaType=kind==='png'?'image/png':kind==='docx'?'application/vnd.openxmlformats-officedocument.wordprocessingml.document':kind==='xlsx'?'application/vnd.openxmlformats-officedocument.spreadsheetml.sheet':'application/pdf'
  const input={operationId:uuid(),model:target(model),fileName:'验收.'+kind,mediaType,size:String(data.length),sha256:sha(data)}
  if(options.replacement)input.replacement=options.replacement
  const {upload:{uploadId}}=await rpc(full,63,input)
  const count=Math.ceil(data.length/partLimit)
  const put=(part,bytes)=>({operationId:uuid(),uploadId,part,sha256:sha(bytes),contentBase64:bytes.toString('base64')})
  const prepare={operationId:uuid(),uploadId,parts:count,sha256:sha(data)}
  if(options.inspect){
    await rpc(full,65,prepare,409)
    await rpc(full,64,put(2,Buffer.from('out of order')),409)
    await rpc(full,64,{...put(1,Buffer.from('check')),sha256:sha(data)},409)
  }
  for(let part=1;part<=count;part++){
    const request=put(part,data.subarray((part-1)*partLimit,part*partLimit))
    equal((await rpc(full,64,request)).nextPart,part+1,'H02 monotonic upload')
    if(part===1&&options.inspect){
      equal((await rpc(full,64,{...request,operationId:uuid()})).nextPart,2,'H02 repeat chunk')
      await rpc(full,64,put(1,Buffer.from('changed')),409)
      equal((await rpc(full,66,{uploadId})).upload.nextPart,2,'H13 inspect received parts')
    }
  }
  if(options.inspect)await rpc(full,65,{...prepare,operationId:uuid(),sha256:sha('different')},409)
  await rpc(full,65,prepare)
  const deadline=Date.now()+135000
  while(Date.now()<deadline){
    const {upload}=await rpc(full,66,{uploadId})
    if(upload.state==='CHECKING'){await wait(options.pollMs??200);continue}
    equal(upload.state,options.invalid?'FAILED':'READY','H02 H03 verification '+kind+' '+upload.state)
    return uploadId
  }
  throw Error('material worker timeout')
}

export async function publish(full,model,metadata,content,replacement){
  const input={model:target(model),metadata,...content,...replacement&&{replacement,changeNote:'依照新版说明校正'}}
  const {preview}=await rpc(full,68,input)
  const body=confirm(preview)
  const saved=await rpc(full,69,body)
  equal((await rpc(full,69,body)).revisionId,saved.revisionId,'H06 idempotent revision')
  equal((await rpc(full,74,{operationId:body.operationId})).receipt.targetId,saved.receipt.targetId,'material receipt lookup')
  return {assetId:saved.receipt.targetId,revisionId:saved.revisionId,expectedVersion:saved.receipt.version}
}

export async function seedMaterial(full,model,inspect=false){
  const uploadId=await stage(full,model,manual(),'pdf',{inspect})
  const metadata={title:'操作手册',category:category('MANUAL'),versionLabel:'初版'}
  const first=await publish(full,model,metadata,{uploadId})
  const source={source:'L1',modelId:model.modelId}
  const current=await publish(full,model,{...metadata,title:'现场手册'},{keepContent:true},first)
  const previous={...first,expectedVersion:current.expectedVersion}
  return {source,current,previous}
}

// Separate isolated scenario: this deliberately waits for the production
// 120-second task deadline. A table lock delays the worker's first write of
// a verified object, without changing the server or its time limit.
export async function materialDeadlineChecks({full,models}){
  const model=models[2]
  const {current,source}=await seedMaterial(full,model)
  let uploadId
  await rows('BEGIN')
  try{
    await rows('LOCK TABLE device_material_objects IN SHARE MODE')
    uploadId=await stage(full,model,manual(180000),'pdf',{replacement:current,invalid:true,pollMs:2000})
  }finally{await rows('ROLLBACK')}
  const {upload}=await rpc(full,66,{uploadId})
  equal([upload.state,upload.reasonCode],['FAILED','TASK_EXPIRED'],'H03 timeout status')
  const [timing]=await rows(`SELECT extract(epoch FROM checked_at-claimed_at) AS elapsed,
    (SELECT count(*) FROM device_material_objects WHERE upload_id=u.id) AS objects,
    (SELECT count(*) FROM device_material_versions WHERE object_id=u.id) AS revisions
    FROM device_material_uploads u WHERE id=$1`,[uploadId])
  check(Number(timing.elapsed)>=119&&Number(timing.elapsed)<130,'H03 unexpected deadline')
  equal([Number(timing.objects),Number(timing.revisions)],[0,0],'H03 timed out content published')
  const existing=await fetchContent(full,await start(full,source,current))
  check(existing.equals(manual()),'H03 failed replacement displaced old version')
  detail('H03 worker deadline',{uploadId,reason:upload.reasonCode,retained:current.revisionId,...timing})
}

async function start(full,source,target,preview=false,historical=false){
  const {delivery}=await rpc(full,preview?58:60,{operationId:uuid(),source,target,historical})
  equal(delivery.revisionId,target.revisionId,'H08 H09 delivery revision')
  return delivery
}
const read=({deliveryId,ticket},action)=>({deliveryId,ticket,operationId:uuid(),...action})
export async function fetchContent(full,delivery,page){
  const chunks=[]
  for(let part=1;part<=512;part++){
    const {chunk}=await rpc(full,page?59:61,read(delivery,page?{read:{page,part}}:{part}))
    const data=Buffer.from(chunk.contentBase64,'base64')
    equal([chunk.deliveryId,chunk.revisionId,chunk.part,chunk.sha256],[delivery.deliveryId,delivery.revisionId,part,sha(data)],'H08 H09 exact part')
    check(data.length<=partLimit,'part too large')
    chunks.push(data)
    if(part===chunk.parts){
      const bytes=Buffer.concat(chunks)
      equal(sha(bytes),chunk.objectSha256,'H02 whole object checksum')
      if(page)check(chunk.page===page&&chunk.width<=2048&&chunk.height<=2048&&data.length&&bytes[0]===255&&bytes[1]===216,'H08 rendered page')
      else equal([sha(bytes),String(bytes.length)],[delivery.sha256,delivery.size],'H09 exact file')
      return bytes
    }
  }
  throw Error('too many parts')
}

async function remove(full,modelId,target){
  const {preview}=await rpc(full,72,{modelId,target,reason:'验收清理'})
  await rpc(full,73,confirm(preview))
}

// Hold the pointer table while the first request has the model lock. Release
// only once both independent HTTP transactions are blocked inside PostgreSQL.
async function coverRace(full,model,list,first,second){
  const input={model:target(model),collectionVersion:list.collectionVersion}
  const ids=[uuid(),uuid()]
  const requests=[]
  await rows('BEGIN')
  try{
    await rows('LOCK TABLE device_material_collections IN SHARE MODE')
    for(const [i,cover] of [first,second].entries()){
      requests.push(rpc(full,70,{...input,operationId:ids[i],cover},i===0?200:409).catch(e=>e))
      let count=0
      for(let j=0;j<100;j++){
        count=Number((await rows("SELECT count(DISTINCT pid) AS n FROM pg_locks WHERE NOT granted"))[0].n)
        if(count>=i+1)break
        await wait(10)
      }
      check(count>=i+1,'C09 concurrent cover requests did not overlap')
    }
  }finally{await rows('ROLLBACK')}
  for(const response of await Promise.all(requests))if(response instanceof Error)throw response
  const applied=await rows("SELECT operation_id FROM device_operations WHERE operation_id=ANY($1::uuid[]) AND outcome='SUCCESS'",[ids])
  equal(applied.map(x=>x.operation_id),[ids[0]],'C09 only the first cover operation committed')
  detail('C09 cover race',{first:first.assetId,second:second.assetId,operation:ids[0],conflict:ids[1]})
}

// No application role is shared between the preview-only field user and
// the library user who also has historical access.
async function fieldReaders(admin,full,modelId){
  const preview='device.material.preview',history='device.material.history'
  const sources=[]
  for(const name of ['资料关联甲','资料关联乙','范围外资料关联丙']){
    const {preview}=await device(full,4,{input:{name,modelId}})
    const {device:row}=await device(full,5,{operationId:uuid(),previewToken:preview.previewToken,confirmDuplicate:preview.duplicate})
    sources.push({source:'L2',modelId,sourceDeviceId:row.deviceId})
  }
  const visible=sources.slice(0,2)
  const fieldId=await account(admin,'fileviewer','两台实物预览员')
  await assign(admin,fieldId,'两台实物预览',['device.item.read',preview],[
    binding('device.item.read',[idScope('device.item.by_id',visible.map(v=>v.sourceDeviceId))]),
    binding(preview,[scope('device.model.via_device')])])
  const historyId=await account(admin,'filepastview','历史预览员')
  await assign(admin,historyId,'历史仅预览',['device.model.read',preview,history],
    [preview,history].map(code=>binding(code,[scope('device.model.library')])))
  const field=await login('fileviewer')
  const versions=await login('filepastview')
  const reopen=async expected=>{
    for(const source of visible){
      const {list}=await rpc(field,54,{source,filter:{category:category('MANUAL'),title:'现场手册'}})
      equal(list.items.map(reference),[expected],'H01 reopen the same manual via each device')
    }
    detail('H01 shared manual',{visible:visible.map(d=>d.sourceDeviceId),...expected})
  }
  return {field,versions,reopen,via:visible[0],other:visible[1],outside:sources[2]}
}

// Exercise both purposes while the same person can still access the model
// via another device. No role, session or material changes during this test.
async function cancellationSources(admin,full,first,second,target){
  const groups=[]
  for(const name of ['交付核对甲组','交付核对乙组']){
    const {receipt}=await device(full,18,{operationId:uuid(),name})
    groups.push(receipt.targetId)
  }
  const manage='device.membership.manage',view=item('read')
  await assign(admin,full.user.id,'交付样本成员维护',[view,manage],[
    all(view),binding(manage,[idScope(item('target_groups'),groups),scope(item('all'))])])
  const membership=async(group,joining,sources)=>{
    const devices=await Promise.all(sources.map(source=>get(full,source.sourceDeviceId)))
    equal((await change(full,group,joining,devices)).counts.success,sources.length,'H12 delivery membership')
  }
  await membership(groups[0],true,[first,second])
  await membership(groups[1],true,[second])
  const actor=await account(admin,'filegroups','组内资料使用者')
  const actions=['device.material.preview','device.material.download']
  await assign(admin,actor,'经组内实物取得资料',[view,...actions],[
    byGroup(view,groups),...actions.map(code=>binding(code,[scope('device.model.via_device')]))])
  const user=await login('filegroups')
  const checks=[]
  for(const preview of [true,false]){
    const method=preview?59:61
    const part=preview?{read:{page:1,part:1}}:{part:1}
    const valid=await start(user,first,target,preview)
    const cancel=read(valid,{cancel:true})
    for(const request of [cancel,cancel,read(valid,{cancel:true})]){
      const reply=await rpc(user,method,request)
      check(reply.cancelled&&!reply.chunk&&!reply.externalUrl&&reply.receipt.targetId===valid.deliveryId,'H12 repeat cancellation')
    }
    await rpc(user,method,read(valid,part),409)
    const retained=await start(user,first,target,preview)
    const lost=await start(user,second,target,preview)
    checks.push({method,part,retained,lost})
  }
  for(const group of groups)await membership(group,false,[second])
  for(const {method,part,retained,lost} of checks){
    const denied=read(lost,{cancel:true})
    await rpc(user,method,denied,404)
    await rpc(user,method,read(lost,part),404)
    check((await rpc(user,method,read(retained,part))).chunk.contentBase64.length>0,'H12 retained independent source')
    const [result]=await rows(`SELECT state,
      (SELECT count(*) FROM audit_logs WHERE operation_id=$2 AND result='SUCCESS') AS successes
      FROM device_material_deliveries WHERE id=$1`,[lost.deliveryId,denied.operationId])
    check(result.state!=='CANCELLED'&&Number(result.successes)===0,'H12 rejected cancellation recorded as successful')
    detail('H12 cancellation source revoked',{method,actor,retained:retained.deliveryId,lost:lost.deliveryId,denied:denied.operationId})
  }
  await membership(groups[0],true,[second])
  for(const {method,part,lost} of checks){
    await rpc(user,method,read(lost,{cancel:true}),409)
    await rpc(user,method,read(lost,part),409)
    const fresh=await start(user,second,target,method===59)
    check((await rpc(user,method,read(fresh,part))).chunk.contentBase64.length>0,'H12 fresh after restoration')
  }
}

export async function materialChecks({admin,full,models}){
  const modelId=models[2].modelId
  const {model}=await device(full,61,{modelId})
  const readerId=await account(admin,'fileretrieve','原件查阅')
  await assign(admin,readerId,'原件查阅',['device.model.read','device.material.download'],
    [binding('device.material.download',[scope('device.model.library')])])
  const deleteId=await account(admin,'filedrop','独立删除')
  await assign(admin,deleteId,'独立资料删除',['device.model.read','device.material.delete'])
  const reader=await login('fileretrieve'),deletion=await login('filedrop')
  const {field,versions:historian,reopen,via,other:secondDevice,outside}=await fieldReaders(admin,full,modelId)
  const {source,current,previous}=await seedMaterial(full,model,true)
  await reopen(current)
  await cancellationSources(admin,full,via,secondDevice,current)
  await rpc(field,54,{source:outside},404)
  await rpc(field,58,{operationId:uuid(),source:outside,target:current,historical:false},404)
  const view=await start(field,via,current,true)
  check(!view.fileName&&!view.sha256&&!view.size,'H08 preview contained original metadata')
  await fetchContent(field,view,1)
  await fetchContent(field,view,2)
  await rpc(field,60,{operationId:uuid(),source:via,target:current,historical:false},403)
  await rpc(field,58,{operationId:uuid(),source:via,target:previous,historical:true},404)
  const past=(await rpc(historian,57,{source,assetId:current.assetId})).list.items[1]
  equal(past.revisionId,previous.revisionId,'H10 history lookup')
  check(past.allowedActions.includes('device.material.preview')&&!past.allowedActions.includes('device.material.download'),'H10 historical actions')
  const historyPage=await fetchContent(historian,await start(historian,source,previous,true,true),1)
  await rpc(historian,60,{operationId:uuid(),source,target:previous,historical:true},403)
  detail('H08 H10 H14 preview only',{viewer:field.user.id,historian:historian.user.id,revisionId:previous.revisionId,pageSha256:sha(historyPage)})
  for(const i of [54,55,56,62,71]){
    const {list}=await rpc(full,i,{...i>=62?{modelId}:{source},filter:{title:'现场手册'}})
    check(list.items.some(x=>x.revisionId===current.revisionId),'H01 action-specific listing '+i)
    check(!JSON.stringify(list).includes('https://'),'H04 no original URL')
  }
  const versions=(await rpc(full,57,{source,assetId:current.assetId})).list.items
  equal(versions.map(x=>x.revisionNo),[2,1],'H06 H07 immutable metadata')
  equal(versions.map(x=>x.metadata.versionLabel),['初版','初版'],'revision labels may repeat')
  const preview=await start(full,source,current,true)
  equal(preview.pages,2,'H08 PDF pages')
  const first=await fetchContent(full,preview,1)
  await fetchContent(full,preview,2)
  const original=await fetchContent(full,await start(full,source,previous,false,true))
  check(original.equals(manual())&&sha(original)!==sha(first),'H08 H09 H10 old original and preview independent')
  await rpc(full,60,{operationId:uuid(),source,target:previous,historical:false},409)
  await rpc(full,61,read(preview,{part:1}),404)
  for(let i=0;i<2;i++){
    const result=await rpc(full,59,read(preview,{cancel:true}))
    check(result.cancelled&&!result.chunk&&result.receipt.targetId===preview.deliveryId,'H12 preview cancellation receipt')
  }
  await rpc(full,59,read(preview,{read:{page:1,part:1}}),409)
  const download=await start(full,source,current)
  await rpc(reader,61,read(download,{part:1}),404)
  const own=await start(reader,source,current)
  await rpc(full,61,read(own,{part:1}),404)
  await rpc(reader,61,read({...own,ticket:download.ticket},{part:1}),404)
  check((await fetchContent(reader,own)).equals(manual()),'H09 H14 independent reader only accepts its own ticket')
  await rpc(reader,58,{operationId:uuid(),source,target:current,historical:false},403,'FORBIDDEN')
  await rpc(full,61,read(download,{part:2}),400)
  await rpc(full,61,read(download,{part:1}))
  const cancelled=await rpc(full,61,read(download,{cancel:true}))
  check(cancelled.cancelled&&!cancelled.chunk&&cancelled.receipt.targetId===download.deliveryId,'H12 download cancellation receipt')
  await rpc(full,61,read(download,{part:2}),409)
  const interrupted=await start(full,source,current)
  const nextUpload=await stage(full,model,manual(180000),'pdf',{replacement:current})
  const third=await publish(full,model,{category:category('MANUAL'),title:'现场手册'},{uploadId:nextUpload},current)
  await reopen(third)
  await rpc(field,59,read(view,{read:{page:2,part:1}}),409)
  const oldOriginal=await fetchContent(full,await start(full,source,{...current,expectedVersion:third.expectedVersion},false,true))
  check(oldOriginal.equals(original),'H06 replaced content still retrievable via history')
  const departing=await login('fileretrieve')
  const delivery=await start(departing,source,third)
  const {chunk}=await rpc(departing,61,read(delivery,{part:1}))
  equal(chunk.parts,2,'C08 partial download before logout')
  await send('POST','/auth/logout',{},departing)
  await rpc(departing,61,read(delivery,{part:2}),401)
  const relogged=await login('fileretrieve')
  await rpc(relogged,61,read(delivery,{part:2}),404)
  check((await fetchContent(relogged,await start(relogged,source,third))).equals(manual(180000)),'C08 same login requires fresh delivery')
  detail('C08 H12 original session ended',{actor:reader.user.id,deliveryId:delivery.deliveryId,stoppedAtPart:2})
  await rpc(full,61,read(interrupted,{part:1}),409)
  await rpc(full,68,{model:target(model),metadata:{category:category('MANUAL'),title:'旧版替换'},keepContent:true,replacement:current,changeNote:'过期'},409)
  const metadata={category:category('SOFTWARE'),title:'配套工具'}
  for(const externalUrl of ['http://example.com/file','https://127.0.0.1/','https://localhost/install','https://user@example.org/file','https://example.org/file?token=x','javascript:void(0)']){
    await rpc(full,68,{model:target(model),metadata,externalUrl},400)
  }
  const externalUrl='https://example.org/guide'
  const link=await publish(full,model,metadata,{externalUrl})
  const links=(await rpc(field,54,{source:via,filter:{category:category('SOFTWARE')}})).list
  check(links.items.some(x=>x.assetId===link.assetId)&&!JSON.stringify(links).includes('example.org'),'H04 preview-only metadata')
  await rpc(field,58,{operationId:uuid(),source:via,target:link,historical:false},409)
  await rpc(field,60,{operationId:uuid(),source:via,target:link,historical:false},403)
  const ext=await start(reader,source,link)
  check(ext.external&&!JSON.stringify(ext).includes(externalUrl),'H04 confirmation before opening')
  await rpc(field,61,read(ext,{openExternal:true}),403)
  equal((await rpc(reader,61,read(ext,{openExternal:true}))).externalUrl,externalUrl,'H04 explicit external URL')
  await rpc(full,58,{operationId:uuid(),source,target:link,historical:false},409)
  await publish(full,model,metadata,{externalUrl:'https://example.org/new'},link)
  const updated=(await rpc(full,57,{source,assetId:link.assetId})).list
  check(!JSON.stringify(updated).includes('https://')&&updated.items.length===2,'H07 external metadata only')
  const pictures=[]
  for(let i=0;i<3;i++)pictures.push(await publish(full,model,{category:category('IMAGE'),title:'型号图片 '+i},{uploadId:await stage(full,model,image(16+i),'png')}))
  const managed=async()=> (await rpc(full,62,{modelId})).list
  const list=await managed()
  equal(list.coverAssetId,pictures[0].assetId,'H05 default cover')
  const thumbnail=await fetchContent(field,await start(field,via,pictures[0],true),1)
  check(!thumbnail.equals(image()),'H05 H08 derived cover only')
  const picturesOnly=(await rpc(reader,55,{source,filter:{category:category('IMAGE')}})).list
  check(picturesOnly.items.length===3&&!/thumbnail|contentBase64/.test(JSON.stringify(picturesOnly)),'H05 original reader got thumbnail')
  await rpc(reader,58,{operationId:uuid(),source,target:pictures[0],historical:false},403)
  for(const [actor,entry,method] of [[field,via,58],[reader,source,60]]){
    for(const target of [{...pictures[0],assetId:pictures[1].assetId},{...pictures[0],revisionId:pictures[2].revisionId}]){
      await rpc(actor,method,{operationId:uuid(),source:entry,target,historical:false},404)
    }
  }
  detail('H04 H05 H14 isolated readers',{reader:reader.user.id,viewer:field.user.id,cover:list.coverAssetId,thumbnailSha256:sha(thumbnail),mismatchedTargets:4})
  await coverRace(full,model,list,pictures[1],pictures[2])
  equal((await managed()).coverAssetId,pictures[1].assetId,'H05 unique cover')
  await coverRace(full,model,await managed(),pictures[2],pictures[0])
  equal((await managed()).coverAssetId,pictures[2].assetId,'C09 alternate cover')
  const {model:other}=await device(full,61,{modelId:models[0].modelId})
  const alternate=(await rpc(full,62,{modelId:other.modelId})).list
  await rpc(full,70,{cover:pictures[2],operationId:uuid(),model:target(other),collectionVersion:alternate.collectionVersion},404)
  await remove(full,modelId,pictures[2])
  check(!(await managed()).coverAssetId,'H05 delete cover')
  const pending=await start(full,source,third)
  await remove(deletion,modelId,third)
  await rpc(full,61,read(pending,{part:1}),404)
  await rpc(full,57,{source,assetId:third.assetId},404)
  const stored=await rows('SELECT count(*) n FROM device_material_versions WHERE asset_id=$1',[third.assetId])
  equal(Number(stored[0].n),3,'H11 retained historical revisions')
  const begin={operationId:uuid(),model:target(model),fileName:'测试.pdf',size:'1',mediaType:'application/pdf',sha256:sha('a')}
  const {upload:{uploadId}}=await rpc(full,63,begin)
  const second=await login('devfull')
  await rpc(second,66,{uploadId},404)
  await rpc(full,67,{operationId:uuid(),uploadId})
  await rpc(full,65,{operationId:uuid(),uploadId,sha256:begin.sha256,parts:1},409)
  const unpublished={model:target(model),metadata:{category:category('MANUAL'),title:'中断后禁止发布'}}
  await rpc(full,68,{...unpublished,uploadId},409)
  const timedOut=await stage(full,model,manual())
  await rows("UPDATE device_material_uploads SET expires_at=clock_timestamp()-interval '1 second' WHERE id=$1",[timedOut])
  equal((await rpc(full,66,{uploadId:timedOut})).upload.state,'EXPIRED','H13 expired ready upload')
  await rpc(full,68,{...unpublished,uploadId:timedOut},409)
  await rows('SELECT device_clean_materials()')
  const released=await rows(`SELECT u.state,count(p.part) AS parts FROM device_material_uploads u
    LEFT JOIN device_material_parts p ON p.upload_id=u.id WHERE u.id=ANY($1::uuid[]) AND u.cleaned_at IS NOT NULL
    GROUP BY u.state ORDER BY u.state`,[[uploadId,timedOut]])
  equal(released.map(x=>[x.state,Number(x.parts)]),[['CANCELLED',0],['EXPIRED',0]],'H13 temporary content reclaimed')
  await fetchContent(field,await start(field,via,pictures[0],true),1)
  detail('H13 expired and cancelled uploads',{cancelled:uploadId,expired:timedOut,retained:pictures[0].revisionId})
  await rpc(full,63,{...begin,operationId:uuid(),size:String(20*1024*1024+1)},400)
  await rpc(full,63,{...begin,operationId:uuid(),fileName:'untrusted.exe'},409)
  const docBytes=readFileSync('/fixture/material.docx')
  const doc=await publish(full,model,{category:category('MANUAL'),title:'设备说明'},{uploadId:await stage(full,model,docBytes,'docx')})
  const docInfo=(await rpc(field,54,{source:via,filter:{title:'设备说明'}})).list.items[0]
  check(docInfo.assetId===doc.assetId&&!docInfo.previewable&&!docInfo.allowedActions.includes('device.material.download'),'H08 DOCX cannot fall back to download')
  await rpc(field,58,{operationId:uuid(),source:via,target:doc,historical:false},409)
  await rpc(field,60,{operationId:uuid(),source:via,target:doc,historical:false},403)
  await rpc(full,58,{operationId:uuid(),source,target:doc,historical:false},409)
  check((await fetchContent(full,await start(full,source,doc))).equals(docBytes),'H08 download-only document')
  const book=readFileSync('/fixture/four.xlsx')
  const workbook=await publish(full,model,{category:category('WIRING'),title:'接线一览'},{uploadId:await stage(full,model,book,'xlsx')})
  check((await fetchContent(reader,await start(reader,source,workbook))).equals(book),'H09 download-only workbook')
  await stage(full,model,readFileSync('/fixture/macro.xlsx'),'xlsx',{invalid:true})
  await stage(full,model,readFileSync('/fixture/external.xlsx'),'xlsx',{invalid:true})
  const broken=await stage(full,model,Buffer.from('not pdf'),'pdf',{invalid:true})
  await stage(full,model,image(5001,5000),'png',{invalid:true})
  await stage(full,model,manual(150000,301),'pdf',{invalid:true})
  const failures=await rows("SELECT count(*) n FROM audit_logs WHERE target_id=$1 AND action='device.material.manage' AND result='FAILURE' AND reason='FAILED'",[broken])
  equal(Number(failures[0].n),1,'C10 failed conversion audit')
  const trace=(await rows('SELECT count(*) AS n FROM audit_logs WHERE target_id=$1 AND action=$2 AND result=$3',[preview.deliveryId,'device.material.preview','SUCCESS']))[0]
  check(Number(trace.n)>=5,'H12 audited preview and cancellation')
  detail('H01-H14 material lifecycle',{assetId:third.assetId,revisions:3,bytes:original.length,sha256:sha(original),rendered:sha(first),deliveryAuditCount:trace.n})
  console.log('H01-H14 material transfer and revision checks, N54-N74 generated requests')
}
