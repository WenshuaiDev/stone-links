import { expect, type Page, type Browser, type BrowserContext } from '@playwright/test'
import { join } from 'node:path'
import { isolated, record } from '../isolated'

export const { db, password: adminPassword, origin } = isolated()
export const button = (page: Page, name: string) => page.getByRole('button', { name, exact: true })
export const field = (page: Page, name: string) => page.getByLabel(name, { exact: true })
export const heading = (page: Page, name: string) => page.getByRole('heading', { name, exact: true })
// Include collapsed links when checking that unauthorized entries are absent.
export const nav = (page: Page, name: string) => page.getByRole('navigation', { name: '主导航' })
  .locator('a[title="' + name + '"]')
export const grantField = (page: Page) => page.getByRole('textbox', { name: '一次性设密凭证', exact: true })
export async function navigate(page: Page, name: string, keyboard = false) {
  const parent = [
    ['设备管理', '设备台账', '设备分组', '设备类型', '标准采集指标', '设备型号'],
    ['用户与角色', '用户管理', '角色管理', '新增角色'],
    ['权限管理', '授权管理', '新增授权', '权限检查', '权限审计'],
  ].find(([, ...items]) => items.includes(name))?.[0]
  const drawer = await page.evaluate(() => matchMedia('(max-width: 991.98px)').matches)
  await expect(page.locator('.workspace')).toHaveAttribute('data-navigation', drawer ? 'drawer' : 'desktop')
  if (drawer && !await page.getByRole('dialog', { name: '导航菜单' }).isVisible()) {
    const menu = button(page, '打开导航菜单')
    if (keyboard) await menu.press('Enter')
    else await menu.click()
  }
  const link = nav(page, name)
  if (parent && !await link.isVisible()) {
    const toggle = button(page, parent)
    if (keyboard) await toggle.press('Enter')
    else await toggle.click()
  }
  await expect(link).toBeVisible()
  if (keyboard) await link.press('Enter')
  else await link.click()
}

export const row = (page: Page, username: string) => page.getByRole('row').or(
  page.getByRole('list', { name: '用户列表', exact: true }).getByRole('listitem'),
).filter({ has: page.getByRole('link', { name: username, exact: true }) })

export async function device(browser: Browser) {
  const page = await browser.newPage({ baseURL: origin, ignoreHTTPSErrors: true, locale: 'zh-CN', viewport: { width: 1440, height: 900 } })
  return page
}

export async function login(page: Page, username: string, password: string, success = true) {
  await field(page, '用户名').fill(username)
  await field(page, '密码').fill(password)
  const response = page.waitForResponse(r => r.url().endsWith('/api/v1/auth/login'))
  await field(page, '密码').press('Enter')
  expect((await response).status()).toBe(success ? 200 : 401)
  if (success) {
    await expect(button(page, '退出登录')).toBeVisible()
  } else {
    await expect(page.getByText('用户名或密码不正确', { exact: true })).toBeVisible()
  }
}

export async function asAdmin(page: Page, path = '/login') {
  await page.goto(path)
  await login(page, 'admin', adminPassword)
}

export async function search(page: Page, keyword: string) {
  await field(page, '关键词').fill(keyword)
  const response = page.waitForResponse(r => new URL(r.url()).pathname === '/api/v1/users'
    && (new URL(r.url()).searchParams.get('keyword') || '') === keyword)
  await button(page, '查询').click()
  await response
}

export async function createUser(page: Page, username: string, name: string) {
  await button(page, '新增用户').click()
  await field(page, '用户名').fill(username)
  await field(page, '姓名').fill(name)
  await button(page, '创建用户').click()
  return grantField(page).inputValue()
}

export async function setPassword(page: Page, token: string, password: string, success = true) {
  if (await page.getByRole('link', { name: '凭证设密' }).isVisible()) {
    await page.getByRole('link', { name: '凭证设密' }).click()
  } else if (new URL(page.url()).pathname !== '/set-password') {
    await page.goto('/set-password')
  }
  await field(page, '设密凭证').fill(token)
  await field(page, '新密码').fill(password)
  await field(page, '确认新密码').fill(password)
  const response = page.waitForResponse(r => r.url().endsWith('/api/v1/auth/set-password'))
  await button(page, '设置密码').click()
  expect((await response).status()).toBe(success ? 200 : 400)
  if (success) await expect(heading(page, '登录工作台')).toBeVisible()
  else await expect(page.getByText('凭证无效或已过期，请联系账号维护人员重发').first()).toBeVisible()
}

export async function submitReview(page: Page) {
  const dialog = page.getByRole('dialog', { name: '确认变更影响' })
  await expect(dialog).toBeVisible()
  await expect(button(page, '确认提交')).toBeDisabled()
  await dialog.getByRole('checkbox', { name: '已核对变更范围和影响' }).check()
  await button(page, '确认提交').click()
}

export async function review(page: Page) {
  await button(page, '预览影响').click()
  await submitReview(page)
}

export async function operation(page: Page, name: string, expectedUsername: string, cancel = true) {
  const action = async () => {
    await button(page, '账号操作').click()
    await button(page, name).click()
    const confirm = page.getByRole('dialog', { name })
    await expect(confirm).toContainText('@' + expectedUsername)
  }
  if (cancel) {
    let writes = 0
    const observe = (req: import('@playwright/test').Request) => { if (req.method() !== 'GET') writes++ }
    page.on('request', observe)
    await action()
    await button(page, '取消').click()
    await expect(page.getByRole('dialog')).toHaveCount(0)
    page.off('request', observe)
    expect(writes).toBe(0)
  }
  await action()
  const reviewed = name === '启用账号'
  const done = page.waitForResponse(r => !r.url().endsWith('/authorization/preview')
    && ['POST', 'PUT', 'PATCH'].includes(r.request().method()))
  if (reviewed) await review(page)
  else await button(page, '确认' + name).click()
  const result = await done
  expect(result.status()).toBe(200)
  if (name === '重置密码' || name === '重发设密凭证') {
    await expect(grantField(page)).toBeVisible()
  } else await expect(page.getByRole('dialog')).toHaveCount(0)
}

export async function state(username: string, version: number, authVersion: number) {
  const result = await db.query(
    "SELECT version, auth_version, (SELECT count(*) FROM grants g WHERE g.user_id=users.id AND g.status='ACTIVE') AS role_bindings, status, password_hash IS NOT NULL AS ready FROM users WHERE username=$1",
    [username],
  )
  expect(result.rowCount).toBe(1)
  expect(Number(result.rows[0].role_bindings)).toBeGreaterThan(0)
  expect(result.rows[0].version).toBe(String(version))
  expect(result.rows[0].auth_version).toBe(String(authVersion))
  record('browser-versions', { actor: username, ...result.rows[0] })
}

// The heading renders before the grant, its effective sources and its audit.
// Verify the committed data before navigating away from the administrator view.
export async function checkGrantDetail(page: Page, state?: '已暂停' | '生效中' | '已撤销') {
  await expect(heading(page, '授权详情')).toBeVisible()
  if (state) await expect(page.getByText(state, { exact: true })).toBeVisible()
  await expect(page.getByRole('region', { name: '其他有效来源' })).toContainText('核对时刻')
  await expect(page.getByRole('region', { name: '审计事件' }).locator('[data-record-key]').first()).toBeVisible()
}

// Ordinary signup, role configuration and binding use the published UI. The
// test explicitly names the requested actions, not a privileged role.
export async function assignRole(page: Page, username: string, name: string, codes: string[]) {
  await page.goto('/system/roles')
  await button(page, '新增角色').click()
  await page.getByRole('dialog').getByLabel('角色名称', { exact: true }).fill(name)
  await button(page, '保存角色').click()
  await expect(heading(page, '角色详情')).toBeVisible()
  for (const code of codes) await page.getByRole('checkbox', { name: code, exact: true }).check()
  await field(page, '变更事由').fill('核验最小操作集')
  await review(page)
  await expect(page.getByText('功能权限已更新', { exact: true })).toBeVisible()
  for (const code of codes) await expect(page.getByRole('checkbox', { name: code, exact: true })).toBeChecked()
  await page.goto('/system/grants/new')
  const user = page.getByRole('searchbox', { name: '搜索主体' })
  await user.fill(username)
  await user.press('Enter')
  await page.getByRole('checkbox', { name: new RegExp(username) }).check()
  await button(page, '下一步，选择角色').click()
  const role = page.getByRole('searchbox', { name: '搜索角色' })
  await role.fill(name)
  await role.press('Enter')
  await page.getByRole('radio', { name, exact: true }).check()
  await button(page, '下一步，配置范围').click()
  for (const code of codes) {
    const group = page.getByRole('group', { name: code, exact: true })
    await expect(group).toBeVisible()
    if (code === 'identity.user.read' || code === 'identity.user.revoke_sessions') {
      await group.getByRole('combobox', { name: '条件 1' }).selectOption('identity.user.all')
    } else await expect(group.getByRole('checkbox')).toHaveCount(0)
  }
  await field(page, '变更事由').fill('核验多角色绑定')
  await button(page, '下一步，核对授权').click()
  await review(page)
  await checkGrantDetail(page)
  return new URL(page.url()).pathname
}

// Seed a large browser dataset from an actual initial role assignment,
// independently of role names and the number of configured defaults.
export async function initialBindings(page: Page, username: string, ids: string[]) {
  const session = await page.request.get('/api/v1/auth/me', { headers: { Accept: 'application/protojson' } })
  const signup = await page.request.post('/api/v1/users', {
    headers: {
      Origin: origin, 'X-Client-Request-Id': crypto.randomUUID(), 'X-CSRF-Token': (await session.json()).session.csrfToken,
      Accept: 'application/protojson', 'Content-Type': 'application/protojson',
    }, data: { username, displayName: '开户样本' },
  })
  expect(signup.status()).toBe(200)
  const source = (await signup.json()).user.id
  const result = await db.query(`INSERT INTO grants(subject_kind,issuer,subject_id,user_id,role_id,accepted_role_version,status,remark)
    SELECT 'USER','identity',uid::text,uid,g.role_id,g.accepted_role_version,'ACTIVE','批量验收数据'
    FROM unnest($1::uuid[]) uid CROSS JOIN grants g WHERE g.user_id=$2`, [ids, source])
  expect(result.rowCount).toBeGreaterThanOrEqual(ids.length)
}

export async function invalidated(page: Page) {
  if (await heading(page, '登录工作台').isVisible()) {
    expect(await read(page, '/auth/me')).toBe(401)
    return
  }
  await nav(page, '个人账号').click()
  const check = page.waitForResponse(response => response.url().endsWith('/auth/me'))
  await button(page, '刷新资料').click()
  expect((await check).status()).toBe(401)
  await expect(heading(page, '登录工作台')).toBeVisible()
}
export async function noSession(context: BrowserContext) {
  expect((await context.cookies()).some(cookie => cookie.name === '__Host-admin_sid')).toBe(false)
}
export async function read(page: Page, path: string) {
  const res = await page.request.get('/api/v1' + path, { headers: { Accept: 'application/protojson' } })
  return res.status()
}

export async function screenshot(page: Page, name: string) {
  if (!process.env.EVIDENCE_DIR) return
  // Only blank forms, fictional users without contact data, or masked regions.
  await page.screenshot({
    path: join(process.env.EVIDENCE_DIR, name + '.png'),
    mask: [page.locator('input:not(:placeholder-shown)'), page.locator('dd'), page.getByRole('dialog')],
    maskColor: '#d7e6e4',
  })
}

export function monitor(pages: Page[], browser: Browser) {
  const errors: string[] = []
  const samples: { id: string; operation?: string; status: number; endpoint: string; actor: string }[] = []
  for (const [index, page] of pages.entries()) {
    const observedError = (kind: 'uncaught' | 'render', text: string) => {
      errors.push(kind)
      const category = ['access control checks', 'Load failed', 'AbortError', 'ReferenceError', 'Cannot read properties',
        'undefined is not an object', 'not a function', 'TypeError'].find(label => text.includes(label))
      record('browser-errors', { tab: index, kind, category: category ?? 'other' })
    }
    page.on('pageerror', error => observedError('uncaught', error.message))
    // React catches render exceptions at route boundaries and logs them instead
    // of raising a pageerror. Keep the category only, never the console text.
    page.on('console', message => {
      if (message.type() !== 'error') return
      if (/TypeError|ReferenceError|Cannot read properties|undefined is not an object/.test(message.text())) observedError('render', message.text())
      if (/Content Security Policy|Content-Security-Policy/i.test(message.text())) record('browser-csp', { tab: index, inline: /inline/i.test(message.text()), eval: /eval/i.test(message.text()) })
    })
    page.on('response', res => {
      const url = new URL(res.url())
      if (!url.pathname.startsWith('/api/v1/')) return
      const item = {
        actor: 'D' + index, id: res.headers()['x-request-id'] ?? '', operation: res.request().headers()['x-client-request-id'],
        status: res.status(), endpoint: url.pathname,
      }
      samples.push(item)
      record('browser-' + browser.browserType().name(), { ...item, browser: browser.version() })
    })
  }
  return { samples, errors }
}

