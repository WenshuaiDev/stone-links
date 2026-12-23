import { expect, type Page, type Browser, type BrowserContext } from '@playwright/test'
import { join } from 'node:path'
import { isolated, record } from '../isolated'

export const { db, password: adminPassword, origin } = isolated()
export const button = (page: Page, name: string) => page.getByRole('button', { name, exact: true })
export const field = (page: Page, name: string) => page.getByLabel(name, { exact: true })
export const heading = (page: Page, name: string) => page.getByRole('heading', { name, exact: true })
export const nav = (page: Page, name: string) => page.getByRole('navigation').getByRole('link', { name, exact: true })
export const grantField = (page: Page) => page.getByRole('textbox', { name: '一次性设密凭证', exact: true })
export async function navigate(page: Page, name: string) {
  if (!await nav(page, name).isVisible()) await button(page, '打开导航菜单').click()
  await nav(page, name).click()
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
  else await expect(page.getByText('凭证无效或已过期，请联系管理员重发').first()).toBeVisible()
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
  const reviewed = ['启用账号', '设为管理员', '降为普通用户'].includes(name)
  if (reviewed && name !== '启用账号') await field(page, '变更事由').fill('授权审核记录')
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
    "SELECT version, auth_version, EXISTS(SELECT 1 FROM grants g WHERE g.user_id=users.id AND g.kind='ADMIN' AND g.status='ACTIVE') AS platform_admin, status, password_hash IS NOT NULL AS ready FROM users WHERE username=$1",
    [username],
  )
  expect(result.rowCount).toBe(1)
  expect(result.rows[0].version).toBe(String(version))
  expect(result.rows[0].auth_version).toBe(String(authVersion))
  record('browser-versions', { actor: username, ...result.rows[0] })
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
    page.on('pageerror', () => { errors.push('uncaught') })
    // React catches render exceptions at route boundaries and logs them instead
    // of raising a pageerror. Keep the category only, never the console text.
    page.on('console', message => {
      if (message.type() !== 'error') return
      if (/TypeError|ReferenceError|Cannot read properties|undefined is not an object/.test(message.text())) errors.push('render')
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

