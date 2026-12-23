import {randomUUID as uuid} from 'node:crypto'
import {check, login} from '../../support/http.mjs'
import {account, all, assign, batch, confirm, detail, device, equal, file, get, item, list, modelTarget, target, typeTarget} from './client.mjs'

// Keep the history and duplicate tests independent of the seven-device walkthrough.
export async function effectChecks({full,admin,types}) {
 const rpc = (i,...args) => device(full,i,...args)
 const preview = async (i,input) => (await rpc(i,input)).preview
 const apply = async (i,input,extra) => rpc(i+1,confirm(await preview(i,input),extra))
 const reason = '逐台复核铭牌'
 const root = async name => (await rpc(44,{operationId:uuid(),rootRevision:(await rpc(41)).rootRevision,input:{name}})).type
 const parent = await root('环境仪器')
 const leaf = (await rpc(44,{operationId:uuid(),parent:typeTarget(parent),input:{name:'温度'}})).type
 const dst = await root('温度计')
 const type = async t => typeTarget((await rpc(42,{typeId:t.typeId})).type)
 const manufacturer = '仪器厂'
 const modelInput = {code:'THERMO-11',name:'测温仪',type:await type(leaf),manufacturer,vendorModel:'TT-11',descriptionLines:[],specificationLines:[]}
 const newModel = async input => (await apply(62,{input},{confirmModelDuplicate:false})).model
 const {modelId} = await newModel(modelInput)
 const model = async () => (await rpc(61,{modelId})).model
 const ref = async () => modelTarget(await model())
 const status = async i => equal((await batch(full,i+1,await preview(i,{targets:[await ref()],...i===70?{reason}:{}}))).counts.success,1,'model state '+i)
 await status(68)
 const direct = {direct:{typeId:leaf.typeId,manufacturer}}
 const linked = {modelId}
 const input = (source,serialNumber) => ({name:'温度监测设备',serialNumber,...source})
 const create = async (source,serial) => {
  const p=await preview(4,inputRequest(source,serial))
  return (await rpc(5,confirm(p,{confirmDuplicate:p.duplicate}))).device
 }
 function inputRequest(source,serial) {return {input:input(source,serial)}}
 const transition = async (i,row,options={}) => batch(full,i+1,await preview(i,{items:[target(row)],...options}))
 const read = row => get(full,row.deviceId)
 const history = async (row,eventType='MODEL_CHANGED',actor=full) => (await device(actor,3,{deviceId:row.deviceId,eventType})).items
 const update = async (row,values,expected=200) => rpc(6,{target:target(row),input:{changedFields:Object.keys(values).map(k=>'DEVICE_FIELD_'+k.replace(/[A-Z]/g,c=>'_'+c).toUpperCase()),...values}},expected)
 const rename = async (t,name) => apply(45,{target:await type(t),changedFields:['TYPE_FIELD_NAME'],name})
 const classify = async t => equal((await batch(full,75,await preview(74,{targets:[await ref()],type:await type(t),reason}),{confirmRestore:false})).counts.success,1,'U13 classify')

 const readerId = await account(admin,'historyonly','仅设备历史')
 const codes = [item('read'),item('history')]
 await assign(admin,readerId,'仅设备事件历史',codes,codes.map(all))
 const reader = await login('historyonly')
 const before = await create(linked,'BEFORE')
 const frozen = await create(linked,'FROZEN')
 equal((await transition(12,frozen,{reason})).counts.success,1,'U12 retire')
 const snapshot = await read(frozen)
 const plain = await create(direct,'DIRECT')
 const deleted = await create(linked,'DELETED')
 await rpc(14,{items:[target(deleted)],reason},400)
 const beforeCount = (await list(full,{modelIds:[modelId]})).total
 equal((await transition(14,deleted)).counts.success,1,'U14 delete linked')
 equal(Number((await list(full,{modelIds:[modelId]})).total),Number(beforeCount)-1,'U14 reverse count')
 check((await model()).firstUsedAt,'U14 no reset')
 check((await create({...direct,deviceCode:deleted.deviceCode},'NEW-ID')).deviceId!==deleted.deviceId,'U14 released physical code')
 for(const [serial,hit] of [['BEFORE',true],['FROZEN',true],['DIRECT',true],['DELETED',false]]) {
  equal((await preview(4,inputRequest(direct,serial))).duplicate,hit,'U03 key '+serial)
 }
 const patched=(await update(plain,{directTypeId:dst.typeId})).preview
 check(!patched.duplicate,'U03 edit excludes self')
 equal((await rpc(7,confirm(patched))).device.effectiveType.typeId,dst.typeId,'U04 change direct type')
 await update(before,{directManufacturer:'伪造'},400)
 await update(before,{modelId:uuid()},400)
 const pair=[await create(direct,'PAIR'),await create(direct,'PAIR')]
 const bindPlan=async rows=>preview(91,{items:rows.map(target),model:await ref()})
 const undecided=await bindPlan(pair)
 check(undecided.items.every(x=>x.duplicate),'U10 duplicate per device')
 equal((await batch(full,92,undecided,{confirmations:[]})).counts.skipped,2,'U10 skip unconfirmed')
 const plan=await bindPlan(pair)
 const command={...confirm(plan),batchId:plan.batchId,confirmations:plan.items.map(x=>({itemId:x.itemId,confirmDuplicate:true,confirmDifference:false}))}
 const result=(await rpc(92,command)).batch
 equal(result.counts.success,2,'U10 confirmed original siblings')
 equal((await rpc(92,command)).batch.counts,result.counts,'C06 lost response')
 await rpc(92,{...command,confirmations:[]},409)
 for(const row of pair)equal((await history(row,'BATCH_BIND_MODEL')).length,1,'C06 one event')
 const single=await create(direct,'UNIQUE')
 equal((await batch(full,92,await bindPlan([single]),{confirmations:[]})).counts.success,1,'U09 self is not duplicate')
 await rename(parent,'环境测量')
 await rename(leaf,'温度探头')
 const paths=await history(before,'TYPE_CHANGED',reader)
 equal(paths.length,2,'U13 once per effective path event')
 equal(paths[1].changes.map(c=>[c.before,c.after]),[['环境仪器 / 温度','环境测量 / 温度']],'U13 ancestral suffix snapshot')
 check(paths.every(e=>!e.actor),'P08 no catalog operator')
 await classify(dst)
 const after=await create(linked,'AFTER')
 const detach=async row=>(await apply(89,{target:target(await read(row)),oldModelId:modelId,reason})).device
 const preserved=await detach(before)
 await classify(leaf)
 for(const row of [before,after]) equal((await history(row)).length,1,'U13 interval '+row.serialNumber)
 equal((await history(frozen)).length,0,'U12 retired interval')
 equal((await history(frozen,'TYPE_CHANGED')).length,0,'U12 retired path interval')
 // The first segment is committed. A catalog change cannot affect that result,
 // but must invalidate the old preview for each unstarted matching row.
 const segment=await preview(27,file('mixed-model'))
 const first={operationId:uuid(),batchId:segment.batchId,previewToken:segment.previewToken,confirmedRowNumbers:[]}
 const started=(await rpc(29,first)).batch
 check(started.continuation&&started.counts.success>0&&started.counts.success<=20,'C05 import first segment')
 const renameModel = await apply(64,{target:await ref(),changedFields:['MODEL_FIELD_NAME','MODEL_FIELD_SPECIFICATION'],name:'精密测温仪',specificationLines:['目录内部参数'],descriptionLines:[]})
 let final=started
 while(final.continuation)final=(await rpc(29,{operationId:first.operationId,batchId:segment.batchId,continuation:final.continuation,confirmedRowNumbers:[]})).batch
 equal([final.counts.success,final.counts.failed],[started.counts.success+1,21-started.counts.success],'C05 X07 import revalidation')
 const repeated=(await rpc(29,first)).batch
 equal(repeated.counts,final.counts,'C06 repeat import result')
 const {batch:lookedUp}=await rpc(30,{batchId:segment.batchId})
 const {batch:binding}=await rpc(93,{operationId:command.operationId,batchId:command.batchId})
 for(const prior of [repeated,lookedUp,binding,(await rpc(92,command)).batch]) {
  const row=prior.items[0]
  check(row.result==='SUCCESS'&&row.deviceId&&row.current&&!row.modelSummary&&!row.effectiveType&&!row.catalogStamp,'D29 D30 N52 N53 catalog edits do not rewrite receipts')
 }
 equal(renameModel.model.name,'精密测温仪','U12 rename model')
 const projected=await history(after,'MODEL_CHANGED',reader)
 equal(projected[0].changes.map(c=>c.field),['modelName'],'P08 public projection')
 check(!projected[0].actor&&!JSON.stringify(projected).includes('目录内部参数'),'P08 hidden details')
 equal((await read(frozen)).modelSummary,snapshot.modelSummary,'U12 frozen model')
 equal((await read(frozen)).effectiveType,snapshot.effectiveType,'U12 frozen ancestors')
 equal((await read(before)).effectiveType,preserved.effectiveType,'U13 no retroactive changes')
 await status(70)
 const stopped=await read(after)
 const remark=(await update(stopped,{remark:'停用型号不影响实物备注'})).preview
 equal((await rpc(7,confirm(remark))).device.modelSummary.modelId,modelId,'U04 still linked')
 const left=await detach(after)
 await rpc(85,{target:target(left),model:await ref()},409)
 await apply(66,{target:await ref(),changedFields:['IDENTITY_FIELD_MANUFACTURER'],manufacturer:'更正后仪器厂',reason},{confirmDeviceDuplicate:true,confirmModelDuplicate:false})
 equal((await read(after)).manufacturer,manufacturer,'U08 detached manufacturer')
 equal((await read(after)).effectiveType,left.effectiveType,'U08 detached type')
 const blank={...modelInput,type:await type(leaf),code:'REUSE-MODEL',vendorModel:'REUSE'}
 const old=await newModel(blank)
 await apply(72,{target:modelTarget(old),reason})
 const fresh=await newModel(blank)
 check(old.modelId!==fresh.modelId,'U16 reused only code')
 await rpc(4,inputRequest({modelId:old.modelId},'STALE'),[404,409])
 const intersection=await list(full,{ungrouped:true,associationState:'ASSOCIATION_STATE_DIRECT',keyword:'温度监测设备'})
 check(Number(intersection.total)>0&&intersection.items.every(x=>x.ungrouped&&!x.modelSummary),'U16 empty relationships independent')
 const held=await create({direct:{typeId:types.计.typeId}},'HELD')
 await rpc(85,{target:target(held),model:modelTarget(old)},[404,409])
 const active=await create({direct:{typeId:types.计.typeId}},'TRANSITION')
 equal((await transition(8,active)).counts.success,1,'U15 first enable')
 for(const [i,n,opts] of [[8,0],[12,0,{reason}],[10,1],[10,0]]) {
  const x=await transition(i,await read(active),opts)
  equal(x.counts.success,n,'U15 transition '+i)
  if(!n)equal(x.items[0].reasonCode,'INVALID_STATE','U15 invalid state')
 }
 await update(await read(active),{deviceCode:'ALREADY-USED'},409)
 await rpc(12,{items:[target(await read(active))],reason:''},400)
 equal((await transition(12,await read(active),{reason})).counts.success,1,'U15 retirement')
 detail('U03 U04 U08 U09 U10 U12 U13 U14 U15 U16 C06 effects',{modelId,device:before.deviceId,retired:frozen.deviceId,events:paths.map(e=>e.eventId),batch:plan.batchId,operation:command.operationId})
}
