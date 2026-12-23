import {randomUUID as uuid} from 'node:crypto'
import {appendFileSync,writeFileSync} from 'node:fs'
import {check,rows} from '../../support/http.mjs'
import {count,device,equal,out} from '../../contract/device/client.mjs'

export async function catalogScale({full}) {
  const nTypes=2000-await count('SELECT count(*) n FROM device_types WHERE deleted_at IS NULL')
  const nModels=10000-await count('SELECT count(*) n FROM device_models WHERE deleted_at IS NULL')
  check(nTypes>14&&nModels>2000,'unexpected baseline catalogue size')
  // Keep the 12-level path distinct from the two split candidates at 13 and 14.
  await rows(`INSERT INTO device_types(id,parent_id,name,created_by,updated_by)
    SELECT md5('type'||i)::uuid,CASE WHEN i>1 THEN md5('type'||(CASE WHEN i<=12 THEN i-1 ELSE 1 END))::uuid END,
      '规模分类'||i,$2,$2 FROM generate_series(1,$1::int) i ORDER BY i`,[nTypes,full.user.id])
  await rows(`INSERT INTO device_models(id,type_id,code,name,manufacturer,vendor_model,status,created_by,updated_by)
    SELECT md5('model'||i)::uuid,md5('type'||(CASE WHEN i<=500 THEN 13 WHEN i<=1000 THEN 14 ELSE 15+(i-1001)%($2::int-14) END))::uuid,
      'SCALE-M-'||lpad(i::text,5,'0'),'规模型号'||i,'规模厂商'||(i%20),'品型'||i,
      CASE WHEN i<=1000 THEN 'PENDING' ELSE 'ENABLED' END,$3,$3 FROM generate_series(1,$1::int) i`,[nModels,nTypes,full.user.id])
  await rows('ANALYZE device_types;ANALYZE device_type_paths;ANALYZE device_models')
  const ids=async(prefix,size)=>(await rows("SELECT md5($1::text||i)::uuid id FROM generate_series(1,$2::int) i ORDER BY i",[prefix,size])).map(x=>x.id)
  const typeIds=await ids('type',nTypes),modelIds=await ids('model',nModels)
  equal(await count('SELECT count(*) n FROM device_types WHERE deleted_at IS NULL'),2000,'V08 catalogue type total')
  equal(await count('SELECT count(*) n FROM device_models WHERE deleted_at IS NULL'),10000,'V08 model total')
  equal(await count('SELECT max(depth)+1 n FROM device_type_paths'),12,'V08 maximum path depth')
  const plans=[]
  for (const [label,sql,args] of [
    ['tree','SELECT id,path_names,leaf,available FROM device_type_view WHERE parent_id=$1 ORDER BY sort_order,name,id LIMIT 20',[typeIds[0]]],
    ['models',`SELECT id,code,catalog_stamp,path_names FROM device_model_view WHERE strpos(upper(code COLLATE "C"),$1)>0 ORDER BY updated_at DESC,id LIMIT 20`,['SCALE-M-01']],
  ]) plans.push({label,sql,plan:await rows('EXPLAIN (ANALYZE,BUFFERS,FORMAT JSON) '+sql,args)})
  writeFileSync(out+'/catalog-plans.json',JSON.stringify(plans))
  console.log('V08 prepared 2000 types, depth 12, 10000 models')
  return {typeIds,modelIds}
}

const modelRef=({modelId,version:expectedVersion,catalogStamp})=>({modelId,expectedVersion,catalogStamp})
export async function catalogLoad({full,label}) {
  check(['idle','busy'].includes(label),'unknown catalogue load')
  const call=(n,input)=>device(full,40+n,input)
  const name='规模分类'+(label==='idle'?'13':'14')
  const type=(await call(1,{keyword:name})).items.find(t=>t.name===name)
  check(type?.leaf,'V09 split base')
  const {typeId,version:expectedVersion,treeStamp}=type
  const read=async pages=>{
    const models=[]
    for(let page=1;page<=pages;page++){
      const result=await call(20,{typeId,page,pageSize:100})
      equal(result.total,'500','V09 complete model set')
      models.push(...result.items)
    }
    return models
  }
  const models=await read(5)
  const {draftId}=await call(15,{operationId:uuid(),target:{typeId,expectedVersion,treeStamp},
    children:[{childKey:'a',input:{name:'振弦式'}},{childKey:'b',input:{name:'电阻式'}}],reason:'性能验收'})
  for(let i=0;i<3;i++){
    const assignments=models.slice(i*200,i*200+200).map((x,index)=>({model:modelRef(x),childKey:index%2?'a':'b'}))
    await call(16,{operationId:uuid(),draftId,part:i+1,assignments})
  }
  const split=(await call(17,{draftId,totalParts:3})).preview
  equal(split.assignments.length,500,'V09 split preview')
  let start=performance.now()
  const {receipt,children}=await call(18,{operationId:uuid(),previewToken:split.previewToken})
  const splitMs=Math.ceil(performance.now()-start)
  equal(children.length,2,'V09 split children')
  for(const child of children)
    equal(await count('SELECT count(*) n FROM device_models WHERE type_id=$1',[child.typeId]),250,'V09 split allocation')
  equal(await count("SELECT count(*) n FROM audit_logs WHERE operation_id=$1 AND result='SUCCESS'",[receipt.operationId]),1,'V09 one split audit')
  equal(await count("SELECT count(*) n FROM device_catalog_events WHERE operation_id=$1 AND event_type='CLASSIFY'",[receipt.operationId]),500,'V09 split child events')
  const enable=(await call(28,{targets:(await read(2)).map(modelRef)})).preview
  equal(enable.counts.ready,200,'V09 enable candidates')
  const {batchId,previewToken}=enable
  const operationId=uuid()
  start=performance.now()
  let result=(await call(29,{operationId,batchId,previewToken})).batch
  // Recover from a deliberately discarded response using the operation, not a new submission.
  const recovered=(await call(37,{operationId,batchId})).batch
  equal(recovered.counts,result.counts,'V09 recovered first segment')
  result=recovered
  for(let segment=1;result.continuation;segment++){
    check(segment<200,'V09 model batch failed to advance')
    result=(await call(29,{operationId,batchId,continuation:result.continuation})).batch
  }
  const enableMs=Math.ceil(performance.now()-start)
  equal(result.counts.success,200,'V09 enabled items')
  equal(await count("SELECT count(*) n FROM device_catalog_events WHERE batch_id=$1 AND event_type='ENABLE'",[batchId]),200,'V09 enable history')
  equal(await count("SELECT count(*) n FROM audit_logs WHERE batch_id=$1 AND result='SUCCESS'",[batchId]),200,'V09 enable audit')
  const summary={label,splitMs,split:500,enableMs,enabled:result.counts.success,splitOperationId:receipt.operationId,operationId,batchId}
  appendFileSync(out+'/catalog-performance.ndjson',JSON.stringify(summary)+'\n')
  console.log('V09',JSON.stringify(summary))
  check(splitMs<=5000&&enableMs<=30000,'V09 catalogue performance budget')
}
