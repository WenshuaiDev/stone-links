// A clean browser context re-opens the server-backed view after each case.
// Preserve visible text, action labels and correlation IDs, never form values.
import { chromium, expect } from "@playwright/test"
import { readFileSync,writeFileSync } from "node:fs"
const out=process.env.EVIDENCE_DIR
const read=name=>JSON.parse(readFileSync(out+"/"+name+".json","utf8"))
const {id}=read("case"),fixture=read("fixture")
const [code,role]=JSON.parse(readFileSync("/checks/contract/device/acquisition-pages.json","utf8"))[id]
const protectedCopy=id==="A02"
const standard=code==="standards",model=!!fixture.models[code]
const browser=await chromium.launch()
try{
 const page=await browser.newPage({locale:"zh-CN",viewport:{width:1440,height:900},baseURL:process.env.BASE_URL,ignoreHTTPSErrors:true,serviceWorkers:"block"})
 page.setDefaultTimeout(10000)
 const responses=[]
 page.on("response",r=>{
 const path=new URL(r.url()).pathname
 if(path.startsWith("/api/device/")||protectedCopy&&path.startsWith("/api/v1/roles/"))responses.push({path,status:r.status(),id:r.headers()["x-request-id"]})
 })
 const click=async(scope,name)=>scope.getByRole("button",{name,exact:true}).click()
const path=protectedCopy?"/system/roles/"+read("case").results.copiedRole:"/extensions/device"+(standard&&id!=="S01"?"/standards":model?"/models":"")
 const title=protectedCopy?"角色详情":standard?"标准采集指标":model?"设备型号":"设备台账"
 await page.goto(path)
 await page.getByLabel("用户名",{exact:true}).fill(role?fixture.users[role].username:"admin")
 await page.getByLabel("密码",{exact:true}).fill(process.env.ADMIN_PASSWORD)
 await page.getByLabel("密码",{exact:true}).press("Enter")
 const main=page.locator("main")
 await expect(main.locator("h1")).toHaveText(title)
 let scope=main
 if(protectedCopy){
 await expect(main).toContainText(code)
 await main.getByLabel("只看已选",{exact:true}).check()
 const deletion=main.getByLabel("device.standard.delete",{exact:true})
 await expect(deletion).toBeChecked()
 await expect(deletion).toBeDisabled()
 await expect(main).toContainText("受保护")
 await expect(main).toContainText("该角色只读")
 await expect(main.getByRole("button",{name:"复制角色"})).toHaveCount(0)
 await expect(main.getByLabel("device.standard.read",{exact:true})).toBeChecked()
 }else if(standard){
 if(id==="S01"){
 await expect(main).toContainText("暂无标准采集指标")
 await expect(page.getByText("设备台账",{exact:true})).toHaveCount(0)
 }
 else await expect(main.locator("[data-record-key]").first()).toBeVisible()
 const detail={S02:"pressure",S03:"frequency_2",S04:"count_2",S05:"voltage",S06:"frequency",S07:"temperature",S08:"frequency",S09:"count",S10:"humidity"}[id]
 if(detail){
 const row=main.locator("[data-record-key]").filter({has:page.getByText(detail,{exact:true})})
 await click(row,"详情")
 scope=page.getByRole("dialog",{name:"标准采集指标详情"})
 await expect(scope).toContainText(detail)
 if(id==="S08")await expect(scope.getByRole("button",{name:"查看可见引用"})).toHaveCount(0)
 if(id==="S09")await expect(scope.getByRole("button",{name:"删除标准"})).toHaveCount(0)
 if(id==="S10"){
 await expect(scope).toContainText("语义已锁定")
 await expect(scope.getByRole("button",{name:"编辑"})).toHaveCount(0)
 }
 }
 }else if(model){
 const row=main.locator("[data-record-key]").filter({hasText:code}).first()
 await click(row,"详情")
 scope=page.getByRole("dialog")
 await click(scope,"采集能力")
 await expect(scope).toContainText("维护采集能力")
 if(["M02","M03","M04","M05"].includes(id)){
 await expect(scope).toContainText("物理 32 路")
 await expect(scope).toContainText("CH17 ～ CH32")
 if(id==="M02"||id==="M04"){
 await page.screenshot({path:out+"/vw32.png",fullPage:true})
 await scope.getByLabel("核对接法").selectOption(id==="M02"?"1":"2")
 await expect(scope).toContainText(id==="M02"?"物理 16 路":"物理 8 路")
 }
 await scope.locator("summary").filter({hasText:/CH01|AI01/}).first().click()
 if(id==="M04")for(const key of ["VOLT","CUR","voltage","current"])await expect(scope).toContainText(key)
 if(id==="M05")await expect(scope).toContainText("offset")
 }
 }else{
 await page.getByLabel("关键词",{exact:true}).fill(code)
 const done=page.waitForResponse(r=>r.url().endsWith("items/list")&&r.request().postDataJSON().filter.keyword===code)
 await click(main,"查询")
 await done
 await click(page,"更多操作 "+code)
 const result=page.waitForResponse(r=>new URL(r.url()).pathname.endsWith("/acquisition/summary"))
 await click(page,"采集配置")
 const {summary}=await (await result).json()
 scope=page.locator(".acq-workspace")
 await expect(scope).toContainText(code)
 for(const [name,total] of [["物理位置",summary.physicalCount],["逻辑位置",summary.logicalCount],["总指标",summary.totalMetrics],["可见接线",summary.visibleConnections]]){
 const x=scope.locator('[data-count="'+name+'"] strong')
 if(total===undefined)await expect(x).toHaveCount(0)
 else await expect(x).toHaveText(String(total))
 }
 if(summary.physicalCount)await expect(scope.locator("[data-record-key]").first()).toBeVisible()
 const tab=id.startsWith("I")||["K02","K03"].includes(id)?"实际指标":id.startsWith("W")||["A05","A07","A13","K09"].includes(id)?"设备连接":id.startsWith("M")||id==="T07"?"型号对比":(["C03","C04","C07","T02","T06","A10","A11"].includes(id)?"配置历史":"")
 if(tab)await click(scope,tab)
 if(id==="W05"){
 // Connections with the same start time are ordered by UUID, not paste order.
 const items=scope.locator("[data-record-key]")
 const keys=()=>items.evaluateAll(nodes=>nodes.map(n=>n.getAttribute("data-record-key")))
 await expect(items).toHaveCount(20)
 const first=await keys()
 await click(scope,"下一页")
 await expect(items).toHaveCount(12)
 const all=[...first,...await keys()]
 const expected=read("after").wiring.map(w=>w.id)
 expect(all.sort()).toEqual(expected.sort())
 await click(scope,"配置历史")
 const event=scope.locator("li").filter({hasText:"验收样本补登 W05"}).filter({hasText:"YB-007"}).first()
 const verify=async n=>{
  const original=event.locator('[data-batch-row="'+(n+2)+'"]')
  await expect(original).toContainText("CH"+String(n).padStart(2,"0"))
  await expect(original).toContainText("YB-"+String(n).padStart(3,"0"))
 }
 // The sheet contained a header and an empty line before CH07.
 await verify(7)
 await verify(20)
 await page.screenshot({path:out+"/first-rows.png",fullPage:true})
 await click(event,"下一页")
 const second=scope.locator("li").filter({hasText:"验收样本补登 W05"}).filter({hasText:"YB-032"}).first()
 for(const n of [21,32]){
  const original=second.locator('[data-batch-row="'+(n+2)+'"]')
  await expect(original).toContainText("CH"+n)
  await expect(original).toContainText("YB-0"+n)
 }
 }
 if(["W12","W13","W14","A05"].includes(id)){
 await scope.getByLabel("查看方向").selectOption("IN")
 if(id!=="A05")await scope.getByLabel("包含历史接线").check()
 await expect(scope).toContainText(id==="A05"?"CH17":"CH07")
 await expect(scope).toContainText("CJ-001")
 if(id==="W12"){
 await expect(scope).toContainText("CJ-002")
 await expect(scope).toContainText("CH12")
 }
 const segments=scope.locator("summary").filter({hasText:/按时段查看指标/})
 await expect(segments).toHaveCount(id==="W12"?2:1)
 for(const row of await segments.all())await row.click()
 await expect(scope).toContainText("frequency")
 if(id==="W13"){
 await expect(scope).toContainText("按时段查看指标 · 3 段")
 await expect(scope).toContainText("temperature")
 await expect(scope).toContainText("resistance")
 }
 }
 }
 await page.waitForLoadState("networkidle")
 const text=await scope.innerText()
 if(!text||text.includes("请求失败")||responses.some(x=>x.status!==200||!x.id))throw Error("page evidence "+id)
 if(standard&&responses.some(x=>x.path.includes("/items/")))throw Error("unexpected ledger request")
 const privateText={A03:["设备连接","配置历史","YB-001"],A04:["YB-017"],A06:["YB-033","YB-017"],A09:["YB-017"],A10:["YB-033","故障换件"],K09:["YB-033","换件新名"]}
 for(const value of privateText[id]??[])if(text.includes(value))throw Error("restricted page "+id)
 const buttons=await scope.getByRole("button").allTextContents()
 await page.screenshot({path:out+"/reopened.png",fullPage:true})
 const restricted=[]
 const absent={S01:["空员"],A01:["平管","空员"],A14:["空员"],A16:["模拟","安全审","授权审"]}
 for(const name of absent[id]??[]){
 const other=await browser.newPage({locale:"zh-CN",baseURL:process.env.BASE_URL,ignoreHTTPSErrors:true,serviceWorkers:"block"})
 const seen=[]
 other.on("request",r=>{const path=new URL(r.url()).pathname;if(path.startsWith("/api/device/"))seen.push(path)})
 await other.goto("/")
 await other.getByLabel("用户名",{exact:true}).fill(fixture.users[name].username)
 await other.getByLabel("密码",{exact:true}).fill(process.env.ADMIN_PASSWORD)
 await other.getByLabel("密码",{exact:true}).press("Enter")
 await expect(other.getByRole("heading",{name:"工作台",exact:true})).toBeVisible()
 await other.waitForLoadState("networkidle")
 await expect(other.getByText("设备管理",{exact:true})).toHaveCount(0)
 await expect(other.getByText("标准采集指标",{exact:true})).toHaveCount(0)
 await other.goto("/extensions/device/standards")
 await expect(other.getByRole("main")).toContainText("403 · 无权访问此页面")
 await other.waitForLoadState("networkidle")
 if(seen.length)throw Error("unexpected device request after login")
 const screenshot="restricted-"+name+".png"
 await other.screenshot({path:out+"/"+screenshot,fullPage:true})
 restricted.push({name,seen,screenshot,direct:403})
 await other.close()
 }
 writeFileSync(out+"/page.json",JSON.stringify({id,code,actor:role??"超管",text,buttons,responses,restricted}))
 console.log(id,"reopened",title,code,"visible responses",responses.length)
}finally{await browser.close()}
