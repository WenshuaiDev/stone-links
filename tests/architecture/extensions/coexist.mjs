import {run,rows,login,check,base} from "../../support/http.mjs"
import {scope,binding} from "../../support/access.mjs"
import {assign,device,list,equal,count,detail,get} from "../../contract/device/client.mjs"

import {standard,apply,lifecycle,channel,metric,changeChannel,times,pos,outputs,links} from "../../contract/device/acquisition-seed.mjs"

await run(async()=>{
 const phase=process.argv[2],admin=await login(),viewer=await login("devzhang")
 const active=phase!=="removed"
 const modules=await rows("select distinct module from permissions where status='ACTIVE' order by module")
 equal(modules.map(x=>x.module),[...active?["device"]:[],"identity","sample_a","sample_b"],"mixed active modules")
 equal(await count("select count(*) n from devices"),4,"retirement must preserve stored devices")
 await device(admin,1,{},active?200:404)
 await device(admin,115,{},active?200:404)
 if(phase==="installed"){
  const coexist=await standard(admin,{code:"coexist",name:"共存",valueType:"BOOLEAN",natures:["RAW"]})
  const pair=await Promise.all((await list(admin)).items.slice(0,2).map(d=>get(admin,d.deviceId)))
  const pending=pair.filter(d=>d.status==="DEVICE_STATUS_PENDING")
  if(pending.length)equal((await lifecycle(admin,8,pending)).counts.success,pending.length,"activate pair")
  const [owner,peer]=pair
  const f={case:"V10",standards:{coexist},...times()}
  await apply(admin,20,owner,changeChannel(f,channel("CO1"),{addMetrics:[metric(f,"coexist")]}))
  await apply(admin,28,owner,{action:"CONNECT",reason:"重装核对",rows:[{rowNumber:1,channelCode:"CO1",peerCode:peer.deviceCode,purpose:"共存",validFrom:f.t0}]})
  await assign(admin,viewer.user.id,"共存标准查阅",["device.standard.read"])
  await device(viewer,115)
 }else{
  await device(viewer,115,{},active?403:404)
  if(active) equal((await device(admin,115)).items.map(x=>x.code),["coexist"],"X01 preserved after reinstall")
 }
 if(phase==="installed"){
  equal((await list(viewer)).items.length,3,"device scope before retirement")
  await rows("insert into sample_a.records(id,name,category_id,owner_id,created_at) values('B1','同号记录','X',$1,now())",[viewer.user.id])
  await assign(admin,viewer.user.id,"并存甲",["sample_a.record.read"],[binding("sample_a.record.read",[scope("sample_a.record.owned_by_me")])])
  await assign(admin,viewer.user.id,"并存乙",["sample_b.entry.read"],[binding("sample_b.entry.read",[scope("sample_b.entry.by_level",{enumValue:"L2"})])])
 }else {
  await device(viewer,1,{},active?403:404)
 }
 const facts=await rows("select c.device_id,c.peer_id,c.id as link,c.channel_id,m.id as metric,m.standard_id,c.valid_from from device_connections c join device_metrics m on m.channel_id=c.channel_id")
 equal(facts.length,1,phase+" protected linkage")
 const [fact]=facts
 if(active){
  const owner={deviceId:fact.device_id}
  equal((await pos(admin,owner)).map(x=>x.channelId),[fact.channel_id],phase+" channel")
  equal((await outputs(admin,owner)).map(x=>x.metricId),[fact.metric],phase+" metric")
  equal((await links(admin,owner)).map(x=>x.connectionId),[fact.link],phase+" connection")
 }
 detail("V10",{phase,fact})
 for(const [mod,path,ids] of [["a","records",["B1"]],["b","entries",["B5","B6"]]]){
   const response=await fetch(base+"/api/sample_"+mod+"/v1/"+path,{headers:{Accept:"application/protojson",Cookie:viewer.cookie}})
   check(response.status===200,"shared local ID "+mod+" "+response.status)
   const value=await response.json()
   equal(value[path].map(x=>x.id),ids,"mixed module scope "+mod)
   detail("V03",{phase,mod,ids,request:response.headers.get("x-request-id")})
 }
 console.log("V03",phase,"isolated local IDs and stored device data preserved")
})
