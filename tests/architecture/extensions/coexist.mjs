import {run,rows,login,check,base} from "../../support/http.mjs"
import {scope,binding} from "../../support/access.mjs"
import {assign,device,list,equal,count,detail} from "../../contract/device/client.mjs"

await run(async()=>{
 const phase=process.argv[2],admin=await login(),viewer=await login("devzhang")
 const active=phase!=="removed"
 const modules=await rows("select distinct module from permissions where status='ACTIVE' order by module")
 equal(modules.map(x=>x.module),[...active?["device"]:[],"identity","sample_a","sample_b"],"mixed active modules")
 equal(await count("select count(*) n from devices"),4,"retirement must preserve stored devices")
 await device(admin,1,{},active?200:404)
 if(phase==="installed"){
  equal((await list(viewer)).items.length,3,"device scope before retirement")
  await rows("insert into sample_a.records(id,name,category_id,owner_id,created_at) values('B1','同号记录','X',$1,now())",[viewer.user.id])
  await assign(admin,viewer.user.id,"并存甲",["sample_a.record.read"],[binding("sample_a.record.read",[scope("sample_a.record.owned_by_me")])])
  await assign(admin,viewer.user.id,"并存乙",["sample_b.entry.read"],[binding("sample_b.entry.read",[scope("sample_b.entry.by_level",{enumValue:"L2"})])])
 }else {
  await device(viewer,1,{},active?403:404)
 }
 for(const [mod,path,ids] of [["a","records",["B1"]],["b","entries",["B5","B6"]]]){
   const response=await fetch(base+"/api/sample_"+mod+"/v1/"+path,{headers:{Accept:"application/protojson",Cookie:viewer.cookie}})
   check(response.status===200,"shared local ID "+mod+" "+response.status)
   const value=await response.json()
   equal(value[path].map(x=>x.id),ids,"mixed module scope "+mod)
   detail("V03",{phase,mod,ids,request:response.headers.get("x-request-id")})
 }
 console.log("V03",phase,"isolated local IDs and stored device data preserved")
})
