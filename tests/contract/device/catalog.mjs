import {randomUUID as uuid} from 'node:crypto'
import {check} from '../../support/http.mjs'
import {batch, confirm, detail, device, equal} from './client.mjs'

const typeRef = ({typeId,version:expectedVersion,treeStamp}) => ({typeId,expectedVersion,treeStamp})
const modelRef = ({modelId,version:expectedVersion,catalogStamp}) => ({modelId,expectedVersion,catalogStamp})

// Exercise N01–37 with client-visible identifiers, optimistic versions and
// immutable receipts. Negative wire tests send the unnormalized input.
export async function catalogChecks({full}) {
  const call = (n,body={},...expected) => device(full,40+n,body,...expected)
  const preview = async(n,body) => (await call(n,body)).preview
  const getType = async typeId => (await call(2,{typeId})).type
  const getModel = async modelId => (await call(21,{modelId})).model
  const root = async input => (await call(4,{rootRevision:(await call(1)).rootRevision,operationId:uuid(),input})).type
  const child = async(parent,input) => (await call(4,{parent:typeRef(parent),operationId:uuid(),input})).type
  const confirmType = async(n,body,extra={}) => (await call(n+1,confirm(await preview(n,body),extra))).type
  const reason = '目录契约验收'
  const name = '光'.repeat(40)
  const first = await root({name})
  equal(first.sortOrder,1000,'T01 V04 omitted order')
  const leafName = '纤'.repeat(40)
  const leaf = await child(first,{name:leafName,sortOrder:1})
  equal(leaf.sortOrder,1,'T01 V04 minimum order')
  equal((await call(1,{pathQuery:name+'/'+leafName})).items.map(x=>x.typeId),[leaf.typeId],'V04 path search')
  for (const input of [{name:'A',sortOrder:0},{name:'A/B'},{name:' '},{name:'x'.repeat(65)}])
    await call(4,{operationId:uuid(),parent:typeRef(first),input},400,'INVALID_ARGUMENT')
  const second = await root({name:'另一个根'})
  const same = await child(second,{name:leafName})
  equal((await call(1,{keyword:leafName})).items.map(x=>x.typeId).sort(),[leaf.typeId,same.typeId].sort(),'T01 search across parents')
  await child(second,{name:'TEMP'})
  const duplicate = await call(4,{operationId:uuid(),parent:typeRef(second),input:{name:' temp '}},409,'STATE_CONFLICT')
  equal(duplicate.detailCode,'TYPE_NAME_TAKEN','T02 duplicate')
  const update = {target:typeRef(same),changedFields:['TYPE_FIELD_NAME','TYPE_FIELD_DESCRIPTION','TYPE_FIELD_SORT_ORDER'],name:'移动叶',description:'说明',sortOrder:2}
  const renamed = await confirmType(5,update)
  await call(5,update,409,'VERSION_CONFLICT')
  await call(7,{target:typeRef(first),parent:typeRef(leaf)},400,'INVALID_ARGUMENT')
  const moved = await confirmType(7,{target:typeRef(renamed),parent:typeRef(first)},{confirmRestore:false})
  equal(moved.pathIds,[first.typeId,same.typeId],'T04 subtree moved')
  const off = await confirmType(11,{target:typeRef(first),reason})
  const stopped = await getType(moved.typeId)
  check(!stopped.available && stopped.enabled && stopped.blockedBy===first.typeId,'T06 ancestor disable')
  const restore = await preview(7,{target:typeRef(stopped),rootRevision:(await call(1)).rootRevision})
  check(restore.confirmRestore,'T11 restore warning')
  await call(8,confirm(restore,{confirmRestore:false}),400,'INVALID_ARGUMENT')
  const restored = (await call(8,confirm(restore,{confirmRestore:true}))).type
  check(restored.available && !restored.parentId,'T11 restore availability')
  await confirmType(9,{target:typeRef(off)})
  const removed = await call(14,confirm(await preview(13,{target:typeRef(restored),reason})))
  equal((await call(19,{operationId:removed.receipt.operationId})).receipt.targetId,restored.typeId,'T07 deletion receipt')
  equal((await call(3,{typeId:restored.typeId})).items[0].eventType,'DELETE','T07 deleted history')
  const active = await getType(leaf.typeId)
  const modelInput = {type:typeRef(active),name:'光纤温度计',manufacturer:'甲企业',vendorModel:'TMP.01',hardwareVersion:'V1.0',
    descriptionLines:['多行','说明'],specificationLines:['第 1 行','','第 3 行']}
  const create = async input => {
    const p = await preview(22,{input})
    return (await call(23,confirm(p,{confirmModelDuplicate:p.duplicateModel}))).model
  }
  const one = await create({...modelInput,code:'abc-01'})
  equal(one.code,'ABC-01','M01 uppercase')
  equal(one.status,'MODEL_STATUS_PENDING','M01 pending')
  equal(one.specificationLines,modelInput.specificationLines,'V04 specification lines')
  await call(22,{input:{...modelInput,descriptionLines:['a\nb']}},400,'INVALID_ARGUMENT')
  await call(22,{input:{...modelInput,status:'MODEL_STATUS_ENABLED'}},400,'INVALID_ARGUMENT')
  await call(22,{input:{...modelInput,code:'aBc-01'}},409,'STATE_CONFLICT')
  const dup = await preview(22,{input:{...modelInput,manufacturer:'甲企业',vendorModel:'tmp.01',hardwareVersion:'V2'}})
  equal(dup.matchingModels.map(x=>x.modelId),[one.modelId],'M03 duplicate independent from hardware')
  await call(23,confirm(dup,{confirmModelDuplicate:false}),409,'STATE_CONFLICT')
  const two = (await call(23,confirm(dup,{confirmModelDuplicate:true}))).model
  check(/^MDL-[0-9]{8,}$/.test(two.code),'M01 automatic model code')
  const versions = await call(20,{typeId:active.typeId,keyword:modelInput.name,manufacturer:modelInput.manufacturer,
    pathQuery:name+'/'+leafName,status:'MODEL_STATUS_PENDING',available:false})
  equal(versions.items.map(row=>row.hardwareVersion).sort(),['V1.0','V2'],'M03 distinguish hardware revisions in list')
  const stale = await preview(22,{input:modelInput})
  const patch = {target:modelRef(one),changedFields:['MODEL_FIELD_NAME','MODEL_FIELD_CODE','MODEL_FIELD_SPECIFICATION'],
    code:'test-cat-1',name:'新型号',descriptionLines:[],specificationLines:['新规格','第二行']}
  for(const bad of [{changedFields:'MODEL_FIELD_NAME'},{changedFields:['MODEL_FIELD_NAME','MODEL_FIELD_NAME']},
      {changedFields:['MODEL_FIELD_NAME']},{manufacturer:'越权字段'},{hardwareVersion:'伪造版本'},
      {typeId:active.typeId},{type:typeRef(active)},{codeLocked:false},{firstUsedAt:'2020-01-01T00:00:00Z'}])
    await call(24,{...patch,...bad},400,'INVALID_ARGUMENT')
  await call(26,{target:modelRef(one),changedFields:['IDENTITY_FIELD_VENDOR_MODEL'],vendorModel:'TMP.02',reason,code:'NEW-CODE'},400,'INVALID_ARGUMENT')
  const edited = (await call(25,confirm(await preview(24,patch)))).model
  equal(edited.descriptionLines,one.descriptionLines,'M07 omitted description')
  equal(edited.specificationLines,patch.specificationLines,'V04 update specification')
  await call(23,confirm(stale,{confirmModelDuplicate:true}),409,'PREVIEW_STALE')
  const correct = await preview(26,{target:modelRef(edited),changedFields:['IDENTITY_FIELD_VENDOR_MODEL'],vendorModel:'TMP.02',reason})
  const corrected = (await call(27,confirm(correct,{confirmModelDuplicate:false,confirmDeviceDuplicate:false}))).model
  equal(corrected.vendorModel,'TMP.02','M08 corrected identity')
  const incomplete = await create({type:typeRef(active),name:'缺少厂商',descriptionLines:[],specificationLines:[]})
  equal(incomplete.completeness.requiredMissing,['manufacturer','vendorModel'],'M09 missing core fields')
  const p = await preview(28,{targets:[modelRef(corrected),modelRef(incomplete),modelRef(two)]})
  const enabled = await batch(full,69,p)
  equal([enabled.counts.success,enabled.counts.failed],[2,1],'M09 M10 partial enable')
  equal((await call(37,{operationId:enabled.operationId,batchId:enabled.batchId})).batch.counts,enabled.counts,'N37 results')
  const both = await Promise.all([corrected.modelId,two.modelId].map(getModel))
  const disabled = await batch(full,71,await preview(30,{targets:[modelRef(both[1])],reason}))
  equal(disabled.counts.success,1,'M10 disable')
  const live = (await call(20,{typeId:active.typeId})).items
  equal(live.length,3,'M01 listed all model states')
  await call(4,{operationId:uuid(),parent:typeRef(active),input:{name:'未细分'}},409,'STATE_CONFLICT')
  await call(13,{target:typeRef(active),reason},409,'STATE_CONFLICT')
  const children = ['数字式','模拟式'].map((name,i)=>({childKey:'c'+i,input:{name}}))
  const {draftId} = await call(15,{operationId:uuid(),target:typeRef(active),children,reason})
  const assignments = live.map(m=>({childKey:m.modelId===two.modelId?'c1':'c0',model:modelRef(m)}))
  const put = {draftId,part:1,assignments}
  await call(16,{...put,operationId:uuid()})
  await call(16,{...put,operationId:uuid()})
  await call(16,{...put,operationId:uuid(),assignments:assignments.slice(1)},409,'STATE_CONFLICT')
  const plan = await preview(17,{draftId,totalParts:1})
  equal(plan.assignments.length,3,'T08 all models assigned')
  const split = await call(18,confirm(plan))
  equal(split.children.length,2,'T10 both nodes created')
  equal((await call(19,{operationId:split.receipt.operationId})).children.length,2,'T10 split replay')
  const dst = await getType(split.children.find(c=>c.childKey==='c1').typeId)
  const targets = await Promise.all([one.modelId,two.modelId].map(getModel))
  const classify = await preview(34,{targets:targets.map(modelRef),type:typeRef(dst),reason})
  const classified = await batch(full,75,classify,{confirmRestore:false})
  equal([classified.counts.success,classified.counts.skipped],[1,1],'M11 classify independently')
  equal((await call(36,{modelId:one.modelId,action:'CLASSIFY'})).items.length,2,'M13 model history')
  const unused = await getModel(incomplete.modelId)
  const deleted = await call(33,confirm(await preview(32,{target:modelRef(unused),reason})))
  equal((await call(37,{operationId:deleted.receipt.operationId})).receipt.targetId,unused.modelId,'M04 deletion receipt')
  const replacement = await create({type:typeRef(dst),name:'重用型号码',code:unused.code,descriptionLines:[],specificationLines:[]})
  check(replacement.modelId!==unused.modelId,'M04 released code has a new owner')
  detail('N01-N37 T01-T11 M01-M14 V04',{root:first.typeId,model:one.modelId,split:split.receipt.operationId,batch:classified.batchId})
  console.log('T01 N01-N37 catalogue lifecycle, full split, identity changes, masks and mixed batches verified')
}
