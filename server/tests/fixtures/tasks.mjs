import {writeFileSync} from "node:fs"
import {setTimeout as delay} from "node:timers/promises"
import {base,send,rows,run,login,check} from "/checks/http.mjs"
import {commit,scope,binding,draft,grant,state,role,subject} from "/checks/access.mjs"
const module=process.argv[2]
const isA=module==="a", domain=isA?"sample_a.record":"sample_b.entry", act=domain+".read"
const path=base+"/api/sample_"+module+"/v1/"+(isA?"records":"entries")
const signal=name=>rows("INSERT INTO fixture_apps.steps(name) VALUES($1)",[name])
async function wait(name) {
 for(let i=0;i<240;i++){
  if((await rows("SELECT 1 FROM fixture_apps.steps WHERE name=$1",[name])).length)return
  await delay(40)
 }
 throw Error("no worker checkpoint "+name)
}
await run(async()=>{
 const admin=await login(),old=[await login("viewer003"),await login("viewer003")]
 const receiver=subject(old[0].user.id)
 const checkReads=async(status)=>{
  for(const session of old){
   const page=await fetch(path,{headers:{Accept:"application/protojson",Cookie:session.cookie}})
   check(page.status===status,"session after change "+page.status)
   await page.json()
  }
 }
 const comparisons=[]
 const inspect=async(expected)=>{
  const id=isA?"A2":"B2"
  const response=await send("POST","/authorization/inspect",{subject:receiver,permissionCode:act,targetRef:{domain,id}},admin)
  const outcome=response.value.inspection.decision
  check(outcome==="INSPECTION_DECISION_"+expected,"inspection "+outcome)
  comparisons.push({id,request:response.request,outcome,sources:response.value.inspection.matchedSources.map(x=>x.grantId)})
 }
 await checkReads(403)
 await inspect("DENY")
 const actions=isA?[act,domain+".export"]:[act]
 const primary=await role(admin,"交付审批",actions),extra=await role(admin,"追加审批",actions)
 const access=(other=false,expiry={})=>draft(other?extra:primary,actions.map(code=>binding(code,[isA?scope(domain+".by_id",{identifierList:{values:[other?"A6":"A2"]}}):scope(domain+".by_level",{enumValue:other?"L2":"L1"})])),expiry)
 const add=(alt,until)=>grant(admin,receiver,access(alt,until))
 const testRole=await role(admin,"停用对照",actions)
 const testGrant=await grant(admin,receiver,{...access(false),roleId:testRole.id,expectedRoleVersion:testRole.version})
 await checkReads(200)
 await inspect("ALLOW")
 await commit(admin,"DisableRole","POST","/roles/"+testRole.id+"/disable",testRole.id,{expectedVersion:testRole.version,reason:"停用核对"})
 await checkReads(403)
 await inspect("DENY")
 await state(admin,testGrant,"Revoke")
 for(const step of ["queued","reading","generated","download","send","idle","expired","facts","disabled"]){
  const until=step==="expired"?{validUntil:new Date(Date.now()+2200).toISOString()}:{}
  const g=await add(false,until)
  await checkReads(200)
  await signal("begin-"+step)
  let increase,disabled
  if(step==="send"){
   await wait("expand")
   increase=await add(true)
   await signal("expanded")
  }
  await wait("armed-"+step)
  if(increase)await state(admin,increase,"Revoke")
  if(step==="expired"){
   while((await rows("select clock_timestamp()<$1::timestamptz as pending",[until.validUntil]))[0].pending)await delay(25)
  }else if(step==="facts"){
   await rows("alter table sample_"+module+".facts rename to offline")
  }else if(step==="disabled"){
   const v=(await send("GET","/users/"+receiver.id,undefined,admin)).value.user.version
   disabled=(await send("POST","/users/"+receiver.id+"/disable",{expectedVersion:v},admin)).value.user
  }else await state(admin,g,"Revoke")
  await signal("changed-"+step)
  await checkReads(step==="facts"?503:step==="disabled"?401:403)
  if(step==="expired"||step==="reading")await inspect("DENY")
  await wait("cancelled-"+step)
  if(step==="facts")await rows("alter table sample_"+module+".offline rename to facts")
  if(disabled)await commit(admin,"EnableUser","POST","/users/"+receiver.id+"/enable",receiver.id,{expectedVersion:disabled.version})
  const reset=step==="facts"||disabled?g:await add(false)
  await signal("restored-"+step)
  await wait("done-"+step)
  await state(admin,reset,"Revoke")
 }
 const events=await rows("select actor,rpc,action,recorded_at from fixture_apps.events order by recorded_at")
 const steps=await rows("select * from fixture_apps.steps order by recorded_at")
 check(events.filter(x=>x.action==="CANCEL").length===10&&events.filter(x=>x.action==="DOWNLOAD").length===1,"no lingering results")
 check(events.filter(x=>x.action==="SEND").length===1,"delivery limited to expansion")
 writeFileSync("/evidence/delivery.json",JSON.stringify({steps,events,comparisons},null,2))
 console.log(module,"9 live task and stream changes, two sessions, no old result delivered")
})
