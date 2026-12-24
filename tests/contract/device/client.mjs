import {randomUUID as uuid} from "node:crypto"
import {readFileSync,writeFileSync,appendFileSync} from "node:fs"
import {base,login,send,rows,check} from "../../support/http.mjs"
import {role,grant,subject,draft,scope,binding,ordinary} from "../../support/access.mjs"
import {methods} from "./contract.mjs"

let generatedClient
let observeExchange
export function observeRequests(record){observeExchange=record}
export let wireInput
export function useWireInput(parse){wireInput=parse}
export function useClient(send){ generatedClient=send }
export const out=process.env.EVIDENCE_DIR
export const ok=new Map()
export const rejected=new Set()
export const detail=(name,data)=>appendFileSync(out+"/assertions.ndjson",JSON.stringify({name,...data})+"\n")
export const filter=(extra={})=>({statuses:[],typeIds:[],manufacturers:[],modelIds:[],groupIds:[],...extra})
export const target=d=>({deviceId:d.deviceId,expectedVersion:d.version,expectedMembershipVersion:d.membershipVersion,catalogStamp:d.catalogStamp})
export const confirm=(x,extra={})=>({operationId:uuid(),previewToken:x.previewToken,...extra})
export const file=name=>({fileName:name+".xlsx",contentBase64:readFileSync("/fixture/"+name+".xlsx").toString("base64")})
export const save=(name,book)=>writeFileSync(out+"/"+name+".xlsx",Buffer.from(book.contentBase64,"base64"))
export const wait=ms=>new Promise(resolve=>setTimeout(resolve,ms))
export const equal=(actual,expected,why)=>check(JSON.stringify(actual)===JSON.stringify(expected),why)
export const count=async(sql,params)=>Number((await rows(sql,params))[0].n)

export async function device(s,i,input={},expected=200,reason,opts={}){
 const {method,path,name}=methods[i]
 let id=uuid(),res
 const h={Accept:"application/protojson",Cookie:s.cookie,...method==="GET"?{}:{"X-Client-Request-Id":id,"X-CSRF-Token":s.csrf,Origin:base,"Content-Type":"application/protojson"},...opts.headers}
 for(const k in h)if(h[k]===undefined)delete h[k]
 const qs=method==="GET"&&Object.keys(input).length?"?"+new URLSearchParams(input):""
 if(generatedClient&&typeof input!=="string"&&expected===200&&!opts.direct&&!opts.headers&&!opts.qs){
  const typed=await generatedClient(s,methods[i],input)
  res=typed.response
  id=typed.id
 }else res=await fetch((opts.direct?"http://server:8080":base)+path+(opts.qs??qs),{method,headers:h,signal:AbortSignal.timeout(10000),body:method==="GET"?undefined:typeof input==="string"?input:JSON.stringify(input)})
 const request=res.headers.get("x-request-id")
 if(!res.headers.get("content-type")?.includes("application/protojson")){
   await res.body?.cancel()
   throw new Error("D"+i+" "+name+" HTTP "+res.status+" non-ProtoJSON response")
 }
 const x=await res.json()
 const code=x.reason?.replace("ERROR_REASON_","")
 observeExchange?.({i,name,actor:s.user?.id,expected:[expected].flat(),status:res.status,request,input,response:x})
 if(!opts.quiet)appendFileSync(out+"/rpc.ndjson",JSON.stringify({i,name,status:res.status,request,client:method==="GET"?undefined:id,code,detail:x.detailCode,actor:s.user?.id,operation:input.operationId,batch:x.batch?.batchId})+"\n")
 const label="D"+i+" "+name+" "+res.status+" "+[code,x.detailCode,x.violations?.[0]?.field,request].filter(Boolean).join(" ")
 check([expected].flat().includes(res.status)&&(!reason||code===reason),label)
 check(request&&res.headers.get("cache-control")?.includes("no-store"),"protocol "+label)
 if(res.status!==200){
   check(x.requestId===request&&x.code===res.status&&Array.isArray(x.violations),label)
   if(res.status===403&&code==="FORBIDDEN")rejected.add(i)
 }else{
   if(!ok.has(i)){
    const safe={...input}
    if(safe.previewToken)safe.previewToken=uuid()
    if(safe.ticket)safe.ticket="x".repeat(43)
    if(safe.externalUrl)safe.externalUrl="https://example.com/file"
    if(safe.contentBase64)safe.contentBase64="eA=="
    if(safe.continuation)safe.continuation=uuid()
    ok.set(i,{...methods[i],input:safe})
   }
   if(opts.revision)check(opts.revision===res.headers.get("x-access-revision"),"session revision mismatch D"+i)
 }
 return x
}
export async function batch(user,i,x,options={}){
 const operationId=uuid()
 const body={operationId,previewToken:x.previewToken,batchId:x.batchId,...options}
 let result=(await device(user,i,body)).batch
 for(let segment=1;result.continuation;segment++){
  check(segment<100,"batch progress")
  result=(await device(user,i,{operationId,batchId:x.batchId,continuation:result.continuation,...i===29?{confirmedRowNumbers:[]}:i===92?{confirmations:[]}:{} })).batch
 }
 equal(result.operationId,operationId,"batch operation")
 const c=result.counts
 equal(c.success+c.failed+c.unknown+c.skipped+c.processing+c.pending,c.total,"batch conservation")
 return result
}
export const upload=async(user,name,confirmedRowNumbers=[])=>{
 const {preview}=await device(user,27,file(name))
 return batch(user,29,preview,{confirmedRowNumbers})
}
export const change=async(user,groupId,joining,items)=>{
 const {preview}=await device(user,23,{groupId,joining,items:items.map(target)})
 return batch(user,24,preview)
}
export const item=name=>"device.item."+name
export const group=name=>"device.group."+name
export const actionCodes=["read","create","update","enable","disable","retire","delete","history","import","export"].map(item)
export const idScope=(code,values)=>scope(code,{identifierList:{values}})
export const all=code=>binding(code,[scope(code.startsWith("device.group.")?group("all"):item(["create","import"].map(item).includes(code)?"created_by_me":"all"))])
export const byGroup=(code,ids)=>binding(code,[idScope(item("by_group"),ids)])
export async function account(admin,username,displayName){
 const u=await ordinary(admin,username,displayName)
 await rows("update users set password_hash=a.password_hash from users a where users.id=$1 and a.id=$2",[u.id,admin.user.id])
 return u.id
}
export async function assign(admin,id,name,codes,bindings=[]){
 const r=await role(admin,name,codes)
 return grant(admin,subject(id),draft(r,bindings))
}
export const get=async(user,deviceId)=>(await device(user,2,{deviceId})).detail.device
export const list=async(user,extra={})=>device(user,1,{filter:filter(extra)})
export const typeTarget=t=>({typeId:t.typeId,expectedVersion:t.version,treeStamp:t.treeStamp})
export const modelTarget=m=>({modelId:m.modelId,expectedVersion:m.version,catalogStamp:m.catalogStamp})
export async function seedCatalog(full){
 const types={},models=[]
 for(const name of ["传感器","采集设备","应变计","采集器","计","类型","导入测试"]){
  const {rootRevision}=await device(full,41)
  types[name]=(await device(full,44,{operationId:uuid(),rootRevision,input:{name}})).type
 }
 for(const [root,name] of [["传感器","应变传感器"],["采集设备","数据采集器"]]){
  types[name]=(await device(full,44,{operationId:uuid(),parent:typeTarget(types[root]),input:{name}})).type
 }
 for(const [manufacturer,vendorModel,name,hardwareVersion,type] of [["甲厂","VW-800","振弦应变计","V1.0","应变传感器"],["乙厂","RS-20","电阻应变计",undefined,"应变传感器"],["丙厂","MC-3200","多通道采集器",undefined,"数据采集器"]]){
  const input={type:typeTarget(types[type]),name,manufacturer,vendorModel,hardwareVersion,descriptionLines:[],specificationLines:[]}
  const {preview}=await device(full,62,{input})
  models.push((await device(full,63,confirm(preview,{confirmModelDuplicate:false}))).model)
 }
 equal(models[0].code,"MDL-00000001","M1 generated code")
 const {preview}=await device(full,68,{targets:models.map(modelTarget)})
 equal((await batch(full,69,preview)).counts.success,3,"enable catalog")
 return {types,models:await Promise.all(models.map(async m=>(await device(full,61,{modelId:m.modelId})).model))}
}
export async function seed(){
 const admin=await login()
 const perms=(await send("GET","/auth/me",undefined,admin)).value.session.permissions
 equal(perms.filter(k=>k.startsWith("device.")).sort(),[...new Set(methods.slice(1).map(m=>m.action))].sort(),"all device actions in first account")
 const svc={}
 const users={devfull:"设备维护员",devzhang:"张三",devread:"台账查阅",devgroupops:"分组操作员",devgroups:"分组查阅",devcreate:"分组新建",devgrant:"授权操作员",devinspect:"权限检查员",devsimulate:"模拟检查员",devregister:"登记员",devrole:"角色配置员",devaudit:"审计员",devnone:"普通账号"}
 for(const [key,value] of Object.entries(users))svc[key]=await account(admin,key,value)
 for(const [name,code] of Object.entries({devread:item("read"),devgroups:group("read"),devcreate:group("create"),devgrant:"identity.grant.create",devinspect:"identity.grant.inspect",devsimulate:"identity.grant.simulate"})){
  await assign(admin,svc[name],"岗位"+users[name],[code],["devread","devgroups"].includes(name)?[all(code)]:[])
 }
 await assign(admin,svc.devrole,"设备角色配置",["identity.role.read","identity.role.create","identity.role.configure","identity.role.enable"])
 await assign(admin,svc.devaudit,"设备审计核对",["identity.audit.authorization.read","identity.audit.security.read"])
 const codes=[...actionCodes,...["read","create","update","delete"].map(group)]
 await assign(admin,svc.devfull,"设备管理",codes,codes.filter(c=>c!==group("create")).map(all))
 const extra=[...new Set(methods.slice(41,115).map(x=>x.action))].filter(c=>![item("create"),item("update")].includes(c))
 await assign(admin,svc.devfull,"目录管理",extra,extra.flatMap(c=>c.startsWith("device.item.")?[all(c)]:["device.material.preview","device.material.download","device.material.history"].includes(c)?[binding(c,[scope("device.model.library")])]:[]))
 const ops=["read","update","delete"].map(group)
 await assign(admin,svc.devgroupops,"分组操作",ops,ops.map(all))
 const reg=[item("read"),item("import")]
 await assign(admin,svc.devregister,"设备登记",reg,reg.map(all))
 const full=await login("devfull"),registrar=await login("devregister")
 const {types,models}=await seedCatalog(full)
 const {preview}=await device(registrar,27,file("four"))
 equal(preview.items.map(x=>x.rowNumber),[2,4,5,6],"B06 input row positions")
 equal(await count("select count(*) n from devices"),0,"preview does not create devices")
 const result=await batch(registrar,29,preview,{confirmedRowNumbers:[]})
 equal(result.counts.success,4,"four devices")
 const {items}=(await device(registrar,30,{batchId:preview.batchId})).batch
 const ids=items.map(r=>r.deviceId)
 check(new Set(ids).size===4&&ids.every(Boolean),"four IDs")
 await device(registrar,4,{input:{name:"禁止手动",direct:{typeId:types.计.typeId}}},403,"FORBIDDEN")
 const groups=[]
 for(const name of ["野外观测站","实验室","空组"]){
  const {receipt}=await device(full,18,{operationId:uuid(),name})
  groups.push(receipt.targetId)
 }
 const [A,B,C]=groups
 const manage="device.membership.manage"
 await assign(admin,svc.devfull,"受控成员维护",[item("read"),manage],[all(item("read")),binding(manage,[idScope(item("target_groups"),groups),scope(item("all"))])])
 for(const [g,indices] of [[A,[0,1]],[B,[1,2]]]){
  const members=await Promise.all(indices.map(i=>get(full,ids[i])))
  const r=await change(full,g,true,members)
  equal(r.counts.success,2,"member assignment")
 }
 const zrole=await role(await login("devrole"),"设备资料员",[item("read"),item("update"),item("export")])
 const zg=await grant(await login("devgrant"),subject(svc.devzhang),draft(zrole,[byGroup(item("read"),[A,B]),byGroup(item("update"),[A]),byGroup(item("export"),[B])]))
 const z=await login("devzhang")
 const view=await list(z)
 equal(view.items.map(d=>d.deviceId).sort(),ids.slice(0,3).sort(),"Zhang visible devices")
 detail("§1 A01 G07",{ids,groups,roles:[zrole.id],grant:zg.id,actor:svc.devzhang})
 console.log("A01 §1 4 devices, 3 groups, independent registrar, maintainer, role operator, grantor and reader")
 return {admin,full,z,registrar,svc,ids,A,B,C,zg,types,models}
}

export async function start(s,request,ids=[]){
 const {preview}=await device(s,32,request)
 const body=confirm(preview,{confirmedDeviceIds:ids})
 const {job}=await device(s,33,body)
 equal((await device(s,33,body)).job.exportId,job.exportId,"idempotent job")
 for(let i=0;i<840;i++){
  const x=(await device(s,34,{operationId:job.operationId})).job
  if(x.status==="READY")return x
  check(["QUEUED","GENERATING"].includes(x.status),"export state "+x.status)
  await wait(75)
 }
 throw Error("export timeout")
}
export async function download(s,job,name){
 let chunks=[],total
 for(let part=1;part<=job.parts;part++){
  const r=await device(s,35,{exportId:job.exportId,part})
  equal([r.part,r.parts,r.exportId],[part,job.parts,job.exportId],"D35 metadata")
  const chunk=Buffer.from(r.workbook.contentBase64,"base64")
  check(chunk.length<=262144,"D35 part limit")
  chunks.push(chunk)
  total=r.totalBytes
 }
 const data=Buffer.concat(chunks)
 equal(String(data.length),total,"D35 size")
 writeFileSync(out+"/"+name+".xlsx",data)
}
