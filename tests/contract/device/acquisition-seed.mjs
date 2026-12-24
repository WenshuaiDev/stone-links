// Public API fixtures. Neither seeded business data nor login material is
// installed by a migration. Only redacted IDs and outcomes leave the harness.
import { randomUUID as uuid } from "node:crypto"
import { appendFileSync,writeFileSync } from "node:fs"
import { pathToFileURL } from "node:url"
import { check,login,rows,run,send,password } from "../../support/http.mjs"
import { binding,scope,draft,grant,subject } from "../../support/access.mjs"
import { device,out,equal,confirm,batch,change,get,target,typeTarget,modelTarget,byGroup,item,assign,idScope,all } from "./client.mjs"

export const X=(actor,i,input={},...options)=>device(actor,114+i,input,...options)
export const pad=(i,width=2)=>String(i).padStart(width,"0")
export const times=()=>{
 const d=new Date(Date.now()+8*3600000-7*86400000).toISOString().slice(0,10)
 return Object.fromEntries([0,2,3,4].map((h,i)=>["t"+i,d+"T"+pad(h)+":00:00Z"]))
}
export const record=(file,data)=>appendFileSync(out+"/"+file+".ndjson",JSON.stringify(data)+"\n")
export const stTarget=x=>({standardId:x.standardId,expectedVersion:x.version})
export const chTarget=x=>({channelId:x.channelId,expectedVersion:x.version})
export const mtTarget=x=>({metricId:x.metricId,expectedVersion:x.version})
export const mode=(key="VW",extra={})=>({key,name:key,metrics:[],parameters:[],...extra})
export const channel=(code,extra={})=>({code,name:code,kind:"PHYSICAL",purpose:"EXTERNAL",modes:[mode()],mode:"VW",parameters:[],enabled:true,...extra})
export const metric=(f,k,extra={})=>({standardId:f.standards[k].standardId,nature:f.standards[k].natures[0],enabled:true,...extra})
export const summary=async(s,d)=>(await X(s,15,{deviceId:d.deviceId})).summary
export const ref=async(s,d)=>(await summary(s,d)).target
export const pos=async(s,d,extra={})=>(await X(s,16,{deviceId:d.deviceId,pageSize:100,...extra})).items
export const outputs=async(s,d,extra={})=>(await X(s,17,{deviceId:d.deviceId,pageSize:100,...extra})).items
export const links=async(s,d,extra={})=>(await X(s,26,{deviceId:d.deviceId,pageSize:100,...extra})).items
export const preview=async(s,i,input)=>(await X(s,i,input)).preview
export const body=p=>confirm(p,{confirmations:p.confirmations})
export async function save(s,i,input){
 const p=await preview(s,i,input)
 check(p.previewToken&&p.rows.length&&!p.rows.some(x=>x.result==="BLOCKED"),"X"+i+" preview blocked "+p.rows.filter(x=>x.message).map(x=>x.rowNumber+" "+x.message+" "+x.field).join(","))
 const answer=await X(s,i+1,body(p))
 await verifyWrite(s,i,answer,p.rows.length)
 return answer
}
export async function verifyWrite(s,i,answer,n){
 const {receipt,rows:items}=answer
 const {operationId,requestId,targetId,version}=receipt
 check(receipt.outcome==="SUCCESS"&&requestId&&operationId&&items.length===n,"X"+i+" receipt")
 const recovery=await X(s,i<10?9:i<15?14:34,{operationId,...i<15?{}:{pageSize:100}})
 equal(recovery.receipt,receipt,"operation lookup")
 const [audit]=await rows(`select e.id, e.action, e.row_count, a.id as audit, count(x.row_number)::int as details
 from device_acquisition_events e join device_acquisition_rows x on e.id=x.event_id
 join audit_logs a on a.request_id=e.request_id::text and a.actor_id=e.actor_id and a.action=e.action and a.operation_id=e.operation_id
 and a.target_id=e.target_id and a.category='SECURITY' and a.result='SUCCESS' and a.version_after=e.version
 where e.operation_id=$1 and e.request_id=$2 and e.target_id=$3 and e.actor_id=$4 and e.version=$5 group by e.id,a.id`,[operationId,requestId,targetId,s.user.id,version])
 check(audit?.details===n&&audit.row_count===n,"main event, fields and audit X"+i)
 record("acquisition-audit",{operationId,requestId,targetId,version,actor:s.user.id,...audit})
}
export const definitions=[
 ["frequency","振弦频率","频率","Hz",["RAW"]],["temperature","温度","温度","℃",["CONVERTED","SELF"]],
 ["resistance","热敏电阻阻值","电阻","Ω",["RAW"]],["voltage","电压","电压","V",["RAW","SELF"]],
 ["current","电流","电流","mA",["RAW"]],["humidity","相对湿度","相对湿度","%RH",["SELF"]],
 ["strain","应变","应变","με",["CONVERTED"]],["switch_state","开关状态",null,null,["RAW"],"BOOLEAN"],
 ["count","计数","无量纲","1",["DIAGNOSTIC"],"INTEGER"],["status_text","状态说明",null,null,["DIAGNOSTIC"],"TEXT"]
].map(([code,name,quantity,unit,natures,valueType="DECIMAL"])=>({code,name,valueType,natures,...unit?{unit,quantity}:{}}))
export async function standard(s,draft,enable=true){
 const x=(await save(s,5,{action:"CREATE",draft,changedFields:[]})).rows[0].standard
 check(!x.enabled&&x.version==="1","new standard paused")
 return enable?(await save(s,5,{action:"ENABLE",target:stTarget(x),changedFields:[]})).rows[0].standard:x
}
export async function createType(s,name,parent){
 const location=parent?{parent:typeTarget((await device(s,42,{typeId:parent.typeId})).type)}:{rootRevision:(await device(s,41)).rootRevision}
 return (await device(s,44,{operationId:uuid(),input:{name},...location})).type
}
export async function model(s,type,name,capability){
 const current=(await device(s,42,{typeId:type.typeId})).type
 const input={name,manufacturer:"验收厂",hardwareVersion:"H1",vendorModel:name,type:typeTarget(current),descriptionLines:[],specificationLines:[]}
 const {preview:p}=await device(s,62,{input})
 const {model:m}=await device(s,63,confirm(p,{confirmModelDuplicate:false}))
 const enabled=await batch(s,69,(await device(s,68,{targets:[modelTarget(m)]})).preview)
 equal(enabled.counts.success,1,"enable model "+name)
 const x=(await device(s,61,{modelId:m.modelId})).model
 if(capability)await save(s,12,{target:modelTarget(x),draft:capability,reason:"验收初版能力"})
 return x
}
export async function register(s,code,obj){
 const input={deviceCode:code,name:code,serialNumber:"SN"+code,...obj.modelId?{modelId:obj.modelId}:{direct:{typeId:obj.typeId}}}
 const p=(await device(s,4,{input})).preview
 return (await device(s,5,confirm(p,{confirmDuplicate:p.duplicate}))).device
}
export async function lifecycle(s,i,ds,extra={}){
 const p=(await device(s,i,{items:ds.map(target),...extra})).preview
 return batch(s,i+1,p)
}
export function modelDraft(f,name){
 const option=(k,extra={})=>({standardId:f.standards[k].standardId,nature:f.standards[k].natures[0],...extra})
 const draft={schemes:[],localMetrics:[],measurements:[]}
 const group=(start,short)=>({key:"G"+start,name:"振弦组"+start,kind:"PHYSICAL",purpose:"EXTERNAL",prefix:"CH",start,width:2,count:16,defaultMode:"VW",
  modes:[mode("VW",{complete:true,metrics:[option("frequency",{selected:true}),...short?[]:[option("temperature",{selected:true})],option("resistance")],
    parameters:[{key:"band",name:"频段",kind:"ENUM",required:true,options:["low","high"],defaultValue:"low"}]})]})
 if(name==="MC-3200"){
  draft.schemes.push({key:"VW32",name:"32 路振弦测温",groups:[group(1),group(17)]})
  draft.localMetrics=[option("voltage",{metricKey:"supply_voltage",nature:"SELF"}),option("temperature",{metricKey:"cabinet_temperature",nature:"SELF"})]
 }
 if(name.startsWith("MC-"))draft.schemes.push({key:"VW16",name:"16 路振弦",groups:[group(1,name==="MC-16")]})
 if(name==="TH-1")draft.localMetrics=["temperature","humidity"].map(k=>option(k,{nature:"SELF"}))
 if(name==="VW-800")draft.measurements=[{object:"应变",signal:"振弦",auxiliarySignal:"热敏电阻",modes:["VW"]}]
 if(name==="AI-1")draft.measurements=[{object:"电流",signal:"电流",modes:["CUR"]}]
 return draft
}
export async function user(s,username,displayName){
 const {value}=await send("POST","/users",{username,displayName},s)
 await send("POST","/auth/set-password",{token:value.grant.token,newPassword:password})
 return {username,id:value.user.id}
}
export const P={1:item("read"),2:item("create"),3:item("update"),8:item("history"),10:item("export"),15:"device.membership.manage",24:"device.model.read",32:"device.model.history",
 42:"device.standard.read",43:"device.standard.manage",44:"device.standard.delete",45:"device.model.manage_capability",
 46:item("read_acquisition"),47:item("manage_channel"),48:item("manage_metric"),49:item("read_connection"),50:item("manage_connection"),51:item("acquisition_history")}
export const roles={
 "标读":[42],"标管":[42,43],"标删":[42,44],"型管":[24,32,45],"档员":[1,3,8,10],"配甲":[1,46,47,48],
 "读甲":[1,8,46,49,51],"读乙":[1,8,46,49,51],"维甲":[1,8,46,47,48,49,50,51],"维全":[1,8,46,47,48,49,50,51],
 "分授":[1,46,49,50],"平管":[],"模拟":["identity.grant.simulate"],"安全审":["identity.audit.security.read"],"授权审":["identity.audit.authorization.read"],"空员":[],"接任人":[]}
export async function post(s,f,name,ids,grantName=name,kind="group",numbers=roles[name]){
 const codes=numbers.map(n=>P[n]??n)
 return assign(s,f.users[name].id,"采集验收"+grantName,codes,codes.filter(c=>c.startsWith("device.item.")).map(c=>kind==="group"?byGroup(c,ids):kind==="id"?binding(c,[idScope(item("by_id"),ids)]):all(c)))
}
export async function accounts(s,f,names=Object.keys(roles)){
 for(const name of names){
 const u=f.users[name]=await user(s,"acq"+pad(Object.keys(roles).indexOf(name)+1),name+"验收")
 const {A,B}=f.groups
 if(name==="平管"){
 const role=(await send("GET","/roles?pageSize=100",undefined,s)).value.roles.find(x=>x.code==="identity.admin")
 const {permissions}=(await send("GET","/roles/"+role.id+"/permissions",undefined,s)).value
 const associations=Object.fromEntries(permissions.map(p=>[p.code,p.rolePermissionId]))
 await grant(s,subject(u.id),draft({...role,associations},permissions.filter(p=>p.scopeRequired).map(p=>binding(p.code,[scope("identity.user.all")]))))
 }else if(name==="分授"){
 for(const peer of ["YB-007","YB-033"])await post(s,f,name,["CJ-001",peer].map(k=>f.devices[k].deviceId),name+peer,"id")
 }else if(roles[name].length)u.grant=await post(s,f,name,["维全","档员"].includes(name)?[A,B]:[name==="读乙"?B:A])
 }
}
export async function fixture(s,level="机",names=Object.keys(roles),prefix=""){
 const f={...times(),standards:{},types:{},models:{},devices:{},groups:{},users:{}}
 if(level!=="空"){
 for(const d of definitions)f.standards[d.code]=await standard(s,d)
 for(const [name,parent] of [["采集设备"],["传感器"],["数据采集仪","采集设备"],["振弦应变计","传感器"],["温湿度","传感器"],["模拟量传感器","传感器"]]){
 f.types[name]=await createType(s,prefix+name,f.types[parent])
 }
 for(const [k,name] of Object.entries({A:"野外观测站",B:"实验室",Z:"空组"}))f.groups[k]=(await device(s,18,{operationId:uuid(),name:prefix+name})).receipt.targetId
 }
 if(!["空","库"].includes(level)){
 for(const [k,t] of Object.entries({"MC-3200":"数据采集仪","MC-16":"数据采集仪","VW-800":"振弦应变计","TH-1":"温湿度","AI-1":"模拟量传感器"})){
 f.models[k]=await model(s,f.types[t],prefix+k,modelDraft(f,k))
 }
 const devices=f.devices
 const add=async(k,m)=>{devices[k]=await register(s,prefix+k,f.models[m]??f.types[m])}
 for(let i=1;i<=4;i++)await add("CJ-"+pad(i,3),i<3?"MC-3200":"数据采集仪")
 for(let i=1;i<=34;i++)await add("YB-"+pad(i,3),i===34?"振弦应变计":"VW-800")
 await add("WS-001","TH-1");await add("AI-S01","AI-1")
 const keys=Object.keys(devices),live=keys.filter(k=>k!=="CJ-004")
 equal((await lifecycle(s,8,live.map(k=>devices[k]))).counts.success,live.length,"fixture enable")
 const refresh=async()=>{for(const k of keys)devices[k]=await get(s,devices[k].deviceId)}
 for(const group of ["A","B"]){
 await refresh()
 const selected=keys.filter(k=>k.startsWith("YB-")?(group==="A"?Number(k.slice(3))<=16:Number(k.slice(3))>=16&&Number(k.slice(3))<=33):group==="A"?["CJ-001","CJ-003","WS-001","AI-S01"].includes(k):k==="CJ-002")
 equal((await change(s,f.groups[group],true,selected.map(k=>devices[k]))).counts.success,selected.length,"fixture group "+group)
 }
 await refresh()
 }
 await accounts(s,f,names)
 return f
}

export const field=(f,extra={})=>({validFrom:f.t0,reason:"验收样本补登 "+(f.case??"V06"),...extra})
export const changeChannel=(f,draft,extra={})=>field(f,{action:"CREATE",draft,changedFields:[],endMetrics:[],addMetrics:[],...extra})
export const metricRow=(draft,ch,extra={})=>({rowNumber:1,action:"CREATE",changedFields:[],...ch?{channel:chTarget(ch)}:{},draft,...extra})
export const metricChange=(f,rows,extra={})=>field(f,{rows,...extra})
export const manual=(f,n=32,keys=["frequency","temperature"])=>field(f,{rows:Array.from({length:n},(_,i)=>({rowNumber:i+1,channel:channel("CH"+pad(i+1)),metrics:keys.map(k=>metric(f,k))})),localMetrics:[]})
export const generation=(f,n=32,extra={})=>field(f,{model:modelTarget(f.models["MC-3200"]),expectedRevision:"1",schemeKey:"VW32",localMetrics:[],
 rows:Array.from({length:n},(_,i)=>({rowNumber:i+1,groupKey:i<16?"G1":"G17",channel:{code:"CH"+pad(i+1),mode:"VW",modes:[],parameters:[{key:"band",value:"low"}],enabled:true},metrics:["frequency","temperature"].map(k=>metric(f,k))})),...extra})
export const wiring=(f,n=32)=>({action:"CONNECT",reason:"验收样本补登 "+(f.case??"V06"),rows:Array.from({length:n},(_,i)=>({rowNumber:i+2,channelCode:"CH"+pad(i+1),peerCode:f.devices["YB-"+pad(i+1,3)].deviceCode,purpose:"振弦测温",validFrom:f.t0}))})
export const replace=(f,w,extra={})=>({reason:"故障换件",action:"REPLACE",rows:[{rowNumber:1,channelCode:w.start.channelCode,connectionId:w.connectionId,expectedVersion:w.version,peerCode:f.devices["YB-033"].deviceCode,purpose:w.purpose,validFrom:f.t1,...extra}]})
export const disconnect=(f,w,t=f.t1)=>({reason:"拆卸",action:"DISCONNECT",rows:[{rowNumber:1,channelCode:w.start.channelCode,connectionId:w.connectionId,expectedVersion:w.version,validFrom:t}]})
export async function apply(s,i,d,input){return save(s,i,{target:await ref(s,d),...input})}
export async function setup(s,f,level){
 const cj=f.devices["CJ-001"],direct=f.devices["CJ-003"]
 if(["路","站","换"].includes(level)){
 await apply(s,24,cj,generation(f))
 if(level!=="路"){
 await apply(s,28,cj,wiring(f))
 const w=(await links(s,cj)).find(x=>x.start.channelCode==="CH07")
 if(level==="换")await apply(s,28,cj,replace(f,w))
 }
 }else if(level==="单"){
 await apply(s,20,direct,changeChannel(f,channel("CH01")))
 const ch=(await pos(s,direct))[0]
 await apply(s,22,direct,metricChange(f,["frequency","temperature"].map((k,i)=>metricRow(metric(f,k),ch,{rowNumber:i+1}))))
 }else if(level==="模"){
 const ai=(k,signal,lo,hi,unit)=>mode(k,{complete:true,metrics:[{standardId:f.standards[signal].standardId,nature:"RAW",metricKey:"signal"}],parameters:[{key:"range",kind:"NUMBER",unit,lower:lo,upper:hi,name:"量程",required:true,options:[]}]})
 await apply(s,20,direct,changeChannel(f,channel("AI01",{mode:"VOLT",modes:[ai("VOLT","voltage","0","10","V"),ai("CUR","current","4","20","mA")],parameters:[{key:"range",value:"10"}]}),{addMetrics:[metric(f,"voltage",{metricKey:"signal"})]}))
 }else if(level==="总"){
 const parent=(await apply(s,20,direct,changeChannel(f,channel("BUS1",{purpose:"SHARED"})))).rows[0].channel
 for(const [n,k] of [["01",1],["02",17]]){
 const ch=channel("BUS1-"+n,{kind:"LOGICAL",parentId:parent.channelId,discriminator:n})
 await apply(s,20,direct,changeChannel(f,ch,{addMetrics:[metric(f,"frequency")]}))
 await apply(s,28,direct,{action:"CONNECT",reason:"验收补登",rows:[{rowNumber:1,channelCode:ch.code,validFrom:f.t0,peerCode:"YB-"+pad(k,3),purpose:"振弦测温"}]})
 }
 }
}
export async function exerciseMethods(s){
 const f=await fixture(s,"机",[],"ACQ-")
 const d=f.devices["CJ-001"],deviceId=d.deviceId,modelId=d.modelSummary.modelId,standardId=f.standards.frequency.standardId
 const draft=await standard(s,{...definitions[0],code:"unused"},false)
 await save(s,7,{target:stTarget(draft),reason:"撤下草稿"})
 await X(s,1,{keyword:"frequency"});await X(s,2,{standardId});await X(s,3,{standardId});await X(s,4,{standardId})
 await X(s,10,{modelId});await X(s,11,{modelId})
 await setup(s,f,"单");await setup(s,f,"换")
 const ch=(await pos(s,d)).find(v=>v.configuration.code==="CH07")
 const channelId=ch.channelId
 await X(s,18,{deviceId});await X(s,19,{deviceId,channelId})
 await X(s,27,{deviceId,channel:chTarget(ch),intent:"REPLACE",connectionId:ch.connection.connectionId})
 await X(s,30,{deviceId});await X(s,31,{deviceId})
 const resolve={deviceId,channelId,metricKey:"frequency"}
 const now=(await X(s,32,resolve)).resolution
 const before=(await X(s,33,{...resolve,at:f.t0})).resolution
 equal([now.connection.peerId,before.connection.peerId,now.metric.metricId],[f.devices["YB-033"].deviceId,f.devices["YB-007"].deviceId,before.metric.metricId],"X32 X33 two assignments one metric")
 await outputs(s,d)
}
if(process.argv[1]&&import.meta.url===pathToFileURL(process.argv[1]).href){
 await run(async()=>{
 const session=await login()
 const [job,level,...names]=process.argv.slice(2)
 if(job==="contract")return exerciseMethods(session)
 const f=await fixture(session,level||"机",names.length?names:undefined)
 if(level)await setup(session,f,level)
 writeFileSync(out+"/acquisition-seed.json",JSON.stringify(f))
 console.log("Acquisition sample",level??"机",Object.keys(f.devices).length,Object.keys(f.standards).length)
 })
}
