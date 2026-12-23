// Companion to acceptance.sh. The browser and API requests share each user's cookie jar.
import { readFileSync } from "node:fs"
import { createServer, connect } from "node:net"
import { randomUUID } from "node:crypto"
import assert from "node:assert/strict"
import { chromium, expect } from "@playwright/test"

const [phase, code] = process.argv.slice(2)
const password = readFileSync(0, "utf8").trim()
const action = "identity.audit.authorization.read"
const origin = "http://127.0.0.1:" + process.env.WEB_PORT
const loginName = "operator.li", alternate = "工程审计交接"
const audits = "/authorization/audits"
const history = audits + "?category=AUDIT_CATEGORY_AUTHORIZATION"
const security = audits + "?category=AUDIT_CATEGORY_SECURITY"

// Preserve the actual development origin even with another project on port 5173.
const proxy = createServer(socket => {
  const upstream = connect(5173, "127.0.0.1")
  upstream.on("error", () => socket.destroy())
  socket.on("error", () => upstream.destroy())
  socket.pipe(upstream).pipe(socket)
})
if (process.env.WEB_PORT !== "5173") proxy.listen(Number(process.env.WEB_PORT), "127.0.0.1")
const browser = await chromium.launch()
async function client(username) {
  const context = await browser.newContext({ baseURL: origin })
  let csrf
  async function call(path, data, expected = 200, method = data ? "POST" : "GET") {
    const headers = { Accept: "application/protojson" }
    if (data) {
      Object.assign(headers, { "Content-Type": headers.Accept, Origin: origin,
        "X-Client-Request-Id": randomUUID(), "X-Stone-Client": "web" })
      if (csrf) headers["X-CSRF-Token"] = csrf
    }
    const r = await context.request.fetch("/api/v1"+path, { method, data, headers })
    console.log(username || "public", method, path.split("?")[0], r.status(), r.headers()["x-request-id"] ?? "")
    assert.equal(r.status(), expected, method+" "+path+" got "+r.status())
    return r.headers()["content-type"]?.includes("json") ? r.json() : {}
  }
  const session = username && (await call("/auth/login", { username, password })).session
  if (session) csrf = session.csrfToken
  return { context, call, session }
}

async function change(c, operation, resource, id, payload, verify) {
  const name = operation.charAt(0).toLowerCase() + operation.slice(1)
  const input = { operation: "CHANGE_OPERATION_" + operation.replace(/([a-z])([A-Z])/g,"$1_$2").toUpperCase(),
    [name]: id ? { id, change: payload } : payload }
  const { preview } = await c.call("/authorization/preview", input)
  if (verify) verify(preview)
  return c.call(resource, { ...payload, previewToken: preview.previewToken }, 200, operation === "SetRolePermissions" ? "PUT" : "POST")
}

async function experiment() {
  const ops = await client("ops.first")
  if (phase === "setup") {
    const { grant } = await ops.call("/users", { username: loginName, displayName: "李工" })
    await (await client()).call("/auth/set-password", { token: grant.token, newPassword: password })
    const { role } = await ops.call("/roles", { name: alternate })
    await change(ops, "SetRolePermissions", "/roles/"+role.id+"/permissions", role.id,
      { expectedVersion: role.version, permissionCodes: [action], reason: "已有自定义角色" })
    return
  }
  const li = await client(loginName)
  assert(!li.session.permissions.includes(action))
  await li.call(history, undefined, 403)
  if (phase !== "grants") {
    assert(["retired","reinstalled"].includes(phase))
    console.log(phase,"old assignment unavailable")
    return
  }
  assert(li.session.permissions.every(p => p.startsWith("identity.self.")))
  const roles = []
  for (let page=1; ; page++) {
    const list = await ops.call("/roles?page="+page+"&pageSize=100")
    roles.push(...list.roles)
    if (roles.length >= Number(list.total)) break
    assert(list.roles.length)
  }
  const chosen = roles.find(r => r.code===code)
  const backup = roles.find(r => r.name===alternate)
  assert(chosen && backup)
  const detail = (await ops.call("/roles/"+chosen.id)).role
  assert.equal(detail.name,chosen.name)
  assert.deepEqual((await ops.call("/roles/"+chosen.id+"/permissions")).permissions.map(p=>p.code),[action])
  const subject = { kind: "SUBJECT_KIND_USER", issuer: "identity", id: li.session.user.id }
  const grant = role => change(ops, "CreateGrant", "/grants", "",
    { subject, draft: { roleId: role.id, expectedRoleVersion: role.version, scopes: [] }, reason: "审计交接" })
  const page = await ops.context.newPage()
  page.setDefaultTimeout(12000)
  const button = name => page.getByRole("button", {name,exact:true})
  await page.goto("/system/roles")
  await expect(page.getByText(chosen.name,{exact:true}).first()).toBeVisible()
  await page.goto("/system/roles/"+chosen.id)
  await expect(page.getByRole("heading",{name:"角色详情"})).toBeVisible()
  await expect(page.getByRole("heading",{name:chosen.name})).toBeVisible()
  await page.goto("/system/grants/new")
  await page.getByRole("checkbox",{name:/operator\.li/}).check()
  await button("下一步，选择角色").click()
  const search=page.getByRole("searchbox",{name:"搜索角色"})
  await search.fill(chosen.name)
  await search.press("Enter")
  await page.getByRole("radio",{name:chosen.name,exact:true}).check()
  await button("下一步，配置范围").click()
  await page.getByLabel("变更事由").fill("交付查阅权限")
  await button("下一步，核对授权").click()
  await button("预览影响").click()
  await page.getByRole("checkbox",{name:"已核对变更范围和影响"}).check()
  await button("确认提交").click()
  await expect(page.getByRole("heading",{name:"授权详情", exact:true})).toBeVisible()
  const first = (await ops.call("/grants/"+new URL(page.url()).pathname.split("/").at(-1))).grant
  assert.equal(first.role.id, chosen.id)
  const list = await li.call(history)
  const auditID = list.events[0].id
  assert.equal((await li.call(audits+"/"+auditID)).event.id,auditID)
  await page.goto("/system/users")
  await page.getByRole("combobox",{name:"角色",exact:true}).selectOption(chosen.id)
  await expect(page.getByText("李工",{exact:false}).first()).toBeVisible()
  const filtered=await ops.call("/users?roleId="+chosen.id)
  assert.deepEqual(filtered.users.map(row=>row.id),[subject.id])
  await li.call(security, undefined, 403)
  const privateID=(await ops.call(security)).events[0].id
  await li.call(audits+"/"+privateID,undefined,404)
  await li.call("/roles", { name:"越权" },403)
  await li.call("/roles", { name:"伪造", platformAdmin:true },400)
  await li.call("/users/"+ops.session.user.id+"/reset-password",{expectedVersion:ops.session.user.version},403)
  await li.call("/authorization/preview",{operation:"CHANGE_OPERATION_DISABLE_ROLE",
    disableRole:{id:backup.id,change:{expectedVersion:backup.version,reason:"越权预览"}}},403)
  await li.call("/devices",undefined,404)
  const reader=await li.context.newPage()
  await reader.goto("/system/audits")
  await expect(reader.getByRole("heading",{name:"权限审计"})).toBeVisible()
  await reader.goto("/system/roles")
  await expect(reader.getByRole("heading",{name:/403/})).toBeVisible()
  // Intercept only the local UI response. Submitting forged controls must still fail.
  await reader.route("**/api/v1/auth/me*",async route=>{
    const response = await route.fetch()
    const body = await response.json()
    body.session.permissions.push("identity.role.create","identity.role.read")
    await route.fulfill({response,body:JSON.stringify(body),contentType:"application/protojson"})
  })
  await reader.goto("/system/roles/new")
  console.log("forged permission sheet", await reader.locator("h1").first().innerText({timeout:10000}))
  await reader.getByRole("button",{name:"新增角色",exact:true}).click({timeout:8000})
  await reader.getByLabel("角色名称").fill("伪造菜单")
  const denied=reader.waitForResponse(r=>r.url().endsWith("/api/v1/roles")&&r.request().method()==="POST")
  await reader.getByRole("button",{name:"保存角色"}).click()
  assert.equal((await denied).status(),403)
  await reader.close()
  const second = (await grant(backup)).grant
  const revoke = (g,verify) => change(ops,"RevokeGrant","/grants/"+g.id+"/revoke",g.id,
    {expectedVersion:g.version,reason:"交接完成"},verify)
  await revoke(first,p=>{
    assert(p.warnings.some(x=>x.includes(second.id)))
    assert.equal(p.effectiveRemoved.length,0)
  })
  await li.call(history)
  await revoke(second,p=>assert.deepEqual(p.effectiveRemoved,[action]))
  await li.call(history,undefined,403)
  await li.call(audits+"/"+auditID,undefined,403)
  await grant(chosen)
  await li.call(history)
  console.log("PASS role list, detail, wizard, user filter, same SID, denials, remaining source, last revocation")
}

try { await experiment() } finally {
  await browser.close()
  proxy.close()
}

