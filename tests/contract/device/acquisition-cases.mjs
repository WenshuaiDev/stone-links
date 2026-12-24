import {createHash,randomUUID as uuid} from "node:crypto"
import {existsSync,readFileSync,writeFileSync} from "node:fs"
import {methods} from "./contract.mjs"
import {base,run,check,login,rows,send} from "../../support/http.mjs"
import {wireInput,observeRequests,typeTarget,upload,device,get,target,modelTarget,confirm,batch,change,wait,equal,out,file} from "./client.mjs"
import {X,createType,fixture,setup,definitions,field,stTarget,standard,model,modelDraft,channel,changeChannel,metricRow,metricChange,
 metric,manual,generation,wiring,replace,disconnect,save,apply,preview,body,summary,ref,pos,outputs,links,chTarget,mtTarget,mode,register,lifecycle,record,post,verifyWrite} from "./acquisition-seed.mjs"

const recipes={
 S:"空 库 库 库 库 站 站 站 库 机",M:"库 机 机 机 机 机 站 站 机 机",C:"机 单 单 单 总 总 模 机 机 机 单 机",
 I:"机 机 路 机 机 单 单 路 单 机", W:"单 单 站 站 路 路 路 机 总 站 站 换 站 换",
 T:"机 换 单 模 站 换 单 站 机 站 单 机",A:"机 机 站 站 站 站 站 模 总 换 站 站 站 机 机 换 机 站"}
const id=process.env.ACQUISITION_CASE??process.argv[2],stage=process.env.ACQUISITION_PHASE??process.argv[3]
const level=({K02:"单",K03:"单",K05:"机",K08:"站",K09:"站",K10:"换",V07:"单"})[id]??recipes[id[0]]?.split(" ")[Number(id.slice(1))-1]
const names={S01:["标读","空员"],S02:["标管"],S03:["标管"],S04:["标管"],S05:["标管"],S06:["标管","维全"],S07:["标管","维全"],
 S08:["标读","型管","维甲"],S09:["标管","标删"],S10:["型管","标删","标管"],M02:["型管"],M03:["型管"],M04:["型管"],M05:["型管"],M06:["型管","维甲"],M07:["型管","维全"],
 C01:["配甲"],C10:["维全"],I01:["配甲"],W01:["维甲"],W05:["维全","读甲"],W07:["维甲"],W10:["维全"],K02:["配甲","维甲"],K03:["配甲"],K05:["空员"],K08:["维甲"],K09:["维全","空员"]}
const before=t=>new Date(Date.parse(t)-1).toISOString().replace("999Z","999999Z")
const after=t=>t.replace("Z",".000001Z")
const snapshot=async()=>(await rows(`SELECT
 (SELECT count(*)::int FROM device_standards WHERE deleted_at IS NULL) standards,
 (SELECT count(*)::int FROM device_capabilities) revisions,
 (SELECT count(*)::int FROM device_channels WHERE deleted_at IS NULL) channels,
 (SELECT count(*)::int FROM device_metrics WHERE valid_to IS NULL) metrics,
 (SELECT count(*)::int FROM device_connections) segments,
 (SELECT count(*)::int FROM device_connections WHERE valid_to IS NULL) active,
 (SELECT count(*)::int FROM device_acquisition_events) events,
 (SELECT count(*)::int FROM audit_logs WHERE source='MODULE' AND result='SUCCESS') successes,
 (SELECT coalesce(jsonb_agg(jsonb_build_array(device_id,config_revision,wiring_revision) ORDER BY device_id),'[]'::jsonb) FROM device_acquisition_state) versions`))[0]
async function facts(label) {
 // SQL is independent from the client projections. Preserve microseconds,
 // stable identities, semantic versions, both endpoints and the main audit.
 const data={
  channels:await rows("SELECT c.id,c.device_id,c.parent_id,c.code,v.version,v.valid_from::text,v.valid_to::text,v.data->'configuration' AS definition FROM device_channels c JOIN device_channel_versions v ON v.channel_id=c.id ORDER BY c.id,v.version"),
  metrics:await rows("SELECT m.id,m.device_id,m.channel_id,m.standard_id,m.standard_version,m.metric_key,v.version,v.valid_from::text,v.valid_to::text,v.data->'definition' AS definition FROM device_metrics m JOIN device_metric_versions v ON v.metric_id=m.id ORDER BY m.id,v.version"),
  wiring:await rows("SELECT id,device_id,channel_id,peer_id,version,valid_from::text,valid_to::text,data->>'operationId' AS first_operation,end_data->>'operationId' AS last_operation FROM device_connections ORDER BY id"),
  references:await rows("SELECT model_id,revision,standard_id,standard_version FROM device_capability_refs ORDER BY model_id,revision,standard_id"),
  events:await rows("SELECT e.id,e.actor_id,e.request_id,e.operation_id,e.version,e.target_id,e.row_count,a.id AS audit,x.row_number,x.channel_id,x.metric_id,x.peer_id,x.old_peer_id FROM device_acquisition_events e JOIN device_acquisition_rows x ON x.event_id=e.id LEFT JOIN audit_logs a ON a.operation_id=e.operation_id AND a.request_id=e.request_id::text AND a.actor_id=e.actor_id AND a.result='SUCCESS' AND a.action=e.action AND a.target_id=e.target_id AND a.version_after=e.version ORDER BY e.id,x.row_number")
 }
 check(data.events.every(e=>e.audit),"missing correlated audit")
 writeFileSync(out+"/"+label+".json",JSON.stringify(data))
}
const trace=[]
async function reject(s,i,q,expected=[400,409],reason){
 const initial=await snapshot()
 const res=await X(s,i,q,expected,reason)
 if(res.preview)check(!res.preview.previewToken&&res.preview.rows.some(x=>x.result==="BLOCKED"),"invalid plan was committable")
 equal(await snapshot(),initial,"denial changed business or audit")
 trace.push({x:i,result:res.reason??"BLOCKED",request:res.requestId,detail:res.detailCode})
 return res
}
async function cases(admin,f){
 const s=admin,as=key=>login(f.users[key].username),d=f.devices["CJ-001"],other=f.devices["CJ-002"],u=f.devices["CJ-003"],p=f.devices["CJ-004"],ws=f.devices["WS-001"]
 const {t0,t1,t2,t3}=f,reason="验收样本补登 "+id
 const info=async(d)=>{const v=await summary(s,d);trace.push({id:d.deviceId,state:v.state,total:v.totalMetrics,physical:v.physicalCount,wiring:v.visibleConnections});return v}
 const tryChange=async(i,d,b,status,who=s)=>reject(who,i,{target:await ref(who,d),...b},status)
 const ch=async(d,k="CH01")=>(await pos(s,d)).find(x=>x.configuration.code===k)
 const keyMetric=async(d,k,code="CH01")=>(await ch(d,code)).metrics.find(m=>m.definition.metricKey===k)
 const resolve=async(d,ch,k,at)=>{const {resolution:v}=await X(s,at?33:32,{deviceId:d.deviceId,...ch?{channelId:ch.channelId}:{local:true},metricKey:k,at})
 trace.push({at:v.at,metric:v.metric?.metricId,unit:v.metric?.standard.unit,peer:v.connection?.peerId,match:v.metricState,connection:v.connectionState,reasons:v.reasons});return v}
 const edit=(m,action,time,draft,changedFields=[])=>metricChange(f,[{metric:mtTarget(m),rowNumber:1,action,draft,changedFields}],{validFrom:time})
 const update=(c,action,validFrom,extra={})=>changeChannel(f,undefined,{channel:chTarget(c),action,validFrom,...extra})
 const add=async(d,code="CH01",extra={})=>apply(s,20,d,changeChannel(f,channel(code),{addMetrics:["frequency","temperature"].map(k=>metric(f,k)),...extra}))
 const connect=(code,peerCode,validFrom=t0)=>({action:"CONNECT",reason,rows:[{rowNumber:1,channelCode:code,peerCode,purpose:"振弦测温",validFrom}]})
 const local=(k,extra={})=>metricChange(f,[metricRow(metric(f,k,extra))])
 const history=async(d,extra={})=>(await X(s,30,{deviceId:d.deviceId,...extra})).items
 const y1=f.devices["YB-001"],y7=f.devices["YB-007"],y33=f.devices["YB-033"]
 const reverse=(k,extra={},a=s)=>links(a,k,{direction:"IN",...extra})
 const w7=async()=>(await links(s,d)).find(w=>w.start.channelCode==="CH07")
 const switchMode=async(missing=false)=>{
 const c=await ch(u,"AI01")
 return update(c,"SWITCH",t1,{draft:{mode:"CUR",modes:[],parameters:[{key:"range",value:"20"}]},changedFields:["CHANNEL_FIELD_MODE","CHANNEL_FIELD_PARAMETERS"],endMetrics:missing?[]:[mtTarget(c.metrics[0])],addMetrics:[metric(f,"current",{metricKey:"signal"})]})}
 const standardOp=(x,action,extra={})=>({target:stTarget(x),action,reason,changedFields:[],...extra})
 const {frequency:freq,temperature:temp,voltage:volt,count,humidity}=f.standards
 const cap=async(name,actor=s)=>(await X(actor,10,{modelId:f.models[name].modelId})).capability
 const capChange=async(name,draft,actor=s)=>{
 const current=await cap(name,actor);return {target:current.target,expectedRevision:current.revision==="0"?undefined:current.revision,...draft?{draft}:{clear:true},reason}}
 const generationFor=async(d,n,extra={})=>generation(f,n,{expectedRevision:(await cap("MC-3200")).revision,...extra})
 const mc="MC-3200", draftMC=()=>modelDraft(f,mc), compare=async(d)=>(await X(s,18,{deviceId:d.deviceId})).differences
 const ids=async(k)=>[...(await pos(s,k)).map(c=>c.channelId),...(await outputs(s,k)).map(m=>m.metricId)].sort()
 const totals=async(k,a,b,c)=>{const x=await info(k);equal([x.physicalCount,x.totalMetrics,x.visibleConnections],[a,b,c],"configuration totals "+JSON.stringify(x));return x}
 const plan=async(i,k,q,who=s)=>preview(who,i,{target:await ref(who,k),...q})
 const rev=async(k)=>get(s,k.deviceId)
 const modelNow=async(k)=>(await device(s,61,{modelId:f.models[k].modelId})).model
 const rename=async(k,name)=>device(s,7,confirm((await device(s,6,{target:target(await rev(k)),input:{changedFields:["DEVICE_FIELD_NAME"],name}})).preview))
 const act=async(i,k,ok=true)=>{
 const v=await lifecycle(s,i,[await rev(k)],i===12?{reason}:{})
 equal(ok?v.counts.success:v.counts.failed,1,"lifecycle "+i+" "+ok);trace.push({i,counts:v.counts});return v}
 const renameModel=async(k,name)=>{
 const q={target:modelTarget(await modelNow(k)),name,changedFields:["MODEL_FIELD_NAME"],descriptionLines:[],specificationLines:[]}
 await device(s,65,confirm((await device(s,64,q)).preview))}
 const auditFor=async(operationId)=>(await rows("SELECT id,action,target_id,request_id,actor_id FROM audit_logs WHERE operation_id=$1 AND result='SUCCESS' AND source='MODULE'",[operationId]))
 if(id.startsWith("A")||["K02","K03","K05","K08"].includes(id)){
 const {authorization}=await import("./acquisition-authorization.mjs")
 return authorization(id,s,f)
 }
 switch(id){
 case "S01":{
 const user=await as("标读");equal((await X(user,1)).total,"0","empty library")
 const perms=(await send("GET","/auth/me",undefined,user)).value.session.permissions
 equal(perms.filter(p=>p.startsWith("device.")),["device.standard.read"],"standard only")
 await reject(await as("空员"),1,{},403);break}
 case "S02":{
 const user=await as("标管"),draft={...definitions[0],code:"pressure",name:"压力",quantity:"压力",unit:"kPa"}
 await preview(user,5,{action:"CREATE",changedFields:[],draft});equal((await X(user,1)).total,"10","cancelled")
 const x=await standard(user,draft,false);equal([(await X(user,1)).total,x.enabled,x.version],["11",false,"1"],"paused")
 const unused=await model(s,f.types["数据采集仪"],"PRESSURE-TEST")
 const blocked=await reject(s,12,{target:modelTarget(unused),reason,draft:{schemes:[],measurements:[],
 localMetrics:[{standardId:x.standardId,nature:"RAW"}]}},409)
 equal(blocked.detailCode,"STANDARD_DISABLED","new standard unavailable before activation");break}
 case "S03":{
 const user=await as("标管"),create=code=>({action:"CREATE",changedFields:[],draft:{...definitions[0],code}})
 await reject(user,5,create(" FREQUENCY "),409)
 const q=create("frequency_2"),v=await preview(user,5,q)
 check(v.similar.some(x=>x.standardId===freq.standardId)&&v.confirmations.length,"missing near match")
 await reject(user,6,{...body(v),confirmations:[]},400);check((await save(user,5,q)).receipt.targetId!==freq.standardId,"new id");break}
 case "S04":{
 const user=await as("标管")
 await standard(user,{...definitions[0],code:"a".repeat(64)},false)
 for(const b of [{code:"a".repeat(65)},{code:"1a"},{name:" "},{valueType:"BOOLEAN",unit:"V"},{unit:undefined}]){
 await reject(user,5,{action:"CREATE",changedFields:[],draft:{...definitions[0],code:"temp",...b}},400)}
 const x=await standard(user,{...definitions[8],code:"count_2"},false)
 equal([x.valueType,x.quantity,x.unit],["INTEGER","无量纲","1"],"numeric semantics");break}
 case "S05":{
 const user=await as("标管")
 const x=(await save(user,5,standardOp(volt,"UPDATE",{changedFields:["STANDARD_FIELD_NAME","STANDARD_FIELD_UNIT"],draft:{name:"毫伏",unit:"mV",natures:[]}}))).rows[0].standard
 equal(x.standardId,volt.standardId,"same standard")
 for(const [filter,total] of [[{unit:"mV"},"1"],[{unit:"V"},"0"],[{valueType:"DECIMAL"},"7"],
  [{keyword:"volt"},"1"],[{keyword:"毫伏"},"1"],[{quantity:"电压",unit:"mV",valueType:"INTEGER"},"0"]]){
  equal((await X(user,1,filter)).total,total,"standard criteria "+JSON.stringify(filter))
 }
 for(const [unit,total] of [["mV","1"],["V","0"]])equal((await X(user,1,{unit,valueType:"DECIMAL",keyword:"volt"})).total,total,"case sensitive exact unit")
 const event=(await X(user,3,{standardId:x.standardId})).items[0].rows[0]
 equal([event.previousStandard.unit,event.standard.unit],["V","mV"],"standard snapshot");break}
 case "S06":{
 const user=await as("标管"),prior=await keyMetric(d,"frequency","CH07")
 const x=(await save(user,5,standardOp(freq,"UPDATE",{changedFields:["STANDARD_FIELD_NAME"],draft:{name:"新显示名",natures:[]}}))).rows[0].standard
 for(const [field,b] of [["CODE",{code:"freq2"}],["UNIT",{unit:"mHz"}],["NATURES",{natures:["SELF"]}],["VALUE_TYPE",{valueType:"INTEGER"}]]){
 equal((await reject(user,5,standardOp(x,"UPDATE",{changedFields:["STANDARD_FIELD_"+field],draft:{natures:[],...b}}),409)).detailCode,"SEMANTICS_LOCKED","immutable")}
 const actual=(await outputs(await as("维全"),d,{metricId:prior.metricId}))[0]
 equal([actual.definition,actual.standard],[prior.definition,prior.standard],"kept snapshot");break}
 case "S07":{
 const user=await as("标管"),op=await as("维全"),x=(await save(user,5,standardOp(temp,"DISABLE"))).rows[0].standard
 for(const [a,t] of [["DISABLE",t1],["ENABLE",t2]])await apply(op,22,d,edit(await keyMetric(d,"temperature","CH07"),a,t))
 await tryChange(24,other,generation(f,1),409,op)
 const onlyActive=generation(f,1);onlyActive.rows[0].metrics.pop();check((await plan(24,other,onlyActive,op)).previewToken,"other enabled outputs")
 await save(user,5,standardOp(x,"ENABLE"));await apply(op,24,other,generation(f,1));break}
 case "S08":{
 const user=await as("标读"),read=async actor=>(await X(actor,4,{standardId:freq.standardId})).references
 const none=await read(user);check(none.modelCount===undefined&&none.deviceCount===undefined&&!none.items.length,"projection hidden")
 for(const who of ["型管","维甲"])await post(s,f,who,[],"标查"+who,"group",[42])
 const modeler=await as("型管"),operator=await as("维甲")
 const verify=async()=>{const a=await read(modeler),b=await read(operator)
 equal([a.modelCount,a.deviceCount,b.modelCount,b.deviceCount,b.metricCount],["2",undefined,undefined,"1","32"],"visible refs")}
 await verify();await apply(s,24,other,generation(f,1));await verify()
 await post(s,f,"维甲",[],"标管额外","group",[42,43])
 equal((await preview(operator,5,standardOp(freq,"DISABLE"))).references,await read(operator),"preview projections");break}
 case "S09":{
 const user=await as("标管"),del=await as("标删"),x=(await save(user,5,standardOp(count,"DISABLE"))).rows[0].standard
 const q={target:stTarget(x),reason};await reject(user,7,q,403);await reject(user,5,{...q,action:"DELETE",changedFields:[]},400);await save(del,7,q)
 check((await X(del,3,{standardId:x.standardId})).items.some(v=>v.action==="DELETE"),"deletion event")
 check((await standard(user,definitions[8])).standardId!==x.standardId,"new count identity");break}
 case "S10":{
 const user=await as("标管");await save(await as("型管"),12,await capChange("TH-1"))
 const x=(await save(user,5,standardOp(humidity,"DISABLE"))).rows[0].standard
 const v=await reject(await as("标删"),7,{target:stTarget(x),reason},409)
 check(!JSON.stringify(v).includes("TH-1"),"hidden model")
 await reject(user,5,standardOp(x,"UPDATE",{changedFields:["STANDARD_FIELD_UNIT"],draft:{unit:"%",natures:[]}}),409);break}

 case "M01":{
 const m=f.models["EMPTY-1"]=await model(s,f.types["数据采集仪"],"EMPTY-1"),k=await register(s,"CJ-001",m)
 equal((await cap("EMPTY-1")).revision,"0","unregistered")
 await add(k);await totals(k,1,2,0);break}
 case "M02":{
 const a=await as("型管"),x=await cap(mc,a)
 const codes=x.draft.schemes.map(v=>v.groups.flatMap(g=>Array.from({length:g.count},(_,i)=>g.prefix+String(g.start+i).padStart(g.width,"0"))))
 equal(codes.map(r=>r.length),[32,16],"independent schemes")
 equal([codes[0][0],codes[0][16],codes[0].at(-1)],["CH01","CH17","CH32"],"position ranges")
 for(const scheme of [0,1]){const b=draftMC();b.schemes=[b.schemes[scheme]];check((await preview(a,12,await capChange(mc,b,a))).previewToken,"cancel")}
 equal((await cap(mc,a)).revision,"1","after cancel");trace.push(codes);await totals(d,0,0,0);break}
 case "M03":{
 const a=await as("型管")
 for(const alter of [g=>g[1].start=16,g=>g[0].width=1,g=>g[1].key=g[0].key,g=>g.splice(0,2,{...g[0],count:513,width:3}),g=>g[0].defaultMode="CUR"]){
 const draft=draftMC();alter(draft.schemes[0].groups)
 const r=await reject(a,12,await capChange(mc,draft,a),400)
 check(r.violations[0]?.field,"field");trace.push(r.violations[0].field)}
 for(const local of [true,false]){
 const draft=draftMC(),items=local?draft.localMetrics:draft.schemes[0].groups[0].modes[0].metrics
 items.push({...items[0],metricKey:"same_standard"})
 const r=await reject(a,12,await capChange(mc,draft,a),400)
 check(r.violations[0].field.endsWith("purpose"),"capability duplicate purpose")
 items.at(-1).purpose="第二用途"
 check((await preview(a,12,await capChange(mc,draft,a))).previewToken,"separate capability purpose")}
 equal((await cap(mc,a)).revision,"1","bad drafts");break}
 case "M04":{
 const a=await as("型管"),draft=draftMC()
 const modes=["voltage","current"].map((k,i)=>mode(i?"CUR":"VOLT",{complete:true,metrics:[{standardId:f.standards[k].standardId,nature:"RAW"}]}))
 draft.schemes.push({key:"AI8",name:"模拟",groups:[{...draft.schemes[1].groups[0],key:"AI",prefix:"AI",count:8,defaultMode:"VOLT",modes}]})
 await save(a,12,await capChange(mc,draft,a));equal((await cap(mc,a)).draft.schemes.at(-1).groups[0].count,8,"AI count")
 const b=await generationFor(other,1,{schemeKey:"AI8"})
 b.rows[0]={rowNumber:1,groupKey:"AI",channel:{code:"AI01",mode:"VOLT",enabled:true,modes:[],parameters:[]},metrics:[metric(f,"current")]}
 await tryChange(24,other,b);await totals(other,0,0,0);break}
 case "M05":{
 const a=await as("型管")
 for(const alter of [p=>p[0].options.push("low"),p=>p[0].defaultValue="none",p=>p[0].unit="Hz",p=>{for(let n=0;n<16;n++)p.push({...p[0],key:"band_"+n})},p=>p.push({key:"offset",kind:"NUMBER",name:"偏移",options:[],lower:"-5",upper:"0",defaultValue:"1"})]){
 const b=draftMC(),p=b.schemes[0].groups[0].modes[0].parameters
 alter(p);await reject(a,12,await capChange(mc,b,a),400)
 if(p.at(-1).key==="offset"){
 p.at(-1).defaultValue="0";await save(a,12,await capChange(mc,b,a))
 const v=(await cap(mc,a)).draft.schemes[0].groups[0].modes[0].parameters.at(-1)
 equal([v.lower,v.upper,v.defaultValue],["-5","0","0"],"decimal");trace.push(v)}}
 break}
 case "M06":{
 const a=await as("型管"),b=modelDraft(f,"VW-800"),user=await as("维甲")
 b.localMetrics=[{standardId:count.standardId,nature:"DIAGNOSTIC"}]
 b.schemes=[{key:"IN",name:"内部",groups:[{...draftMC().schemes[0].groups[0],prefix:"IN",count:1,purpose:"INTERNAL",modes:[mode("VW",{metrics:[{standardId:freq.standardId,nature:"RAW"}]})]}]}]
 await save(a,12,await capChange("VW-800",b,a));const y=(await cap("VW-800",a)).draft
 equal([y.schemes.length,y.measurements.length,y.localMetrics.length],[1,1,1],"combined")
 const g=generation(f,1);g.rows[0].metrics[1]=metric(f,"resistance")
 await apply(user,24,d,g);await apply(user,28,d,wiring(f,1))
 equal((await outputs(user,d)).map(v=>v.standard.unit).sort(),["Hz","Ω"],"units")
 await totals(d,1,2,1);await totals(f.devices["YB-001"],0,0,0);break}
 case "M07":{
 const a=await as("型管"),user=await as("维全"),b=draftMC(),original=await ids(d)
 b.schemes[0].groups.push({...b.schemes[0].groups[0],key:"G33",start:33,count:8})
 const res=await save(a,12,await capChange(mc,b,a))
 check(res.rows[0].capability.affectedDevices===undefined,"device count leak")
 await totals(d,32,64,32)
 const g=await generationFor(d,34);g.rows=g.rows.slice(-2).map(x=>({...x,groupKey:"G33"}))
 await apply(user,24,d,g);await totals(d,34,68,32)
 const now=new Set(await ids(d));check(original.every(x=>now.has(x)),"replaced IDs")
 break}
 case "M08":{
 const b=draftMC(),prior=await ids(d)
 b.schemes[0].groups.pop();b.schemes[0].groups[0].modes[0].metrics.splice(1,1)
 await save(s,12,await capChange(mc,b))
 const ds=await compare(d)
 check(ds.filter(x=>JSON.stringify(x).includes("超出")).length>=16&&JSON.stringify(ds).includes("不支持"),"differences")
 await tryChange(24,d,await generationFor(d,32),200)
 equal(await ids(d),prior,"no overwrite");await totals(d,32,64,32);break}
 case "M09":{
 for(const complete of [false,true]){
 const b=draftMC();for(const g of b.schemes[0].groups){g.modes[0].metrics.pop();g.modes[0].complete=complete}
 await save(s,12,await capChange(mc,b))
 const q=await generationFor(d,1);q.rows[0].metrics=[metric(f,"resistance")]
 if(!complete){check(JSON.stringify((await plan(24,d,q)).rows[0].warnings).includes("未知"),"unknown");continue}
 await tryChange(24,d,q)
 const manualRow=manual(f,1,["resistance"]);manualRow.rows[0].channel.parameters=[{key:"band",value:"low"}]
 manualRow.rows[0].channel.modes=b.schemes[0].groups[0].modes;manualRow.manualDifference=true
 await tryChange(24,d,{...manualRow,reason:""},400)
 await apply(s,24,d,manualRow);check((await compare(d)).length,"field exception") }
 break}
 case "M10":{
 const m=f.models["TEMP-M"]=await model(s,f.types["数据采集仪"],"TEMP-M",{schemes:[],measurements:[],localMetrics:[{standardId:volt.standardId,nature:"SELF"}]})
 const remove=async(k,status)=>device(s,72,{target:modelTarget((await device(s,61,{modelId:k.modelId})).model),reason},status)
 await remove(m,409)
 await save(s,12,await capChange("TEMP-M",null))
 await device(s,73,confirm((await remove(m,200)).preview))
 await save(s,12,await capChange("TH-1",null));await remove(f.models["TH-1"],409)
 equal((await snapshot()).revisions,8,"retained revisions");break}
 case "C01":{
 const a=await as("配甲")
 await apply(a,20,u,changeChannel(f,channel("ch01",{name:"一号",enabled:undefined})))
 const v=(await pos(a,u))[0];equal([v.configuration.code,v.configuration.enabled,v.metrics.length],["CH01",false,0],"default")
 equal((await info(u)).state,"暂无启用项","inactive");break}
 case "C02":{
 await tryChange(20,u,changeChannel(f,channel("CH01")),409)
 await apply(s,24,d,generation(f,1));check((await ch(d)).channelId!==(await ch(u)).channelId,"scoped codes")
 for(const b of [channel("CH 2"),channel("CH02",{name:""})])await tryChange(20,u,changeChannel(f,b),400)
 break}
 case "C03":{
 const orig=await ids(u),patch=(c,t,v)=>update(c,"UPDATE",t,{changedFields:["CHANNEL_FIELD_NAME"],draft:{modes:[],parameters:[],name:"试验通道",...v}})
 await apply(s,20,u,patch(await ch(u),t1))
 const c=await ch(u);await tryChange(20,u,patch(c,t2,{code:"CH08"}),400)
 for(const [at,n] of [[t0,"CH01"],[t2,"试验通道"]])equal((await resolve(u,c,"temperature",at)).channel.configuration.name,n,"name timeline")
 equal(await ids(u),orig,"rename stability");break}
 case "C04":{
 const c=await ch(u);await apply(s,20,u,update(c,"DISABLE",t1));await apply(s,20,u,update(await ch(u),"ENABLE",t2))
 for(const at of [t1,t2]){const v=await resolve(u,c,"temperature",at);check(v.channel.configuration.enabled===(at===t2)&&!v.ready&&v.metric.definition.enabled&&!v.connection,"channel state")}
 check((await outputs(s,u)).every(x=>x.definition.enabled),"metric state");await totals(u,1,2,0);break}
 case "C05":{
 const parent=await ch(u,"BUS1"),child=await ch(u,"BUS1-01")
 const logical=(code,parentId)=>changeChannel(f,channel(code,{kind:"LOGICAL",parentId,discriminator:"01"}))
 await tryChange(20,u,logical("B1",parent.channelId),409)
 await apply(s,20,u,changeChannel(f,channel("BUS2",{purpose:"SHARED"})))
 await apply(s,20,u,logical("BUS2-01",(await ch(u,"BUS2")).channelId))
 await apply(s,20,p,changeChannel(f,channel("BUS3",{purpose:"SHARED"})))
 for(const parentId of [child.channelId,(await ch(p,"BUS3")).channelId])await tryChange(20,u,logical("B2",parentId),400)
 await tryChange(20,u,update(child,"UPDATE",t1,{draft:{parentId:child.channelId,modes:[],parameters:[]},changedFields:["CHANNEL_FIELD_NAME"]}),400)
 equal((await totals(u,2,2,2)).logicalCount,3,"logical count");break}
 case "C06":{
 const parent=await ch(u,"BUS1"),child=await ch(u,"BUS1-01")
 await tryChange(28,u,connect("BUS1","YB-003"))
 await tryChange(22,u,metricChange(f,[metricRow(metric(f,"frequency"),parent)]))
 await tryChange(20,u,update(parent,"DELETE",t1))
 await apply(s,20,u,update(child,"DISABLE",t1))
 await tryChange(20,u,update(parent,"DISABLE",before(t1)),409)
 await apply(s,20,u,update(parent,"DISABLE",t2))
 for(const k of ["01","02"])check(!(await resolve(u,await ch(u,"BUS1-"+k),"frequency")).ready,"parent off")
 await apply(s,20,u,update(await ch(u,"BUS1"),"ENABLE",t3))
 await tryChange(22,u,metricChange(f,[metricRow(metric(f,"temperature"),await ch(u,"BUS1-02"))],{validFrom:t2}),409)
 for(const k of ["01","02"])equal((await resolve(u,await ch(u,"BUS1-"+k),"frequency")).ready,k==="02","parent restored")
 await totals(u,1,2,2);break}
 case "C07":case "T04":{
 const c=await ch(u,"AI01")
 if(id==="C07")await tryChange(20,u,await switchMode(true))
 await apply(s,20,u,await switchMode());const v=await ch(u,"AI01")
 equal([v.channelId,v.configuration.mode,v.configuration.parameters[0].value],[c.channelId,"CUR","20"],"switch")
 const old=await resolve(u,c,"signal",before(t1)),now=await resolve(u,c,"signal",t1)
 equal([old.metric.standard.unit,now.metric.standard.unit],["V","mA"],"switch units");check(old.metric.metricId!==now.metric.metricId,"switch id")
 if(id==="T04"){
 await apply(s,22,u,edit(v.metrics[0],"DISABLE",t2))
 for(const at of [t2,undefined]){const x=await resolve(u,c,"signal",at);check(x.metric.metricId===now.metric.metricId&&x.metricState==="已停用"&&!x.ready,"disabled signal")}}
 break}
 case "C08":{
 const q=changeChannel(f,channel("CH01",{enabled:false}));await apply(s,20,p,q)
 await apply(s,20,p,update(await ch(p),"DELETE",t1));await totals(p,0,0,0)
 await tryChange(20,p,q,409);check((await history(p)).some(e=>e.rows[0].action==="DELETE"),"historical removal")
 await apply(s,20,p,changeChannel(f,channel("CH02")))
 await apply(s,20,p,update(await ch(p,"CH02"),"DISABLE",t1))
 await tryChange(20,p,update(await ch(p,"CH02"),"DELETE",t2),409);break}
 case "C09":{
 for(const value of ["","invalid"]){const g=generation(f,1);g.rows[0].channel.parameters[0].value=value;await tryChange(24,d,g,400)}
 await apply(s,24,d,generation(f,1));const c=await ch(d)
 await apply(s,20,d,update(c,"UPDATE",t1,{draft:{modes:[],parameters:[{key:"band",value:"high"}]},changedFields:["CHANNEL_FIELD_PARAMETERS"]}))
 for(const at of [t0,t1])equal((await resolve(d,c,"frequency",at)).channel.configuration.parameters[0].value,at===t0?"low":"high","band version");break}
 case "C10":{
 const a=await as("维全"),g=generation(f)
 const first=await plan(24,d,g,a);equal([first.channels,first.channelMetrics],[32,64],"preview totals");await totals(d,0,0,0)
 for(const r of g.rows.slice(-2))r.metrics.pop()
 await apply(a,24,d,g);equal((await totals(d,32,62,0)).localMetrics,0,"no locals")
 for(const k of ["CH31","CH32"])equal((await ch(d,k)).metrics.map(m=>m.definition.metricKey),["frequency"],"per-row choice")
 break}
 case "C11":{
 const b=manual(f),a=await plan(24,u,b);equal([a.skipped,a.channels,a.channelMetrics],[1,31,62],"incremental")
 await apply(s,24,u,b);const orig=await ids(u),rev=await ref(s,u)
 const again=await plan(24,u,b);equal(again.skipped,32,"skip all")
 check(!again.previewToken,"all skipped without ticket");equal(await ref(s,u),rev,"no revision increment")
 b.rows[0].channel=channel("CH01",{mode:"CUR",modes:[mode("CUR")]})
 await tryChange(24,u,b,200);equal(await ids(u),orig,"no overwrite");break}
 case "C12":{
 const b=manual(f,100,["frequency","temperature","resistance","voltage"]),bytes=Buffer.byteLength(JSON.stringify({...b,target:await ref(s,u)}))
 check(bytes<=262144,"payload");trace.push({bytes})
 const large=await plan(24,u,b);equal([large.channels,large.channelMetrics],[100,400],"maximum")
 await tryChange(24,u,manual(f,101),400);b.rows[0].metrics.push(metric(f,"current"));await tryChange(24,u,b,400)
 const g=generation(f,32,{localMetrics:["voltage","temperature"].map((k,i)=>metric(f,k,{nature:"SELF",metricKey:i?"cabinet_temperature":"supply_voltage"}))})
 await apply(s,24,d,g);const v=await totals(d,32,66,0);equal([v.channelMetrics,v.localMetrics],[64,2],"local count")
 for(const page of [1,2,3,4])equal((await X(s,17,{deviceId:d.deviceId,page})).total,"66","paged total")
 break}
 case "I01":{
 const a=await as("配甲")
 for(const k of ["temperature","humidity"]){
 await apply(a,22,ws,local(k,{nature:"SELF"}));const x=(await X(a,32,{deviceId:ws.deviceId,local:true,metricKey:k})).resolution
 equal([x.metric.deviceId,x.metric.definition.nature,x.connectionState],[ws.deviceId,"SELF","不适用"],"local");trace.push(x.metric.metricId)}
 await totals(ws,0,2,0);break}
 case "I02":{
 await apply(s,22,u,local("temperature"))
 await tryChange(22,u,local("temperature",{name:"另用温度"}),409)
 await tryChange(22,u,local("temperature",{metricKey:"another_temperature"}),400)
 const same=["room","more_room"].map(metricKey=>metric(f,"temperature",{metricKey,purpose:"室温"}))
 const bundle=await tryChange(22,u,metricChange(f,same.map((item,i)=>metricRow(item,null,{rowNumber:i+1}))),200)
 equal(bundle.preview.rows.map(row=>[row.result,row.field]),[["READY",undefined],["BLOCKED","purpose"]],"same use in batch")
 await tryChange(20,u,changeChannel(f,channel("CH01"),{addMetrics:same}),400)
 await tryChange(24,u,field(f,{localMetrics:same,rows:[]}),400)
 for(const metricKey of ["air_temperature","cabinet_temperature"])await apply(s,22,u,local("temperature",{metricKey,purpose:metricKey}))
 await tryChange(22,u,local("temperature",{metricKey:"more_temperature",purpose:" air_temperature "}),400)
 const v=await outputs(s,u);check(new Set(v.map(m=>m.metricId)).size===3&&v.every(m=>m.standard.standardId===temp.standardId),"same standard")
 await totals(u,0,3,0);break}
 case "I03":{
 const c=await ch(d),b=metricChange(f,[metricRow(metric(f,"frequency"),c)])
 equal((await plan(22,d,b)).skipped,1,"same")
 const a=await resolve(d,c,"frequency"),x=await resolve(d,await ch(d,"CH02"),"frequency")
 check(a.metric.metricId!==x.metric.metricId,"other position")
 await tryChange(22,other,b,[400,404,409]);await totals(other,0,0,0);break}
 case "I04":{
 for(const k of ["count","status_text","switch_state"]){
 await apply(s,22,u,local(k));equal((await resolve(u,null,k)).metric.standard.standardId,f.standards[k].standardId,"value type")}
 for(const [k,b] of [["switch_state",{lower:"0",upper:"1"}],["status_text",{unit:"Hz"}],["count",{lower:"0.5"}]])await tryChange(22,u,local(k,b),400)
 await totals(u,0,3,0);break}
 case "I05":{
 const b=generation(f,1);b.rows[0].metrics[1]=metric(f,"resistance");await apply(s,24,d,b);await apply(s,28,d,wiring(f,1))
 const c=await ch(d);equal((await resolve(d,c,"temperature")).metricState,"无匹配指标","not derived")
 equal((await resolve(d,c,"resistance")).metric.standard.unit,"Ω","resistance");break}
 case "I06":{
 const c=await ch(u),getM=()=>keyMetric(u,"temperature"),m=await getM()
 const name="通道温度",fields=["METRIC_FIELD_NAME","METRIC_FIELD_LOWER","METRIC_FIELD_UPPER"]
 await tryChange(22,u,edit(m,"UPDATE",t1,{name,lower:"80",upper:"-20"},fields),400)
 await apply(s,22,u,edit(m,"UPDATE",t1,{name,lower:"-20",upper:"80"},fields))
 await apply(s,22,u,edit(await getM(),"DISABLE",t2));await apply(s,22,u,edit(await getM(),"ENABLE",t3))
 for(const at of [t0,t1,t2,t3]){const v=await resolve(u,c,"temperature",at);equal([v.metric.metricId,v.metric.definition.name,v.metric.definition.enabled],[m.metricId,at===t0?"温度":name,at!==t2],"edit timeline")}
 break}
 case "I07":{
 const c=await ch(u),m=await keyMetric(u,"temperature")
 for(const patch of [{standardId:volt.standardId},{unit:"V"},{nature:"SELF"},{metricKey:"new_t"},{deviceId:d.deviceId}])await tryChange(22,u,edit(m,"UPDATE",t1,{name:"新",...patch},["METRIC_FIELD_NAME"]))
 await apply(s,22,u,edit(m,"REPLACE",t1,metric(f,"resistance",{name:"测温电阻",metricKey:"temperature"})))
 const first=await resolve(u,c,"temperature",before(t1)),next=await resolve(u,c,"temperature",t1)
 equal([first.metric.metricId,first.metric.standard.unit,next.metric.standard.unit,next.metric.definition.name],[m.metricId,"℃","Ω","测温电阻"],"replacement")
 check(next.metric.metricId!==m.metricId,"different identity")
 await tryChange(22,u,edit(m,"DISABLE",t2),[404,409]);break}
 case "I08":{
 const old=await ids(d),b=metricChange(f,(await pos(s,d)).slice(0,3).map((c,i)=>metricRow(metric(f,"resistance"),c,{rowNumber:i+1})))
 equal((await plan(22,d,b)).rows.length,3,"first plan");b.rows.pop();await apply(s,22,d,b)
 equal((await plan(22,d,b)).skipped,2,"no duplicates")
 const now=new Set(await ids(d));check(old.every(k=>now.has(k))&&(await ch(d,"CH03")).metrics.length===2,"other positions unchanged")
 await totals(d,32,66,0);break}
 case "I09":{
 const c=await ch(u),old=await keyMetric(u,"frequency")
 await apply(s,22,u,edit(old,"END",t1))
 const b=metricChange(f,[metricRow(metric(f,"frequency"),c)],{validFrom:t2});await apply(s,22,u,b)
 await tryChange(22,u,{...b,validFrom:before(t1)},409)
 const a=await resolve(u,c,"frequency",t0),gap=await resolve(u,c,"frequency",t1),z=await resolve(u,c,"frequency",t2)
 check(a.metric.metricId===old.metricId&&!gap.metric&&z.metric.metricId!==old.metricId,"validity gap");break}
 case "I10":{
 await apply(s,22,u,local("temperature"));await add(u);await add(u,"CH02")
 const selected=[]
 for(const c of [null,await ch(u),await ch(u,"CH02")])selected.push((await resolve(u,c,"temperature")).metric.metricId)
 equal(new Set(selected).size,3,"local/position")
 await reject(s,32,{deviceId:u.deviceId,metricKey:"temperature"},400);break}
 case "W01":{
 const a=await as("维甲"),c=await ch(u)
 const x=(await X(a,27,{deviceId:u.deviceId,channel:chTarget(c),intent:"CONNECT",keyword:"YB-001"})).items
 check(x.some(v=>v.device.deviceId===y1.deviceId),"choose by code")
 const op=await apply(a,28,u,connect("CH01","YB-001"))
 const [r]=await reverse(y1,{},a)
 equal([r.connectionId,r.deviceId,r.segments[0].metrics.map(m=>m.deviceId)],[op.rows[0].connection.connectionId,u.deviceId,[u.deviceId,u.deviceId]],"reverse metrics")
 await totals(y1,0,0,0);break}
 case "W02":{
 const retired=await register(s,"YB-035",f.types["振弦应变计"])
 for(const i of [8,10,12])equal((await lifecycle(s,i,[await rev(retired)],i===8?{}:{reason})).counts.success,1,"peer lifecycle")
 for(const k of ["CJ-003","YB-035","AI-S01"])await tryChange(28,u,connect("CH01",k),409)
 const q=connect("CH01","YB-034"),pre=await plan(28,u,q)
 check(pre.confirmations.length&&pre.rows[0].warnings.length,"unknown capability")
 await reject(s,29,confirm(pre,{confirmations:[]}))
 await apply(s,28,u,q);await totals(u,1,2,1);break}
 case "W03":{
 const w=await w7(),r=await ref(s,d),q=connect("CH07","YB-007")
 const v=await plan(28,d,q);equal(v.skipped,1,"same wire");check(!v.previewToken,"no changes")
 await tryChange(28,d,connect("CH07","YB-033"),409);equal(await ref(s,d),r,"wire revision");equal((await w7()).connectionId,w.connectionId,"old wire");break}
 case "W04":{
 const c=await ch(d,"CH07"),w=await w7(),m=await keyMetric(d,"frequency","CH07")
 await apply(s,28,d,disconnect(f,w));await apply(s,28,d,connect("CH07","YB-007",t2))
 const a=await resolve(d,c,"frequency",t1),v=await resolve(d,c,"frequency",t2)
 check(a.metric.metricId===m.metricId&&!a.connection&&a.connectionState==="未接线"&&v.connection.connectionId!==w.connectionId,"wire gap")
 await tryChange(28,d,disconnect(f,w,t3),409);break}
 case "W05":case "W06":case "W07":{
 const a=id==="W05"?await as("维全"):id==="W07"?await as("维甲"):s
 const lines=wiring(f).rows.map(x=>x.channelCode+"\t"+x.peerCode)
 const parse=lines=>{
 const {rows,errors}=wireInput(lines.join("\n"))
 check(!errors.length,"paste")
 return {action:"CONNECT",reason,rows:rows.map(({rowNumber,channelCode,peerCode})=>({rowNumber,channelCode,peerCode,purpose:"振弦测温",validFrom:t0}))}}
 if(id==="W05"){
 lines.splice(6,0,"");lines.unshift("通道编号\t传感器编码")
 const q=parse(lines)
 q.reason+=" 现场同步 YB-001、YB-017"
 const v=await plan(28,d,q,a);equal(v.rows.map(x=>x.rowNumber),q.rows.map(x=>x.rowNumber),"line numbers")
 const r=await apply(a,28,d,q)
 const returned=[],linked=[]
 for(const page of [1,2]){
 const h=await X(a,34,{operationId:r.receipt.operationId,page});equal(h.total,"32","wire rows");returned.push(...h.rows)
 const list=await X(a,26,{deviceId:d.deviceId,page});equal(list.total,"32","wire count");linked.push(...list.items)}
 equal(new Set(linked.map(w=>w.connectionId)).size,32,"two pages")
 for(const n of [7,20,21,32]){const item=returned[n-1];equal([item.rowNumber,item.connection.start.channelCode,item.connection.start.peer.deviceCode],[q.rows[n-1].rowNumber,q.rows[n-1].channelCode,q.rows[n-1].peerCode],"paired row")}
 const reader=await as("读甲"),operationId=r.receipt.operationId,channelId=returned[0].connection.channelId
 for(const [actor,full] of [[a,true],[reader,false]]){
 const direct=await links(actor,d,{history:true,channelId}),back=await reverse(y1,{history:true},actor)
 const resolve=(await X(actor,33,{deviceId:d.deviceId,channelId,metricKey:"frequency",at:t0})).resolution
 const events=await Promise.all([d,y1].map(async k=>(await X(actor,30,{deviceId:k.deviceId,operationId,channelId})).items[0]))
 for(const event of events){
 equal(event.rows.length,1,"filtered batch event")
 equal(event.reason,full?q.reason:undefined,"batch event reason")}
 for(const w of [direct[0],back[0],resolve.connection,...events.map(e=>e.rows[0].connection)]){
 equal(w.peerId,y1.deviceId,"visible endpoint retained")
 equal(w.start.reason,full?q.reason:"","batch fact reason")}
 if(!full)check(!JSON.stringify([direct,back,resolve,events]).includes("YB-017"),"restricted batch peer")}
 await totals(d,32,64,32)
 }else if(id==="W06"){
 for(const arr of [[lines[6],lines[6]],["CH07\t"],[lines[6]+"\t3"],["CH07\t=1+1"],Array.from({length:101},(_,i)=>"C"+i+"\tY"+i)]){
 const {errors}=wireInput(arr.join("\n"));check(errors.length>0,"paste issue");trace.push(errors.at(-1))}
 await tryChange(28,d,parse([lines[6],"CH99\tYB-008"]),200)
 await apply(a,28,d,parse([lines[6]]));await totals(d,32,64,1)
 }else{
 const blocked=async(line)=>{const v=(await tryChange(28,d,parse([...lines.slice(0,16),line]),200,a)).preview
 check(!JSON.stringify(v).includes("YB-017"),"restricted name")
 return v.rows.at(-1)}
 equal(await blocked(lines[16]),await blocked("CH17\tMISSING"),"indistinguishable peer")
 await totals(d,32,64,0);await apply(a,28,d,parse(lines.slice(0,16)));await totals(d,32,64,16)
 }
 break}
 case "W08":{
 const g=generation(f,2);g.rows[0].metrics=[metric(f,"frequency")];g.rows[1].metrics=[metric(f,"resistance")]
 await apply(s,24,d,g);const q=wiring(f,2);q.rows[1].peerCode="YB-001";await tryChange(28,d,q,200)
 q.rows[0].purpose="振弦";q.rows[1].purpose="测温";check((await plan(28,d,q)).confirmations.length,"dual purpose")
 await apply(s,28,d,q);const v=await reverse(y1)
 equal(v.map(w=>w.segments[0].metrics[0].standard.unit).sort(),["Hz","Ω"],"split purpose")
 await totals(d,2,2,2);break}
 case "W09":{
 for(const peer of [y1,f.devices["YB-017"]])equal((await reverse(peer)).length,1,"logical reverse")
 for(const [code,purpose] of [["IN1","INTERNAL"],["IN2","BUILTIN"]])await apply(s,20,u,changeChannel(f,channel(code,{purpose}),{addMetrics:[metric(f,"temperature")]}))
 await apply(s,28,u,connect("IN2","YB-003"))
 equal((await resolve(u,await ch(u,"IN1"),"temperature")).connectionState,"不适用","own element")
 equal((await reverse(f.devices["YB-003"]))[0].channelId,(await ch(u,"IN2")).channelId,"built-in")
 await totals(u,3,4,3);break}
 case "W10":{
 const a=await as("维全"),orig=await ids(d),peer=await rev(y7),w=await w7()
 const x=await apply(a,28,d,replace(f,w));equal(await ids(d),orig,"unchanged configuration")
 equal(await rev(y7),peer,"sensor immutable")
 const all=await links(a,d,{history:true}),end=all.find(v=>v.connectionId===w.connectionId),start=all.find(v=>v.peerId===y33.deviceId)
 equal([all.length,end.validTo,start.validFrom,end.end.operationId,start.start.operationId],[33,t1,t1,x.receipt.operationId,x.receipt.operationId],"swap")
 for(const fact of [end.end,start.start])check(fact.actor.id===a.user.id&&Date.parse(fact.recordedAt)>Date.parse(t1),"registered later")
 const g=generation(f,7);g.rows=g.rows.slice(-1)
 equal((await plan(24,d,g,a)).skipped,1,"unchanged before later wiring")
 g.rows[0].metrics.push(metric(f,"resistance"))
 const stale=await tryChange(24,d,g,409,a)
 equal(stale.detailCode,"INTERVAL_CONFLICT","append cannot cross wiring")
 check((await plan(24,d,{...g,validFrom:t2},a)).previewToken,"later append allowed")
 await totals(d,32,64,32);break}
 case "W11":{
 const w=await w7()
 for(const q of [replace(f,w,{peerCode:"YB-007"}),replace(f,w,{validFrom:new Date(Date.now()+86400000).toISOString()}),replace(f,w,{validFrom:t0}),replace(f,w,{validFrom:before(t0)}),{...replace(f,w),reason:""}])await tryChange(28,d,q)
 check((await plan(28,d,replace(f,w))).previewToken,"cancelled")
 await totals(d,32,64,32);equal((await snapshot()).segments,32,"not committed");break}
 case "W12":{
 const g=generation(f,12);g.rows=g.rows.slice(-1);await apply(s,24,other,g)
 await apply(s,28,other,connect("CH12","YB-007",t2))
 const [b,a]=await reverse(y7,{history:true,from:t0,until:t3})
 equal([a.deviceId,a.start.channelCode,a.validTo,b.deviceId,b.start.channelCode,b.validFrom],[d.deviceId,"CH07",t1,other.deviceId,"CH12",t2],"sensor history")
 equal(new Set([a,b].flatMap(w=>w.segments[0].metrics.map(m=>m.metricId))).size,4,"distinct measured outputs")
 break}
 case "W13":{
 const m=await keyMetric(d,"temperature","CH07")
 await apply(s,22,d,edit(m,"END",t1))
 await apply(s,22,d,metricChange(f,[metricRow(metric(f,"resistance"),await ch(d,"CH07"))],{validFrom:t2}))
 const [w]=await reverse(y7,{history:true})
 equal(w.segments.map(v=>v.metrics.map(m=>m.definition.metricKey).sort()),[["frequency","temperature"],["frequency"],["frequency","resistance"]],"split")
 const [cut]=await reverse(y7,{history:true,from:t1,until:t2})
 equal([cut.connectionId,cut.segments.length,cut.segments[0].metrics.length],[w.connectionId,1,1],"history slice");break}
 case "W14":{
 const w=await w7(),op=w.start.operationId
 await apply(s,28,d,disconnect(f,w,t2));await tryChange(28,d,connect("CH07","YB-034",before(t1)),409)
 for(const k of [d,y7,y33]){const items=await history(k,{operationId:op});equal([items.length,items[0].rows[0].validFrom],[1,t1],"swap event")}
 const now=await resolve(d,await ch(d,"CH07"),"frequency",t2);equal(now.connectionState,"未接线","after disconnect")
 break}
 case "T01":{
 const checkState=async(state,codes)=>{const v=await X(s,31,{deviceId:u.deviceId});equal(v.state,state,"state "+v.state);equal(v.items.map(x=>x.code).sort(),codes.sort(),"missing");trace.push([state,codes])}
 await checkState("未配置",[])
 await apply(s,20,u,changeChannel(f,channel("CH01")));await checkState("部分配置",["NO_METRIC","NO_CONNECTION"])
 await apply(s,22,u,metricChange(f,[metricRow(metric(f,"frequency"),await ch(u))]));await checkState("部分配置",["NO_CONNECTION"])
 await apply(s,28,u,connect("CH01","YB-001"));await checkState("配置完整",[])
 await apply(s,20,u,changeChannel(f,channel("CH02",{enabled:false})));await checkState("配置完整",[])
 check((await resolve(u,await ch(u),"frequency")).ready,"ready");break}
 case "T02":{
 const c=await ch(d,"CH07"),m=await keyMetric(d,"frequency","CH07")
 for(const at of [before(t1),t1,after(t1),undefined]){
 const v=await resolve(d,c,"frequency",at)
 equal([v.metric.metricId,v.metric.standard.unit,v.connection.peerId,v.deviceState],[m.metricId,"Hz",at===before(t1)?y7.deviceId:y33.deviceId,at?"管理状态未知":"ENABLED"],"half-open boundary")}
 break}
 case "T03":{
 await apply(s,28,u,connect("CH01","YB-007",t2));const c=await ch(u)
 const a=await resolve(u,c,"frequency",t1);check(a.metric&&a.connectionState==="未记录","prewiring")
 for(const [k,t] of [["frequency",before(t0)],["missing",t1]])check(!(await resolve(u,c,k,t)).metric,"no data")
 for(const at of [new Date(Date.now()+86400000).toISOString(),t1.slice(0,-1)])await reject(s,33,{deviceId:u.deviceId,channelId:c.channelId,metricKey:"frequency",at},400)
 break}
 case "T05":{
 for(const [k,i,expected] of [[y7,10,[false,true]],[y7,8,[true,true]],[d,10,[false,false]],[d,8,[true,true]]]){
 await act(i,k);const actual=[]
 for(const code of ["CH07","CH08"])actual.push((await resolve(d,await ch(d,code),"frequency")).ready)
 equal([(await reverse(y7))[0].peerStatus,(await w7()).peerStatus],[(await rev(d)).status,(await rev(y7)).status],"directional status")
 equal(actual,expected,"independent lifecycle");await totals(d,32,64,32)}
 break}
 case "T06":{
 const c=await ch(d,"CH07"),w=await w7(),operationId=w.start.operationId
 const first=await history(d,{validFrom:t1,validUntil:t2,channelId:c.channelId})
 equal(first.map(x=>x.operationId),[operationId],"field interval")
 equal((await history(d,{recordedFrom:t1,recordedUntil:t2})).length,0,"record time distinct")
 const when=first[0].recordedAt,recordedFrom=new Date(Date.parse(when)-1000).toISOString(),recordedUntil=new Date(Date.parse(when)+1000).toISOString()
 check((await history(d,{recordedFrom,recordedUntil})).some(x=>x.operationId===operationId),"real registration")
 await rename(y33,"换件后的传感器")
 equal((await change(s,f.groups.A,true,[await rev(y33)])).counts.success,1,"group")
 await renameModel("VW-800","振弦型号新名")
 const again=(await history(d,{operationId}))[0]
 equal(again.rows[0].connection.start,first[0].rows[0].connection.start,"frozen label")
 equal([(await rev(y33)).name,again.rows[0].connection.start.peer.name],["换件后的传感器","YB-033"],"old/current")
 break}
 case "T07":{
 const prior=await ids(u)
 for(const [i,k,old] of [[85,mc],[87,"MC-16",mc],[89,null,"MC-16"]]){
 const q={target:target(await rev(u)),...k?{model:modelTarget(await modelNow(k))}:{},...old?{oldModelId:f.models[old].modelId,reason}:{}}
 const p=(await device(s,i,q)).preview
 await device(s,i+1,confirm(p,k?{confirmDifference:true,confirmDuplicate:true}:{}))
 equal(await ids(u),prior,"binding preserves channel")
 const diff=await compare(u)
 if(k==="MC-16")check(JSON.stringify(diff).includes("不支持"),"temperature incompatibility")
 if(!k)check(!diff.length&&!(await rev(u)).modelSummary,"detach")
 }
 await totals(u,1,2,0);break}
 case "T08":{
 const old=await ids(d),before=(await snapshot()).versions
 const view=(await device(s,70,{targets:[modelTarget(await modelNow(mc))],reason})).preview
 equal((await batch(s,71,view)).counts.success,1,"model stop")
 const g=generation(f,1,{model:modelTarget(await modelNow(mc))});await tryChange(24,other,g,409)
 await apply(s,20,d,update(await ch(d),"UPDATE",t1,{changedFields:["CHANNEL_FIELD_NAME"],draft:{name:"现场首路",modes:[],parameters:[]}}))
 const item=await modelNow(mc),restore=(await device(s,68,{targets:[modelTarget(item)]})).preview
 equal((await batch(s,69,restore)).counts.success,1,"model resume")
 const newParent=await createType(s,"仪表")
 const x=(await device(s,42,{typeId:f.types["数据采集仪"].typeId})).type
 const move=(await device(s,47,{target:typeTarget(x),parent:typeTarget(newParent)})).preview
 await device(s,48,confirm(move,{confirmRestore:false}))
 const correction=(await device(s,66,{target:modelTarget(await modelNow(mc)),changedFields:["IDENTITY_FIELD_MANUFACTURER"],manufacturer:"新厂商",reason})).preview
 await device(s,67,confirm(correction,{confirmModelDuplicate:correction.duplicateModel,confirmDeviceDuplicate:correction.duplicateDevice}))
 await renameModel(mc,"新型号显示名")
 equal(await ids(d),old,"preserved");await totals(d,32,64,32)
 const after=(await snapshot()).versions;equal(after,before.map(([k,c,w])=>[k,c+(k===d.deviceId?1:0),w]),"only explicit change")
 break}
 case "T09":{
 await add(p);await apply(s,28,p,connect("CH01","YB-034"))
 check(!(await resolve(p,await ch(p),"frequency")).ready,"pending unready")
 await act(14,p,false);await act(8,p)
 equal((await resolve(p,await ch(p),"frequency")).deviceState,"ENABLED","first use")
 await device(s,6,{target:target(await rev(p)),input:{changedFields:["DEVICE_FIELD_DEVICE_CODE"],deviceCode:"NEW"}},409)
 const k=await register(s,"CJ-005",f.types["数据采集仪"]);await act(8,k);await totals(k,0,0,0);break}
 case "T10":{
 for(const k of [d,y7]){await act(10,k);await act(12,k,false)}
 const w=await w7();await apply(s,28,d,disconnect(f,w));await act(12,y7)
 equal((await reverse(y7,{history:true}))[0].connectionId,w.connectionId,"retired peer history")
 await tryChange(28,d,connect("CH07","YB-007",t2),409);await totals(d,32,64,31);break}
 case "T11":{
 const c=await ch(u);await act(10,u)
 const when=(await rows("select to_char(clock_timestamp() at time zone 'UTC','YYYY-MM-DD\"T\"HH24:MI:SS.US\"Z\"') as at"))[0].at
 await act(12,u)
 const old=await resolve(u,c,"temperature",when),now=await resolve(u,c,"temperature")
 check(old.deviceState==="DISABLED"&&old.metric&&!now.metric,"retirement cutoff")
 equal((await ch(u)).channelId,c.channelId,"final snapshot")
 await tryChange(20,u,update(await ch(u),"DISABLE",t2),409)
 for(const i of [14,8])await act(i,u,false)
 equal((await change(s,f.groups.A,false,[await rev(u)])).counts.success,1,"remove retired")
 break}
 case "T12":{
 await add(p);const k=await register(s,"CJ-005",f.types["数据采集仪"]),old=await ids(p)
 const pre=(await device(s,91,{items:[target(await rev(p)),target(k)],model:modelTarget(await modelNow(mc))})).preview
 const confirmations=pre.items.filter(x=>x.result==="DUPLICATE").map(x=>({itemId:x.itemId,confirmDifference:x.differenceRequired,confirmDuplicate:x.duplicate}))
 equal((await batch(s,92,pre,{confirmations})).counts.success,2,"bulk bind")
 const del=await lifecycle(s,14,[await rev(p),await rev(k)])
 equal([del.counts.success,del.counts.failed],[1,1],"legacy partial batch")
 equal(await ids(p),old,"preserve config")
 const imp=await upload(s,"acquisition");equal(imp.counts.success,1,"register import")
 const [v]=await rows("SELECT id,status,(select count(*)::int from device_group_members g where g.device_id=d.id) groups FROM devices d WHERE device_code='CJ-006' AND deleted_at IS NULL")
 equal([v.status,v.groups],["PENDING",0],"import default");await totals({deviceId:v.id},0,0,0)
 break}
 case "K09":{
 const a=await as("维全"),w=await w7(),pre=await plan(28,d,replace(f,w),a)
 const ticket=body(pre),operationId=ticket.operationId
 const pending=body(await plan(28,d,disconnect(f,w),a))
 const client=uuid(),res=await fetch(base+methods[143].path,{method:"POST",headers:{
 "Content-Type":"application/protojson","Accept":"application/protojson",Cookie:a.cookie,Origin:base,
 "X-CSRF-Token":a.csrf,"X-Client-Request-Id":client},body:JSON.stringify(ticket)})
 await res.body.cancel()
 const request=res.headers.get("x-request-id")
 check(res.status===200&&request,"lost response")
 record("rpc",{i:143,name:methods[143].name,actor:a.user.id,operation:operationId,status:res.status,client,request,cancelled:true})
 equal((await auditFor(operationId)).length,1,"committed before restart")
 const sync=async(start,done)=>{
 writeFileSync(out+"/"+start,operationId)
 for(let i=0;i<900;i++){if(existsSync(out+"/"+done))return;await wait(200)}
 throw Error("timeout "+done)}
 await sync("committed","restarted")
 const getResult=async()=>X(a,34,{operationId})
 const restored=await getResult()
 equal(restored.receipt.requestId,request,"lookup original")
 await verifyWrite(a,28,restored,1)
 await reject(a,29,pending,409,"PREVIEW_STALE")
 await rename(y33,"换件新名")
 check(!JSON.stringify(await getResult()).includes("换件新名"),"label must stay historical")
 equal((await change(s,f.groups.B,false,[await rev(y33)])).counts.success,1,"revoke target")
 const projected=await getResult()
 check(!JSON.stringify(projected).includes(y33.deviceId)&&!projected.rows.length,"conceal result")
 await reject(s,34,{operationId},404)
 await reject(await as("空员"),34,{operationId},403)
 const next=body(await plan(28,d,disconnect(f,(await links(a,d)).find(w=>w.peerId===y1.deviceId)),a))
 await sync("pending","removed")
 await reject(a,29,next,409,"PREVIEW_STALE")
 equal((await snapshot()).segments,33,"once");equal((await auditFor(operationId)).length,1,"one audit");break}
 case "K10":{
 const w=await w7(),operationId=w.start.operationId,c=await ch(d,"CH07")
 const left=await resolve(d,c,"frequency",before(t1)),right=await resolve(d,c,"frequency",t1)
 equal([left.connection.peerId,right.connection.peerId,left.metric.metricId],[y7.deviceId,y33.deviceId,right.metric.metricId],"restored attribution")
 await totals(d,32,64,32)
 const std=(await X(s,2,{standardId:freq.standardId})).standard
 const op=await X(s,34,{operationId})
 await verifyWrite(s,28,op,1)
 const real={ids:await ids(d),op,standard:std,revision:await cap(mc),summary:await snapshot(),audit:await auditFor(operationId),left,right}
 equal(real.summary.segments,33,"all segments")
 const hash=t=>createHash("sha256").update(t).digest("hex"),location=out+"/restore.json"
 if(stage==="backup"){
 const q=await plan(28,d,disconnect(f,w,t2));writeFileSync(location,JSON.stringify({real,proof:hash(q.previewToken)}))
 }else{
 const saved=JSON.parse(readFileSync(location));equal(real,saved.real,"restored snapshots")
 const old=process.env.ACQUISITION_SOURCE_KEYS.split(/\s+/).map(k=>k.split(":").at(-1)).find(k=>hash(k)===saved.proof)
 check(old,"isolated redis transfer control")
 await reject(s,29,{operationId:uuid(),previewToken:old,confirmations:[]},409,"PREVIEW_STALE")
 }
 break}
 case "V07":{
 const c=await ch(u),target=await ref(s,u),raw={deviceId:u.deviceId,channelId:c.channelId,metricKey:"frequency"}
 for(const [i,input] of [[16,{deviceId:u.deviceId,unknown:1}],[16,'{"deviceId":"'+u.deviceId+'","deviceId":"'+u.deviceId+'"}'],[16,{device_id:u.deviceId}],
 [20,{...update(c,"UPDATE",t1,{draft:{name:"改名",modes:[],parameters:[]},changedFields:["CHANNEL_FIELD_UNSPECIFIED"]}),target}],
 [16,{deviceId:null}],[16,{deviceId:"bad"}],[33,{...raw,at:t1.replace("Z","+00:00")}],[32,{...raw,value:"19.2"}]]){
 await reject(s,i,input,400,"INVALID_ARGUMENT")}
 const mcDraft=draftMC();mcDraft.schemes[0].name="字节边界"
 const inputs=[[1,{}],[16,{deviceId:u.deviceId}],[12,await capChange(mc,mcDraft)],[20,{target,...changeChannel(f,channel("CH02"))}],
 [22,{target,...local("voltage")}],[24,{target,...manual(f,2)}],[28,{target,...connect("CH01","YB-001")}]]
 for(const direct of [false,true]){
 for(const [i,obj] of inputs){
 const n=(i<=1||i===16?16:256)*1024,v=JSON.stringify(obj),padded=v+" ".repeat(n-Buffer.byteLength(v))
 for(const extra of [0,1]){const v=await X(s,i,padded+" ".repeat(extra),extra?413:200,extra?"PAYLOAD_TOO_LARGE":undefined,{direct})
 if(!extra&&i>=12&&i!==16)check(v.preview.previewToken,"valid padded preview");trace.push({direct,i,bytes:n+extra,status:extra?413:200})}}
 for(const [h,status] of [["X-Client-Request-Id",400],["Origin",403],["X-CSRF-Token",403]])await X(s,16,{deviceId:u.deviceId},status,null,{direct,headers:{[h]:undefined}})}
 break}
 default:throw Error("missing independent scenario "+id)
 }
 return trace
}
await run(async()=>{
 check(level,"unknown case "+id)
 const admin=await login()
 const snapshotPath=out+"/fixture.json"
 let f
 if(stage==="restore")f=JSON.parse(readFileSync(snapshotPath))
 else{
 f=await fixture(admin,level,id.startsWith("A")?undefined:names[id]??[])
 f.case=id
 await setup(admin,f,level)
 writeFileSync(snapshotPath,JSON.stringify(f))
 }
 const initial=await snapshot()
 await facts("before")
 // Only generated synthetic fixture values can appear here. Do not retain
 // capabilities that can authorize a write, files, or unparsed message bodies.
 observeRequests(({input,response,...exchange})=>{
  const x=exchange.i>114
  const request=x&&typeof input==="object"?input:{bytes:Buffer.byteLength(typeof input==="string"?input:JSON.stringify(input))}
  const result=x?response:{fields:Object.keys(response)}
  const safe=JSON.stringify({...exchange,input:request,response:result},(key,value)=>
   /token|ticket|cookie|secret|password|continuation|contentBase64|externalUrl/i.test(key)?undefined:value)
  record("exchanges",JSON.parse(safe))
 })
 const results=await cases(admin,f)
 await facts("after")
 const final=await snapshot()
 if(stage!=="backup"){
 const requests=readFileSync(out+"/rpc.ndjson","utf8").trim().split("\n").map(JSON.parse)
 const observed={id,level,project:readFileSync(out+"/project.txt","utf8").trim(),initial,final,results,actors:[...new Set(requests.map(x=>x.actor))],requests:requests.length}
 writeFileSync(out+"/case.json",JSON.stringify(observed))
 console.log(id,"sample",level,"verified requests",requests.length,"events",initial.events,final.events)
 }
})
