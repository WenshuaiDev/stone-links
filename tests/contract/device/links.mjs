import {randomUUID as uuid} from 'node:crypto'
import {login,check} from '../../support/http.mjs'
import {binding,scope} from '../../support/access.mjs'
import {account,all,assign,batch,byGroup,change,confirm,detail,device,download,equal,file,filter,get,idScope,item,list,modelTarget,save,start,target,typeTarget,upload} from './client.mjs'
import {publish,seedMaterial} from './material.mjs'

const register=async(user,input)=>{
 const {preview}=await device(user,4,{input})
 return (await device(user,5,confirm(preview,{confirmDuplicate:preview.duplicate}))).device
}
const confirmations=x=>x.items.filter(i=>i.result==='DUPLICATE').map(i=>({itemId:i.itemId,confirmDifference:i.differenceRequired,confirmDuplicate:i.duplicate}))
const reason='复核出厂铭牌和现场记录'
const kindType='CHOICE_KIND_TYPE',kindModel='CHOICE_KIND_MODEL'
const group=async (full,name)=>(await device(full,18,{operationId:uuid(),name})).receipt.targetId
const transition=async (full,method,ds,options={})=>{
 const {preview}=await device(full,method,{items:ds.map(target),...options})
 return batch(full,method+1,preview)
}
export async function seven({full,admin,models,types,svc}){
 const [m1,m2,m3]=models
 const A=await group(full,'野外观测站 A'),B=await group(full,'实验室 B'),C=await group(full,'其他组')
 const manage="device.membership.manage"
 await assign(admin,svc.devfull,"七台样本分组",[item("read"),manage],[all(item("read")),binding(manage,[idScope(item("target_groups"),[A,B,C]),scope(item("all"))])])
 const ids=[]
 for(const [index,name] of ['1 号应变计','2 号应变计','3 号应变计','备用应变计','退役应变计','1 号采集器','外站应变计'].entries()){
  const profile=index===3?{direct:{typeId:types.应变传感器.typeId,manufacturer:'现场待核实'}}:{modelId:(index===6?m2:index===5?m3:m1).modelId}
  ids.push((await register(full,{name,deviceCode:'SPEC-D'+(index+1),...profile})).deviceId)
 }
 const devices=(...numbers)=>Promise.all(numbers.map(n=>get(full,ids[n-1])))
 for(const [id,ns] of [[A,[1,2,4]],[B,[2,3,5]],[C,[7]]])equal((await change(full,id,true,await devices(...ns))).counts.success,ns.length,'sample assigned')
 equal((await transition(full,8,await devices(1,3,6,7))).counts.success,4,'4 enabled')
 equal((await transition(full,10,await devices(3))).counts.success,1,'D3 disabled')
 equal((await transition(full,12,await devices(5),{reason})).counts.success,1,'D5 retired')
 const actor=await account(admin,'fieldzhang','张三现场')
 const ops=['read','bind_model','replace_model','unbind_model','batch_bind_model','export'].map(item)
 const preview='device.material.preview'
 await assign(admin,actor,'现场分类维护',[...ops,preview],[...ops.map(code=>byGroup(code,code===item('read')?[A,B]:code===item('export')?[B]:[A])),binding(preview,[scope('device.model.via_device')])])
 const classifier=await account(admin,'fieldclass','分类员')
 await assign(admin,classifier,'应变分类细分',['device.type.read','device.type.create','device.type.split','device.model.read','device.model.classify'])
 const li=await account(admin,'fieldli','李工')
 const actions=['preview','download','history'].map(name=>'device.material.'+name)
 await assign(admin,li,'型号库资料使用',['device.model.read',...actions],actions.map(action=>binding(action,[scope('device.model.library')])))
 const z=await login('fieldzhang')
 const query={groupIds:[A,B],modelIds:[m1.modelId]}
 equal((await list(z)).total,'5','seven visible')
 equal((await list(z,{groupIds:[A,B]})).total,'5','seven group union')
 const result=await list(z,query)
 equal(result.total,'4','U11 M1')
 equal(Object.values(result.distribution),['1','1','1','1'],'U11 distribution')
 const manual=await seedMaterial(full,m1)
 detail('§1 seven U11',{A,B,C,ids,models:models.map(m=>m.modelId),actor,assetId:manual.current.assetId})
 return {ids,A,B,C,devices,z,manual}
}
export async function split(full,types,models){
 const children=['振弦式','电阻式'].map((name,i)=>({childKey:'c'+i,input:{name}}))
 const {draftId}=await device(full,55,{operationId:uuid(),target:typeTarget(types.应变传感器),children,reason})
 const assignments=models.slice(0,2).map((m,i)=>({model:modelTarget(m),childKey:'c'+i}))
 await device(full,56,{operationId:uuid(),draftId,part:1,assignments})
 const {preview}=await device(full,57,{draftId,totalParts:1})
 const applied=await device(full,58,confirm(preview))
 return children.map(c=>applied.children.find(x=>x.childKey===c.childKey).typeId)
}
export async function linkChecks(f){
 const {admin,full,types,models,registrar}=f
 const {ids,A,B,devices,z,manual}=await seven(f)
 const selection={selection:{deviceIds:ids.slice(0,5)}},eligible=[ids[1],ids[2],ids[4]]
 const {preview,eligibleCount}=await device(z,32,selection)
 equal(eligibleCount,3,'X08 only three')
 await device(z,33,confirm(preview,{confirmedDeviceIds:ids.slice(0,5)}),409)
 await download(z,await start(z,selection,eligible),'seven')
 const exportJob=await start(z,{filter:filter({groupIds:[A,B]})})
 await download(z,exportJob,'seven-filter')
 // Public file revisions do not change the device export projection.
 await publish(full,models[0],{title:'修订后现场手册',category:'MATERIAL_CATEGORY_MANUAL'},{keepContent:true},manual.current)
 await device(z,35,{exportId:exportJob.exportId,part:1})
 const [left,right]=await split(full,types,models)
 await device(z,35,{exportId:exportJob.exportId,part:1},409)
 for(let i=0;i<2;i++)models[i]=(await device(full,61,{modelId:models[i].modelId})).model
 const [one,two]=models.map(modelTarget)
 for(const [typeId,includeDescendants,n] of [[types.应变传感器.typeId,true,6],[types.应变传感器.typeId,false,2],[left,true,3],[right,true,1]]){
  equal((await list(full,{typeIds:[typeId],includeDescendants})).total,String(n),'U12 frozen path '+n)
 }
 equal((await list(z,{typeIds:[right]})).total,'0','A12 hidden')
 const [d1,d2,d3,d4,d5,d6]=await devices(1,2,3,4,5,6)
 equal(d5.effectiveType.pathNames,['传感器','应变传感器'],'U12 retired path')
 for(const kind of [kindType,kindModel]){
  check(Number((await device(z,79,{kind})).total)>0,'N39 visible choices')
  check(Number((await device(full,80,{kind})).total)>0,'N40 options')
 }
 const maker=await account(admin,'directcreator','设备登记专员')
 const create=[item('read'),item('create')]
 const own=binding(item('read'),[scope(item('created_by_me'))])
 await assign(admin,maker,'仅本人登记',create,[own,all(item('create'))])
 const me=await login('directcreator')
 const entry=await register(me,{name:'父类无型号',direct:{typeId:types.传感器.typeId}})
 check(entry.ungrouped&&!entry.modelSummary,'U01 direct')
 await device(me,8,{items:[target(entry)]},403)
 await assign(admin,maker,'本人启用',[item('read'),item('enable')],[own,binding(item('enable'),[scope(item('created_by_me'))])])
 equal((await transition(me,8,[entry])).counts.success,1,'U01 enable')
 const fromModel=await register(me,{name:'由型号直接建档',modelId:one.modelId})
 equal(fromModel.manufacturer,'甲厂','U02 automatic manufacturer')
 await device(me,4,{input:{name:'不合法',direct:{typeId:types.传感器.typeId},modelId:one.modelId}},400)
 await device(me,41,{},403)
 await device(me,60,{},403)
 await device(full,81,{target:target(await get(full,entry.deviceId))})
 await device(z,82,{target:target(d4)})
 await device(z,83,{target:target(d1)})
 await device(z,84,{items:[target(d4)]})
 const bind={target:target(d4),model:one}
 const first=(await device(z,85,bind)).preview
 check(first.differenceRequired,'U05 difference')
 equal((await get(full,d4.deviceId)).manufacturer,d4.manufacturer,'U05 cancel')
 await device(z,86,confirm(first),409)
 const changeId=confirm((await device(z,85,bind)).preview,{confirmDifference:true,confirmDuplicate:false})
 const linked=(await device(z,86,changeId)).device
 await device(z,86,changeId)
 equal([linked.deviceCode,linked.status,linked.groups,linked.manufacturer],[d4.deviceCode,d4.status,d4.groups,'甲厂'],'U05 association')
 equal((await device(z,78,{deviceId:d4.deviceId})).modelSummary.modelId,one.modelId,'N38')
 equal((await list(z,{typeIds:[left]})).total,'4','U05 propagated')
 const replace={target:target(d1),model:two,oldModelId:one.modelId,reason}
 await device(z,87,{...replace,reason:''},400)
 await device(z,87,{...replace,model:one},409)
 await device(z,87,{...replace,oldModelId:uuid()},409)
 await device(z,87,{...replace,target:target(d3)},403)
 const correction=(await device(z,87,replace)).preview
 equal((await get(full,d1.deviceId)).modelSummary.modelId,one.modelId,'U06 keep old before confirm')
 const corrected=(await device(z,88,confirm(correction,{confirmDifference:true,confirmDuplicate:true}))).device
 equal(corrected.manufacturer,'乙厂','U06 new manufacturer')
 await device(z,3,{deviceId:ids[0]},403)
 const detached=(await device(z,89,{target:target(corrected),oldModelId:two.modelId,reason})).preview
 const direct=(await device(z,90,confirm(detached))).device
 check(!direct.modelSummary&&direct.manufacturer==='乙厂'&&direct.effectiveType.typeId===right,'U08 direct snapshot')
 const items=[direct,d2,d3,d4,d5,d6].map(target)
 await device(z,91,{items:[items[0],items[0]],model:one},400)
 await device(z,91,{items:Array.from({length:201},()=>({...items[0],deviceId:uuid()})),model:one},400)
 const request={items,model:one}
 const plan=(await device(z,91,request)).preview
 const complete=await batch(z,92,plan,{confirmations:confirmations(plan)})
 equal([complete.counts.success,complete.counts.skipped,complete.counts.failed],[1,1,4],'U09 batch isolation')
 const result=(await device(z,93,{operationId:complete.operationId,batchId:complete.batchId})).batch
 equal(result.counts,complete.counts,'N53 result')
 check(!JSON.stringify(result).includes(d6.name),'U10 hidden')
 const history=await device(full,3,{deviceId:ids[0]})
 check(history.items.some(e=>e.eventType==='REPLACE_MODEL'),'U13 history')
 await excelChecks(full,registrar,one)
 await scaleVisibility(f)
 detail('U01-U16 X01-X10 N38-N53',{ids,batch:complete.batchId,operation:complete.operationId,exportId:exportJob.exportId})
}
async function excelChecks(full,registrar,model){
 const {preview}=await device(registrar,27,file('references'))
 equal(preview.items.map(x=>x.matchedBy),['MODEL_CODE','VENDOR_MODEL','TYPE_PATH'],'X02 references')
 const result=await batch(registrar,29,preview,{confirmedRowNumbers:[]})
 equal(result.counts.success,3,'X02')
 equal((await get(full,result.items[0].deviceId)).serialNumber,'000012','X02 leading zero')
 const extra=await upload(registrar,'six',[4])
 equal([extra.counts.success,extra.counts.skipped,extra.counts.failed],[3,1,2],'X05 six rows')
 save('six-failures',(await device(registrar,31,{batchId:extra.batchId})).workbook)
 const corrected=await upload(registrar,'six-fixed')
 equal(corrected.counts.success,2,'X06 reimport')
 const live=()=>Promise.all(corrected.items.map(x=>get(full,x.deviceId)))
 const pair=await live()
 const link=async rows=>(await device(full,91,{items:rows.map(target),model})).preview
 const apply=plan=>batch(full,92,plan,{confirmations:confirmations(plan)})
 const links=await link(pair)
 const edit=await device(full,6,{target:target(pair[0]),input:{changedFields:['DEVICE_FIELD_REMARK'],remark:'预检后变更'}})
 await device(full,7,confirm(edit.preview))
 const first=await apply(links)
 equal([first.counts.success,first.counts.failed],[1,1],'X06 independent conflict')
 equal((await apply(await link([(await live())[0]]))).counts.success,1,'X06 retry only failed binding')
 check((await live()).every((x,i)=>x.deviceId===pair[i].deviceId&&x.modelSummary.modelId===model.modelId),'X06 both registrations preserved')
 const failed=(await device(registrar,27,file('conflicts'))).preview
 equal(failed.counts.failed,4,'X03 X04 mismatch')
}

// Material authorization starts at a particular device. Another visible item
// never extends that ticket, even when it references the same model.
export async function scaleVisibility({admin,svc,full,types,registrar},browser=false){
 const create=async(input)=>{
  const {preview}=await device(full,62,{input:{descriptionLines:[],specificationLines:[],...input}})
  return (await device(full,63,confirm(preview,{confirmModelDuplicate:preview.duplicateModel}))).model
 }
 const type=typeTarget(types.计)
 const initial=await create({type,code:'BOUND-300',manufacturer:'样本厂',name:'组间交叉验证',vendorModel:'隔离样本'})
 const modelId=initial.modelId
 const refresh=async()=>(await device(full,61,{modelId})).model
 const enable=(await device(full,68,{targets:[modelTarget(initial)]})).preview
 equal((await batch(full,69,enable)).counts.success,1,'A12 active model')
 const model=await refresh()
 const {current}=await seedMaterial(full,model)
 const many=await upload(registrar,'bound')
 equal(many.counts.success,300,'A12 all registered by import')
 const filterModel={modelIds:[modelId]}
 const data=await list(full,filterModel)
 equal(data.total,'300','A12 full count')
 const [first,second,...rest]=data.items
 const A=await group(full,'二十台甲组'),B=await group(full,'二十台乙组')
 const manage='device.membership.manage'
 await assign(admin,svc.devfull,'可见性样本安装',[item('read'),manage],[all(item('read')),binding(manage,[idScope(item('target_groups'),[A,B]),scope(item('all'))])])
 const membership=async(id,ds,join)=>change(full,id,join,await Promise.all(ds.map(d=>get(full,d.deviceId))))
 equal((await membership(A,data.items.slice(0,15),true)).counts.success,15,'A12 first group')
 equal((await membership(B,data.items.slice(10),true)).counts.success,10,'A12 second group')
 const actor=await account(admin,'boundvisible','可见性现场用户')
 const preview='device.material.preview',read=item('read'),exp=item('export')
 await assign(admin,actor,'二十台导出与预览',[read,exp,preview],[byGroup(read,[A,B]),byGroup(exp,[A,B]),binding(preview,[scope('device.model.via_device')])])
 const person=await login('boundvisible')
 const view=async()=>{
  const query={...filterModel,groupIds:[A,B]}
  const shown=await list(person,query)
  equal([shown.total,shown.distribution.pending,shown.items.length],['20','20',20],'A12 20 unique devices')
  equal(shown.items.map(x=>x.deviceId).sort(),data.items.map(x=>x.deviceId).sort(),'A12 exact set')
  equal((await device(person,1,{filter:filter(query),page:2})).items.length,0,'A12 last page')
  equal((await device(person,32,{filter:filter(query)})).eligibleCount,20,'A12 20 exportable')
  equal((await device(person,79,{kind:kindModel})).total,'1','A12 visible filter')
 }
 await view()
 await download(person,await start(person,{filter:filter({...filterModel,groupIds:[A,B]})}),'visible-twenty')
 await assign(admin,actor,'独立查看全部型号',['device.model.read'])
 await view()
 const stats=(await device(person,61,{modelId})).devices
 check(stats&&Object.values(stats).some(n=>n==='20')&&!JSON.stringify(stats).includes('300'),'A12 model lookup obeys device scope')
 if(browser) return
 const via=d=>({source:'L2',modelId,sourceDeviceId:d.deviceId})
 const issueTicket=(source,expected=200)=>device(person,98,{operationId:uuid(),target:current,source,historical:false},expected)
 const readPage=({deliveryId,ticket},expected)=>device(person,99,{operationId:uuid(),deliveryId,ticket,read:{page:1,part:1}},expected)
 const ticket=(await issueTicket(via(first))).delivery
 await membership(A,[first],false)
 await readPage(ticket,[403,404,409])
 await issueTicket(via(first),404)
 const alternate=(await issueTicket(via(second))).delivery
 await readPage(alternate,200)
 await membership(B,data.items.slice(10),false)
 await membership(A,rest.slice(0,13),false)
 equal((await list(person)).total,'1','A13 one remaining source')
 const before=await get(full,second.deviceId)
 const unbind=(await device(full,89,{target:target(before),oldModelId:modelId,reason})).preview
 await device(full,90,confirm(unbind))
 await readPage(alternate,[403,404,409])
 await issueTicket(via(second),404)
 await issueTicket({...via(second),modelId:uuid()},404)
 await issueTicket({source:'L1',modelId},404)
 await assign(admin,actor,'独立预览来源',['device.model.read',preview],[binding(preview,[scope('device.model.library')])])
 await readPage((await issueTicket({source:'L1',modelId})).delivery,200)
 await issueTicket(via(second),404)
 // A disabled duplicate hardware version still makes vendor-based import ambiguous.
 await create({type,manufacturer:'样本厂',name:'另一硬件版本',vendorModel:'隔离样本',hardwareVersion:'V2'})
 const ambiguous=(await device(registrar,27,file('ambiguous'))).preview
 equal(ambiguous.items[0].reasonCode,'MODEL_AMBIGUOUS','X03 pending version also counted')
 const x=(await device(registrar,27,file('stale-model'))).preview
 const off=(await device(full,70,{targets:[modelTarget(await refresh())],reason})).preview
 equal((await batch(full,71,off)).counts.success,1,'U08 disable while associated')
 const after=await batch(registrar,29,x,{confirmedRowNumbers:[]})
 equal([after.counts.success,after.counts.failed],[1,1],'X07 unrelated import row survives')
 const existing=await get(full,first.deviceId)
 const edit=(await device(full,6,{target:target(existing),input:{changedFields:['DEVICE_FIELD_REMARK'],remark:'停用后仅补录备注'}})).preview
 equal((await device(full,7,confirm(edit))).device.modelSummary.modelId,modelId,'U04 preserve disabled association')
 const keep=(await device(full,89,{target:target(await get(full,first.deviceId)),oldModelId:modelId,reason})).preview
 const direct=(await device(full,90,confirm(keep))).device
 equal(direct.manufacturer,'样本厂','U08 preserve disabled model value')
 await device(full,85,{target:target(direct),model:modelTarget(await refresh())},409)
 const fix=(await device(full,66,{target:modelTarget(await refresh()),changedFields:['IDENTITY_FIELD_MANUFACTURER'],manufacturer:'更正后的厂商',reason})).preview
 await device(full,67,confirm(fix,{confirmModelDuplicate:fix.duplicateModel,confirmDeviceDuplicate:fix.duplicateDevice}))
 equal((await get(full,first.deviceId)).manufacturer,'样本厂','U08 no propagation after detachment')
 detail('A12 A13 H14 U04 U08 X03 X07',{actor,modelId,registered:300,visible:20,shared:5,first:first.deviceId,second:second.deviceId})
}

// Browser-only samples distinguish literal punctuation and paths sharing a long prefix.
export async function selectionExamples({full,types}){
 await register(full,{name:'厂商全名核对',deviceCode:'FULL-MAKER',direct:{typeId:types.计.typeId,manufacturer:'Alpha, Inc.，仪器厂'}})
 const {rootRevision}=await device(full,41)
 const parent=(await device(full,44,{operationId:uuid(),rootRevision,input:{name:'根'.repeat(40)}})).type
 for(const name of ['子'.repeat(40),'子'.repeat(30)+'新']){
  await device(full,44,{operationId:uuid(),parent:typeTarget(parent),input:{name}})
 }
}
