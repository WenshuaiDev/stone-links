import { randomUUID as uuid } from 'node:crypto'
import { writeFileSync } from 'node:fs'
import { check, login, rows, send } from '../../support/http.mjs'
import { binding, commit, config, draft, grant, preview, role, scope, state, subject } from '../../support/access.mjs'
import { account, all, assign, batch as complete, byGroup, change, confirm, count, detail, device, equal, get, idScope, modelTarget, out, target, typeTarget } from './client.mjs'
import { seedMaterial } from './material.mjs'

const read = 'device.item.read', modelRead = 'device.model.read'
const bind = 'device.item.bind_model', replace = 'device.item.replace_model', unbind = 'device.item.unbind_model', batch = 'device.item.batch_bind_model'
const previewFile = 'device.material.preview', download = 'device.material.download', history = 'device.material.history'
const manage = 'device.material.manage', remove = 'device.material.delete'
const rpc = (s,n,...args) => device(s,40+n,...args)
const via = (code,source) => binding(code,[scope(source==='L1'?'device.model.library':'device.model.via_device')])
const linked = (modelId,sourceDeviceId) => ({source:'L2',modelId,sourceDeviceId})
const reason = '核对资料岗位边界'
const view = async (s,path,status=200) => (await send('GET',path,undefined,s,{},status)).value
const future = minutes => new Date(Date.now()+minutes*60000).toISOString()

// Run after the actual correction, full split and mixed-result batch. Trace
// business events back through both audit categories and the detail endpoint.
export async function auditChecks({full}) {
  const auditor = await login('devaudit')
  const path = '/authorization/audits'
  const observed = []
  const trace = async (event,action,category) => {
    const query = (category,extra={}) => path+'?'+new URLSearchParams({
      category:'AUDIT_CATEGORY_'+category,operationId:event.operation_id,...extra,
    })
    await view(full,query(category),403)
    const list = await view(auditor,query(category))
    const commits = list.events.filter(e=>e.result==='AUDIT_RESULT_SUCCESS')
    equal(commits.length,1,'A16 exactly one commit for '+action)
    const row=commits[0]
    equal([row.action,row.actor?.id,row.targetId,row.operationId,row.requestId,row.clientRequestId,row.versionAfter],
      [action,event.actor_id,event.target_id,event.operation_id,event.request_id,event.client_request_id,String(event.version)],
      'A16 original actor, target, version and request for '+action)
    const {event:detailRow}=await view(auditor,path+'/'+row.id)
    equal(detailRow,row,'A16 summary and detail agree')
    safe(detailRow)
    check(!/TMP\.02|previewToken|password|cookie|contentBase64/i.test(detailRow.changeSummary),'A16 confidential fields')
    const other = await view(auditor,query(category==='SECURITY'?'AUTHORIZATION':'SECURITY'))
    check(!other.events.some(e=>e.result==='AUDIT_RESULT_SUCCESS'),'A16 no duplicate category')
    if(event.item_id) {
      equal([row.batchId,row.itemId],[event.batch_id,event.item_id],'A16 item identity')
      const selected=await view(auditor,query(category,{batchId:event.batch_id,itemId:event.item_id,requestId:event.request_id}))
      equal(selected.events.map(e=>e.id),[row.id],'A16 item lookup')
      equal(other.events.filter(e=>e.result==='AUDIT_RESULT_FAILURE'&&e.batchId===event.batch_id&&e.itemId).length,4,'A16 rolled-back items')
      safe(other)
    }
    observed.push({action,operationId:event.operation_id,requestId:event.request_id,auditId:row.id})
  }
  for(const [kind,action] of [['CORRECT','device.model.correct'],['SPLIT','device.type.split']]) {
    const [event]=await rows(`SELECT id,operation_id,actor_id,coalesce(type_id,model_id) AS target_id,version,request_id,client_request_id
      FROM device_catalog_events WHERE event_type=$1 AND actor_id=$2 AND parent_id IS NULL ORDER BY seq DESC LIMIT 1`,[kind,full.user.id])
    check(event,'A16 missing business event '+kind)
    if(kind==='SPLIT') {
      const children=await rows(`SELECT event_type,operation_id,actor_id,request_id FROM device_catalog_events WHERE parent_id=$1`,[event.id])
      check(children.filter(e=>e.event_type==='CLASSIFY').length>=2 && children.filter(e=>e.event_type==='CREATE').length===2 &&
        children.every(e=>e.operation_id===event.operation_id&&e.request_id===event.request_id&&e.actor_id===event.actor_id),
      'A16 split children share the parent transaction')
    }
    await trace(event,action,'SECURITY')
  }
  const [event]=await rows(`SELECT e.operation_id,e.batch_id,e.item_id,e.actor_id,e.device_id AS target_id,e.version,e.request_id,e.client_request_id
    FROM device_events e JOIN users u ON u.id=e.actor_id WHERE u.username='fieldzhang' AND e.event_type='BATCH_BIND_MODEL'
    ORDER BY e.occurred_at DESC LIMIT 1`)
  check(event,'A16 missing mixed batch')
  await trace(event,batch,'AUTHORIZATION')
  detail('A16 correction, split and batch',{observed})
}

async function createType(full,name,parent) {
  const location = parent ? {parent:typeTarget(parent)} : {rootRevision:(await rpc(full,1)).rootRevision}
  return (await rpc(full,4,{operationId:uuid(),input:{name},...location})).type
}
async function createModel(full,type,name,vendorModel) {
  const input = {type:typeTarget(type),name,manufacturer:'型号验证厂',vendorModel,descriptionLines:[],specificationLines:[]}
  const {preview} = await rpc(full,22,{input})
  const {model} = await rpc(full,23,confirm(preview,{confirmModelDuplicate:false}))
  const enable = (await rpc(full,28,{targets:[modelTarget(model)]})).preview
  equal((await complete(full,69,enable)).counts.success,1,'enable access fixture')
  return (await rpc(full,21,{modelId:model.modelId})).model
}
const matrixPath = out+'/catalog-accounts.json'
const matrix = [
  [read],
  [read,previewFile],
  [modelRead,download],
  [modelRead,history],
  [modelRead,history,download],
  [modelRead,manage],
  [modelRead,remove],
]
async function register(full,name,profile) {
  const {preview} = await device(full,4,{input:{name,...profile}})
  const {receipt} = await device(full,5,confirm(preview,{confirmDuplicate:preview.duplicate}))
  return receipt.targetId
}

// Shared by isolated HTTP and browser runs. Only object IDs and fixture
// login names go to the report, never a password, preview token or ticket.
export async function seedCatalogMatrix({admin,full,sevenData}) {
  const model = await createModel(full,await createType(full,'资料授权分类'),'权限样例型号','AUTH-ONE')
  const {modelId} = model
  const sourceDeviceId = await register(full,'权限样例实物',{modelId})
  const {current,previous} = await seedMaterial(full,model)
  const accounts = []
  for(const [i,codes] of matrix.entries()) {
    const index = i+1, username = 'catalogcase'+index
    const id = await account(admin,username,'资料岗位'+index)
    const bindings = codes.flatMap(code => {
      if(code===read) return [binding(code,[idScope('device.item.by_id',[sourceDeviceId])])]
      if([previewFile,download,history].includes(code)) return [via(code,codes.includes(read)?'L2':'L1')]
      return []
    })
    await assign(admin,id,'资料访问样例'+index,codes,bindings)
    accounts.push({username,index,modelId,sourceDeviceId,assetId:current.assetId,revisionId:current.revisionId,previousRevisionId:previous.revisionId})
  }
  if(sevenData) {
    await account(admin,'catalogwizard','资料授权向导演示')
    const cross = await account(admin,'catalogoverlap','交叉来源核验')
    await assign(admin,cross,'通过实验室预览',[read,replace,previewFile],[
      byGroup(read,[sevenData.B]),byGroup(replace,[sevenData.A]),via(previewFile,'L2'),
    ])
    await assign(admin,cross,'站点仅可查看',[read],[byGroup(read,[sevenData.A])])
    // Dedicated copies keep the original seven devices and both specimen
    // groups unchanged. The reader cannot see the existing member of C.
    const copies=[]
    for(const code of ['CACHE-D2','CACHE-D5']) {
      copies.push(await register(full,'资料来源 '+code,{modelId,deviceCode:code}))
    }
    const added=await change(full,sevenData.C,true,await Promise.all(copies.map(id=>get(full,id))))
    equal(added.counts.success,2,'A18 isolated live sources')
    const reader=await account(admin,'catalogcache','资料撤权核验')
    await assign(admin,reader,'仅凭可见来源预览',[read,previewFile],[
      binding(read,[idScope('device.item.by_group',[sevenData.C]),idScope('device.item.by_id',copies)]),
      via(previewFile,'L2'),
    ])
  }
  writeFileSync(matrixPath,JSON.stringify(accounts))
  return accounts
}

const start = (s,source,target,preview=false,historical=false,status=200) =>
  rpc(s,preview?58:60,{operationId:uuid(),source,target,historical},status)
const part = (s,{deliveryId,ticket},status=200) => rpc(s,61,{operationId:uuid(),deliveryId,ticket,part:1},status)
const readPage = (s,{deliveryId,ticket},status=200) => rpc(s,59,{operationId:uuid(),deliveryId,ticket,read:{page:1,part:1}},status)
const safe = object => check(!/contentBase64|externalUrl|thumbnail|https?:\/\/|"ticket"/i.test(JSON.stringify(object)),'A11 body, URL or ticket leaked')

// Run on the empty release installation, before creating any other user or grant.
export async function managedCatalog(admin) {
  const type = await createType(admin,'初始设备类型')
  const model = await createModel(admin,type,'初始设备型号','BOOT-ONE')
  const deviceId = await register(admin,'未关联设备',{direct:{typeId:type.typeId}})
  const {preview} = await device(admin,85,{target:target(await get(admin,deviceId)),model:modelTarget(model)})
  await device(admin,86,confirm(preview,{confirmDifference:preview.differenceRequired,confirmDuplicate:preview.duplicate}))
  const summary = await device(admin,78,{deviceId})
  equal(summary.modelSummary.modelId,model.modelId,'managed account bound a device')
  const {source,current,previous} = await seedMaterial(admin,(await rpc(admin,21,{modelId:model.modelId})).model)
  const opened = await start(admin,source,current,true)
  check((await readPage(admin,opened.delivery)).chunk.contentBase64.length>0,'managed library preview')
  const old = await start(admin,source,previous,false,true)
  check((await part(admin,old.delivery)).chunk.contentBase64.length>0,'managed historical download')
  await start(admin,linked(model.modelId,deviceId),current,true,false,404)
  detail('A01 managed catalog',{actor:admin.user.id,typeId:type.typeId,modelId:model.modelId,deviceId,assetId:current.assetId})
}

async function matrixChecks(f) {
  const accounts = await seedCatalogMatrix(f)
  const {modelId,sourceDeviceId,assetId,revisionId,previousRevisionId} = accounts[0]
  const current = {assetId,revisionId,expectedVersion:'2'}
  const previous = {...current,revisionId:previousRevisionId}
  const {model} = await rpc(f.full,21,{modelId})
  for(const {index,username} of accounts) {
    const actor = await login(username)
    const codes = matrix[index-1]
    const has = code => codes.includes(code)
    const source = has(read)?linked(modelId,sourceDeviceId):{source:'L1',modelId}
    const basic = has(read)?await rpc(actor,38,{deviceId:sourceDeviceId}):await rpc(actor,21,{modelId})
    safe(basic)
    equal((basic.model??basic.modelSummary).modelId, modelId,'A11 basic')
    if(!has(read)) check(!Object.hasOwn(basic,'devices'),'A11 model-only user got device counts')
    if(index===1) check(!JSON.stringify(basic).includes(assetId),'A11 metadata leaked to device reader')
    let listed = false
    for(const [n,code] of [[54,previewFile],[55,download],[56,history],[62,manage],[71,remove]]) {
      const v = await rpc(actor,n,n>=62?{modelId}:{source},has(code)?200:403)
      if(!has(code)) continue
      safe(v)
      const row = v.list.items.find(r=>r.assetId===assetId)
      check(row && row.revisionId===revisionId,'A11 missing current metadata')
      listed = true
    }
    equal(listed,index!==1,'A11 listing')
    const result = await start(actor,source,current,true,false,has(previewFile)?200:403)
    if(has(previewFile)) check((await readPage(actor,result.delivery)).chunk.contentBase64.length>0,'A11 empty preview')
    const currentDownload = await start(actor,source,current,false,false,has(download)?200:403)
    if(has(download)) check((await part(actor,currentDownload.delivery)).chunk.contentBase64.length>0,'A11 empty download')
    const versions = await rpc(actor,57,{source,assetId},has(history)?200:403)
    if(has(history)) {
      safe(versions)
      equal(versions.list.items.map(x=>x.revisionId),[revisionId,previousRevisionId],'A11 versions')
      equal(versions.list.items[1].allowedActions.includes(download),has(download),'A11 historical download action')
    }
    const old = await start(actor,source,previous,false,true,has(download)?has(history)?200:404:403)
    if(has(history)&&has(download)) check((await part(actor,old.delivery)).chunk.contentBase64.length>0,'A11 empty historical content')
    await rpc(actor,68,{model:modelTarget(model),metadata:{title:'新标题',category:'MATERIAL_CATEGORY_MANUAL'},replacement:current,keepContent:true,changeNote:reason},has(manage)?200:403)
    await rpc(actor,72,{modelId,target:current,reason},has(remove)?200:403)
    detail('A11 material matrix',{index,actor:actor.user.id,modelId,assetId,listed,codes})
  }
  return {current,previous,model}
}

export async function accessChecks(f) {
  await roleGuards(f)
  const sample = await matrixChecks(f)
  const scenario = await crossGrant(f,sample,await groupsAndRoles(f,sample))
  await coverage(f,scenario)
  const record = await generations(f,sample,scenario)
  await removeSources(f,sample,scenario,record)
  await expiryAndHistory(f,sample)
  await classification(f,sample,scenario)
  console.log('A01-A11 A14-A18 role, binding, inspection, material metadata, current actions, historical content and restricted actions for seven independent accounts')
}

async function roleGuards({admin}) {
  const {permissions} = await view(admin,'/permissions?module=device&pageSize=100')
  equal(new Set(permissions.map(p=>p.code)).size,41,'A01 active permissions')
  const stored = await rows("select code from scope_versions where scope_domain like 'device.%' order by code")
  const configurable = new Set()
  for(const permissionCode of ['device.membership.manage','device.group.read',previewFile]) {
    const {definitions} = await view(admin,'/scope-definitions?'+new URLSearchParams({intent:'INTENT_CREATE',permissionCode}))
    for(const d of definitions) configurable.add(d.code)
  }
  equal(configurable.size,9,'A01 configurable device scopes')
  check(!configurable.has('device.item.all_target_groups'),'A01 managed scope unavailable to grant editors')
  equal(stored.map(s=>s.code).sort(),[...configurable,'device.item.all_target_groups'].sort(),'A01 all ten device scopes')
  for(const code of [previewFile,download,history]) {
    const p = permissions.find(p=>p.code===code)
    equal(p.conditionalDependencies.filter(d=>d.scopeCode).map(d=>d.permissionCode).sort(),[read,modelRead],'A02 one of two entry points')
    check(p.conditionalDependencies.every(d=>d.sameGrant),'A02 same grant declaration')
  }
  const base = await role(admin,'设备管理专员相近名称',[modelRead])
  const change = permissionCodes => ({expectedVersion:base.version,permissionCodes,reason})
  for(const actions of [[bind],[read,batch],['device.model.correct'],[previewFile],[history]]) {
    await preview(admin,'SetRolePermissions',base.id,change(actions),400,'INVALID_ARGUMENT')
    await send('PUT','/roles/'+base.id+'/permissions',{...change(actions),previewToken:uuid()},admin,{},409,'PREVIEW_STALE')
  }
  const manager = await account(admin,'catalogroles','职责管理')
  await assign(admin,manager,'无敏感管理权',['identity.role.read','identity.role.create','identity.role.configure','identity.role.enable','identity.role.disable','identity.grant.create','identity.grant.update','identity.grant.revoke','identity.grant.suspend'])
  const actor = await login('catalogroles')
  const sensitive = await account(admin,'catalogsensitive','保护岗位')
  const gate = await account(admin,'catalogprotected','仅持受保护管理')
  await assign(admin,gate,'仅保护条件',['identity.grant.manage_protected'])
  const only = await login('catalogprotected')
  await preview(only,'SetRolePermissions',base.id,change([modelRead,remove]),403,'FORBIDDEN')
  await preview(actor,'SetRolePermissions',base.id,change([modelRead,remove]),403,'PROTECTED_OPERATION')
  const protectedRole = await config(admin,base,[modelRead,remove])
  const version = {expectedVersion:protectedRole.version}
  await preview(actor,'SetRolePermissions',base.id,{...version,permissionCodes:[modelRead],reason},403,'PROTECTED_OPERATION')
  await send('POST','/roles/'+base.id+'/copy',{...version,name:'保护复制探测'},actor,{},403,'PROTECTED_OPERATION')
  await preview(actor,'DisableRole',base.id,{...version,reason},403,'PROTECTED_OPERATION')
  const create = {subject:subject(sensitive),draft:draft(protectedRole),reason}
  await preview(actor,'CreateGrant','',create,403,'PROTECTED_OPERATION')
  await preview(only,'CreateGrant','',create,403,'FORBIDDEN')
  const holder = await grant(admin,create.subject,create.draft)
  for(const action of ['SuspendGrant','RevokeGrant']) await preview(actor,action,holder.id,{expectedVersion:holder.version,reason},403,'PROTECTED_OPERATION')

  // The protected recipient cannot be taken over via ordinary user maintenance.
  const maintainer = await account(admin,'catalogmaint','一般用户维护')
  const maintenance = ['identity.user.read','identity.user.reset_password']
  await assign(admin,maintainer,'仅普通账号维护',maintenance,maintenance.map(c=>binding(c,[scope('identity.user.all')])))
  await send('POST','/users/'+sensitive+'/reset-password',{expectedVersion:'1'},await login('catalogmaint'),{},[403,404])
  const self = await role(admin,'本人引用核验',[modelRead])
  const personal = {subject:subject(manager),draft:draft(self),reason}
  await preview(actor,'CreateGrant','',personal,403,'SELF_OPERATION_FORBIDDEN')
  const previous = await count('select count(*) n from grants')
  const request = {subjects:[subject(sensitive),subject(manager)],draft:personal.draft,reason}
  await preview(actor,'BatchCreateGrants','',request,403,'SELF_OPERATION_FORBIDDEN')
  await send('POST','/grants/batch',{...request,previewToken:uuid()},actor,{},403,'SELF_OPERATION_FORBIDDEN')
  equal(await count('select count(*) n from grants'),previous,'A17 batch rollback')
  const own = await grant(admin,subject(manager),draft(self,[],{validFrom:future(60)}))
  await preview(actor,'ReplaceGrant',own.id,{expectedVersion:own.version,reason,draft:draft(self)},403,'SELF_OPERATION_FORBIDDEN')
  const edit = {permissionCodes:[modelRead,manage],reason,expectedVersion:self.version}
  await preview(actor,'SetRolePermissions',self.id,edit,403,'SELF_OPERATION_FORBIDDEN')
  await state(admin,own,'Suspend')
  await preview(actor,'SetRolePermissions',self.id,edit,403,'SELF_OPERATION_FORBIDDEN')
  detail('A01 A02 A03 A17',{roleId:base.id,protectedGrant:holder.id,selfReference:own.id})
}

async function groupsAndRoles({admin,full,models},sample) {
  const {model} = sample
  const ids = []
  for (const [i,profile] of [{modelId:model.modelId},{modelId:model.modelId},{modelId:models[1].modelId},{direct:{typeId:model.typeId}},{modelId:model.modelId}].entries()) {
    ids.push(await register(full,'授权样本 D'+(i+1),profile))
  }
  const groups = []
  for(const name of ['授权核验甲组','授权核验乙组','授权核验空组']) groups.push((await device(full,18,{operationId:uuid(),name})).receipt.targetId)
  const [A,B,C] = groups
  const mover = await account(admin,'catalogtransfer','跨组人员')
  const membership = 'device.membership.manage'
  await assign(admin,mover,'专用组成员维护',[read,membership],[all(read),binding(membership,[idScope('device.item.target_groups',groups),scope('device.item.all')])])
  const actor = await login('catalogtransfer')
  for (const [group,positions] of [[A,[0,1,3]],[B,[1,2,4]]]) {
    const items = await Promise.all(positions.map(i=>get(full,ids[i])))
    equal((await change(actor,group,true,items)).counts.success,3,'A04 membership')
  }
  const zhang = await account(admin,'catalogzhang','张三关联')
  const li = await account(admin,'catalogli','李工资料')
  const grantor = await login('devgrant')
  const zcodes = [read,'device.item.export',bind,replace,unbind,batch,previewFile]
  const zbindings = [byGroup(read,[A,B]),byGroup('device.item.export',[B]),...[bind,replace,unbind,batch].map(c=>byGroup(c,[A])),via(previewFile,'L2')]
  const zrole = await role(await login('devrole'),'设备关联样例',zcodes)
  const lrole = await role(admin,'李工资料维护',[modelRead,previewFile,download,history])
  const lbindings = [previewFile,download,history].map(c=>via(c,'L1'))
  for(const r of [zrole,lrole]) {
    const q = await view(grantor,'/roles/'+r.id+'/permissions?intent=INTENT_CREATE')
    check(!q.role && q.permissions.length===0 && q.candidates.every(v=>v.rolePermissionId===r.associations[v.code]),'A04 candidate projection')
    equal(q.candidates.filter(v=>v.scopeRequired).length,r===zrole?7:3,'A04 no global pseudo conditions')
  }
  await view(grantor,'/users',403)
  await view(grantor,'/permissions',403)
  await rpc(grantor,20,{},403)
  const {subjects} = await view(grantor,'/grant-subjects?kind=SUBJECT_KIND_USER&issuer=identity&intent=INTENT_CREATE&keyword=catalogzhang')
  check(subjects.length===1 && subjects[0].id===zhang,'A04 recipient candidate')
  const q={intent:'INTENT_CREATE',permissionCode:previewFile}
  const defs=(await view(grantor,'/scope-definitions?'+new URLSearchParams(q))).definitions
  equal(defs.map(d=>d.requiresPermission).sort(),[read,modelRead],'A04 source definitions')
  const scopePath='/scope-definitions/device.item.by_group'
  const params={...q,permissionCode:replace,scopeVersion:1}
  const options=await view(grantor,scopePath+'/options?'+new URLSearchParams({...params,keyword:A}))
  equal(options.options.map(x=>x.value),[A],'A04 scope option')
  await send('POST',scopePath+'/validate',{...params,subject:subject(zhang),parameters:{identifierList:{values:[A]}}},grantor)
  const zdraft=draft(zrole,zbindings)
  const create={subject:subject(zhang),draft:zdraft,reason}
  const authorized=(await preview(grantor,'CreateGrant','',create)).value.preview
  check(authorized.warnings.some(v=>v.includes('公共资料'))&&authorized.warnings.some(v=>v.includes('解除')),'A04 linked risks')
  const old = await count('select count(*) n from grants')
  await send('POST','/grants',{...create,previewToken:authorized.previewToken},await login('devgrant'),{},409,'PREVIEW_STALE')
  const first = zdraft.scopes[0],rest = zdraft.scopes.slice(1)
  const swap = binding => [draft(zrole,[binding]).scopes[0],...rest]
  const stale = swap(byGroup(read,[uuid()]))
  const bad = [rest,[first,...zdraft.scopes],[{...first,rolePermissionId:lrole.associations[previewFile]},...rest],
    [{...first,rolePermissionId:read},...rest],stale,swap(binding(read,[scope('device.group.all')])),
    swap(byGroup(read,Array.from({length:101},()=>uuid()))),swap(binding(read,...Array.from({length:11},()=>[scope('device.item.all')]))),
    [...zdraft.scopes.slice(0,-1),draft(zrole,[via(previewFile,'L1')]).scopes[0]]]
  for(const scopes of bad) {
    const body={...create,draft:{...zdraft,scopes}}
    await preview(grantor,'CreateGrant','',body,scopes===stale?409:400,scopes===stale?'SCOPE_STALE':'INVALID_ARGUMENT')
    await send('POST','/grants',{...body,previewToken:authorized.previewToken},grantor,{},[400,409])
  }
  const alternatives = await role(admin,'入口互斥',[read,modelRead,previewFile])
  const mixed = binding(previewFile,[scope('device.model.library')],[scope('device.model.via_device')])
  for(const [r,bindings] of [[alternatives,[all(read),mixed]],[lrole,[via(previewFile,'L2'),...lbindings.slice(1)]]]) {
    const badSource={subject:subject(li),reason,draft:draft(r,bindings)}
    await preview(grantor,'CreateGrant','',badSource,400)
    await send('POST','/grants',{...badSource,previewToken:uuid()},grantor,{},409,'PREVIEW_STALE')
  }
  equal(await count('select count(*) n from grants'),old,'A05 invalid grants persisted')
  const zg=await grant(grantor,subject(zhang),zdraft)
  await grant(grantor,subject(li),draft(lrole,lbindings))
  const z=await login('catalogzhang'), l=await login('catalogli')
  const result=await device(z,1,{})
  equal(result.items.map(v=>v.deviceId).sort(),ids.toSorted(),'A04 five visible devices')
  for(const [i,id] of ids.entries()) {
    const row=result.items.find(v=>v.deviceId===id)
    for(const [code,eligible] of [[bind,i===3],[replace,i<2],[unbind,i<2],['device.item.export',[1,2,4].includes(i)]]) {
      equal(row.allowedActions.includes(code),eligible,'A04 D'+(i+1)+' '+code)
    }
  }
  await device(l,1,{},403)
  detail('A04 A05 A06',{ids,groups,zhang,li,roleId:zrole.id,grantId:zg.id,invalid:bad.length+2})
  return {ids,A,B,C,actor,z,l,zhang,li,zrole,zcodes,zbindings,zg}
}

const rebind = async (admin,record,extra) => (await commit(admin,'ReplaceGrant','PUT','/grants/'+record.id,record.id,{expectedVersion:record.version,reason,...extra})).value.grant
const query = (subjectId,permissionCode,domain,id,values) => ({
  subject:subject(subjectId),permissionCode,targetRef:{domain,id},
  context:Object.entries(values).map(([name,value])=>({name,value})),
})
const materialQuery = (id,action,source,target,history) => query(id,action,'device.model',source.modelId,{
  source:{stringValue:source.source},
  ...source.sourceDeviceId && {source_device_id:{identifier:source.sourceDeviceId}},
  asset_id:{identifier:target.assetId},revision_id:{identifier:target.revisionId},history:{boolean:history},
})
const simulate = async (s,body,allow) => {
  const {value:{inspection}} = await send('POST','/authorization/inspect',body,s)
  equal(inspection.decision,'INSPECTION_DECISION_'+(allow?'ALLOW':'DENY'),'A14 '+body.permissionCode)
  equal(inspection.matchedSources.length>0,allow,'A14 sources '+body.permissionCode)
  safe(inspection)
  return inspection
}
const invalidInspection = async (s,q) => {
  const wrongDomain = {...q.targetRef,domain:'device.group'}
  for(const body of [{...q,context:q.context.slice(1)},{...q,targetRef:wrongDomain},
      {...q,context:[...q.context,{name:'unexpected',value:{boolean:true}}]}]) {
    await send('POST','/authorization/inspect',body,s,{},400,'INVALID_ARGUMENT')
  }
}

async function crossGrant({admin,full,models},sample,scenario) {
  const {model:{modelId},current,previous}=sample
  const {z,zhang,l,li,zbindings,zrole,zg,ids:[one,two],A,B} = scenario
  const next = (await rpc(full,21,{modelId:models[1].modelId})).model
  const bindings=[byGroup(read,[B]),...zbindings.slice(1)]
  const changed = await rebind(admin,zg,{draft:draft(zrole,bindings)})
  await assign(admin,zhang,'张三另一份读权',[read],[byGroup(read,[A])])
  const simulator=await login('devsimulate'), inspector=await login('devinspect')
  for(const [deviceId,permitted] of [[one,false],[two,true]]) {
    const row = await get(z,deviceId)
    equal(row.allowedActions.includes(replace),permitted,'A07 scoped action')
    const request={target:target(row),model:modelTarget(next),oldModelId:modelId,reason}
    const v=await rpc(z,47,request,permitted?200:403)
    const source=linked(modelId,deviceId)
    const p=await start(z,source,current,true,false,permitted?200:404)
    if(permitted) {
      await readPage(z,p.delivery)
      scenario.oldEdit = confirm(v.preview,{confirmDifference:true,confirmDuplicate:true})
    }
    const q=query(zhang,replace,'device.item',deviceId,{model_id:{identifier:next.modelId}})
    await simulate(simulator,q,permitted)
    await simulate(simulator,materialQuery(zhang,previewFile,source,current,false),permitted)
    if(!permitted) continue
    await invalidInspection(simulator,q)
    await invalidInspection(simulator,materialQuery(zhang,previewFile,source,current,false))
    await send('POST','/authorization/inspect',q,z,{},403,'FORBIDDEN')
    await send('POST','/authorization/inspect',q,inspector,{},403,'FORBIDDEN')
    const path='/authorization/effective-permissions?kind=SUBJECT_KIND_USER&issuer=identity&subjectId='+zhang
    await view(simulator,path,403)
    safe(await view(inspector,path))
    await rpc(simulator,47,request,403)
    await start(simulator,source,current,true,false,403)
  }
  const source={source:'L1',modelId}
  for (const [item,old] of [[current,false],[previous,true]]) {
    for(const code of [previewFile,download,history]) await simulate(simulator,materialQuery(li,code,source,item,old),true)
    await start(l,source,item,false,old)
    await start(l,source,item,true,old)
  }
  await simulate(simulator,materialQuery(li,download,linked(modelId,two),current,false),false)
  await simulate(simulator,materialQuery(li,download,source,previous,false),false)
  await simulate(simulator,materialQuery(zhang,previewFile,linked(modelId,two),previous,true),false)
  await start(z,linked(modelId,two),previous,true,true,404)
  await start(l,linked(modelId,two),current,false,false,404)
  detail('A07 A14 A15',{zhang,li,sources:[one,two],sameGrant:changed.id})
  return {...scenario,changed,bindings,simulator}
}

async function generations({admin},sample,scenario) {
  const {model:{modelId},current} = sample
  const {z,zhang,zcodes,zrole,changed,ids:[,two],bindings,oldEdit} = scenario
  const source=linked(modelId,two)
  const nextBindings=[...bindings,via(download,'L2')]
  let r=await config(admin,zrole,[...zcodes,download])
  await start(z,source,current,false,false,403)
  await start(z,source,current,true)
  r=await config(admin,r,[...zcodes.filter(code=>code!==previewFile),download])
  r=await config(admin,r,[...zcodes,download])
  check(r.associations[previewFile]!==zrole.associations[previewFile],'A08 reintroduced generation')
  await start(z,source,current,true,false,403)
  const validity={validFrom:changed.validFrom,validUntil:future(45)}
  const only=(await preview(admin,'ReplaceGrant',changed.id,{expectedVersion:changed.version,validity,reason})).value.preview
  equal([only.effectiveAdded,only.effectiveRemoved],[[],[]],'A08 validity-only')
  let g=await rebind(admin,changed,{validity})
  await start(z,source,current,true,false,403)
  await start(z,source,current,false,false,403)
  await get(z,two)
  g=await rebind(admin,g,{draft:draft(r,nextBindings)})
  await start(z,source,current,true)
  const original=(await start(z,source,current)).delivery
  g=await state(admin,g,'Suspend')
  await part(z,original,403)
  await rpc(z,48,oldEdit,403)
  g=await state(admin,g,'Resume')
  await part(z,original,409)
  await rpc(z,48,oldEdit,409)
  const oldRole=(await start(z,source,current)).delivery
  const toggle=async(verb,role) => (await commit(admin,verb+'Role','POST','/roles/'+role.id+'/'+verb.toLowerCase(),role.id,
    {expectedVersion:role.version,reason})).value.role
  const disabled=await toggle('Disable',r)
  await part(z,oldRole,403)
  await toggle('Enable',disabled)
  await part(z,oldRole,409)
  detail('A08 A10',{zhang,grantId:g.id,roleId:r.id,acceptedVersion:g.acceptedRoleVersion})
  return g
}

async function removeSources({admin,full},sample,scenario,g) {
  const {model:{modelId},current}=sample
  const {actor,z,B,ids:[,two,,,five]}=scenario
  const revoked=(await start(z,linked(modelId,two),current)).delivery
  const other=await start(z,linked(modelId,five),current)
  equal((await change(actor,B,false,[await get(full,two)])).counts.success,1,'A18 first removal')
  await part(z,revoked,404)
  await start(z,linked(modelId,two),current,false,false,404)
  await part(z,other.delivery)
  const last=await start(z,linked(modelId,five),current)
  await part(z,last.delivery)
  equal((await change(actor,B,false,[await get(full,five)])).counts.success,1,'A18 final removal')
  await part(z,last.delivery,404)
  await start(z,linked(modelId,five),current,false,false,404)
  await state(admin,g,'Revoke')
  await start(z,linked(modelId,five),current,false,false,403)
  const auditor=await login('devaudit')
  const path='/authorization/audits?category=AUDIT_CATEGORY_SECURITY&operationId='+last.receipt.operationId
  await view(z,path,403)
  const audit=await view(auditor,path)
  check(audit.events.some(e=>e.actor?.id===z.user.id && e.action===download && e.itemId===current.revisionId),'A16 download audit')
  safe(audit)
  const auth=await view(auditor,path.replace('_SECURITY','_AUTHORIZATION'))
  equal(auth.total,'0','A16 segregated categories')
  detail('A16 A18',{revoked:revoked.deliveryId,other:last.delivery.deliveryId,operationId:last.receipt.operationId,revisionId:current.revisionId})
}

async function classification({admin,full},sample,{simulator}) {
  const parent = await createType(full,'调类权限祖先')
  const child = await createType(full,'调类权限叶子',parent)
  const model = await createModel(full,child,'调类权限型号','AUTH-RESTORE')
  const {preview:disable} = await rpc(full,11,{target:typeTarget((await rpc(full,2,{typeId:parent.typeId})).type),reason})
  await rpc(full,12,confirm(disable))
  const blocked = (await rpc(full,21,{modelId:model.modelId})).model
  check(!blocked.available,'A14 disabled ancestor')
  const root = (await rpc(full,1)).rootRevision
  const destination = (await rpc(full,2,{typeId:sample.model.typeId})).type
  const oldType = (await rpc(full,2,{typeId:child.typeId})).type
  const id = await account(admin,'catalogclass','调整分类人员')
  const moves=['device.type.read','device.type.move',modelRead,'device.model.classify']
  const enables=['device.type.read','device.type.enable',modelRead,'device.model.enable']
  await assign(admin,id,'迁移分类',moves)
  await assign(admin,id,'仅可另行启用',enables)
  const actor = await login('catalogclass')
  const move = query(id,'device.type.move','device.type',child.typeId,{to_root:{boolean:true}})
  const classify = query(id,'device.model.classify','device.model',model.modelId,{type_id:{identifier:destination.typeId}})
  for(const q of [move,classify]) {
    await invalidInspection(simulator,q)
    const only=await simulate(simulator,{subject:q.subject,permissionCode:q.permissionCode},true)
    check(only.reasonCodes.includes('FEATURE_ONLY'),'A14 global assertion presented as target validation')
  }
  for(const allowed of [false,true]) {
    if(allowed) await assign(admin,id,'同一授权允许恢复',[...new Set([...moves,...enables])])
    await simulate(simulator,move,allowed)
    await simulate(simulator,classify,allowed)
    const v = await rpc(actor,7,{target:typeTarget(oldType),rootRevision:root},allowed?200:403)
    if(allowed) check(v.preview.confirmRestore,'A14 explicit restoration confirmation')
    const {preview:result} = await rpc(actor,34,{targets:[modelTarget(blocked)],type:typeTarget(destination),reason})
    equal(result.items[0].result,allowed?'READY':'FAILED','A14 classification live decision')
    if(!allowed) equal(result.items[0].reasonCode,'FORBIDDEN','A14 activation requirement')
  }
  detail('A14 P19 P31',{id,modelId:model.modelId,typeId:child.typeId,restoredOnlyWithinGrant:true})
}

async function coverage({admin},{A,B,C}) {
  const id=await account(admin,'catalogimpact','来源核算')
  const roleRead=await role(admin,'来源核算专读',[read])
  const proposal=(ids,extra={})=>draft(roleRead,[byGroup(read,ids)],extra)
  const add=ids=>grant(admin,subject(id),proposal(ids))
  const revoke=g=>({id:g.id,expectedVersion:g.version})
  const before=async g=>(await preview(admin,'RevokeGrant',g.id,{expectedVersion:g.version,reason})).value.preview
  const a=await add([A]),ab=await add([A,B]),empty=await add([C])
  for(const [g,loses,warning] of [[a,false,'来源减少'],[ab,true,'部分目标失去权限'],[empty,false,'当前范围没有目标']]) {
    const p=await before(g)
    equal(p.effectiveRemoved.includes(read),loses,'A09 overlap '+warning)
    if(g!==empty) check(p.warnings.some(w=>w.includes(warning)),'A09 '+warning)
  }
  const group={items:[a,ab,empty].map(revoke),reason}
  const allGone=(await preview(admin,'BatchRevokeGrants','',group)).value.preview
  check(allGone.effectiveRemoved.includes(read) && !allGone.warnings.some(v=>v.includes('当前目标仍由其他来源覆盖')),'A09 joint loss')
  await commit(admin,'BatchRevokeGrants','POST','/grants/batch-revoke','',group)
  const noTargets=await add([C])
  const blank=await before(noTargets)
  check(blank.warnings.some(s=>s.includes('当前范围没有目标')) && blank.effectiveRemoved.length===0,'A09 empty group')
  const from=future(10)
  const scheduled=(await preview(admin,'CreateGrant','',{subject:subject(id),draft:proposal([A],{validFrom:from}),reason})).value.preview
  check(scheduled.effectiveAdded.length===0 && scheduled.warnings.some(w=>w.includes('计划生效时间')&&w.includes('+08:00')),'A09 scheduled grant not immediate')
  detail('A09',{recipient:id,removed:allGone.effectiveRemoved,empty:blank.effectiveRemoved,future:scheduled.effectiveAdded})
}

async function expiryAndHistory({admin},sample) {
  const id=await account(admin,'catalogexpires','期限和历史来源')
  const actor=await login('catalogexpires')
  const {current,previous,model:{modelId}}=sample
  const source={source:'L1',modelId}
  const dl=await role(admin,'限时原件',[modelRead,download])
  const until=future(0.1)
  await grant(admin,subject(id),draft(dl,[via(download,'L1')],{validUntil:until}))
  const old=(await start(actor,source,current)).delivery
  await assign(admin,id,'分开授予的历史',[modelRead,history],[via(history,'L1')])
  await start(actor,source,previous,false,true,404)
  await assign(admin,id,'原件的另一条来源',[modelRead,download],[via(download,'L1')])
  await new Promise(resolve=>setTimeout(resolve,Math.max(0,Date.parse(until)-Date.now()+100)))
  await part(actor,old,409)
  const active=await start(actor,source,current)
  await part(actor,active.delivery)
  // A single grant still cannot mix a library source with a device source.
  await assign(admin,id,'同一授权不同资料来源',[read,modelRead,download,history],[all(read),via(download,'L1'),via(history,'L2')])
  await start(actor,source,previous,false,true,404)
  await start(actor,source,current)
  await rpc(actor,57,{source,assetId:current.assetId})
  detail('A10 A14',{recipient:id,initial:old.deliveryId,restarted:active.delivery.deliveryId})
}
