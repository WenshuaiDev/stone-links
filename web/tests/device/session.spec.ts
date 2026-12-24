import { test, expect, chromium, type Page } from '@playwright/test'
import { adminPassword, asAdmin, button, device, field, heading, login, operation, origin } from '../e2e/ui'
import { isolated, record } from '../isolated'
import { enter, dialog, path, prefix, row, rows, search } from './controls'

const { db } = isolated()
test.afterAll(async () => { await db.end() })
async function changeAccount(page: Page) {
  await button(page, '退出登录').click()
  await expect(heading(page, '登录工作台')).toBeVisible()
  await login(page, 'devgroups', adminPassword)
}
async function groupsOnly(page: Page) {
  await page.bringToFront()
  await expect(heading(page, '设备分组')).toBeVisible()
  await expect(page.getByText('CJ-001', { exact: true })).toHaveCount(0)
  await expect(button(page, '登记设备')).toHaveCount(0)
  await expect(dialog(page)).toHaveCount(0)
}

test('W04 · 迟到的详情响应不能回填另一身份', async ({ page }) => {
  await enter(page)
  const other = await page.context().newPage()
  await other.goto('/')
  await page.bringToFront()
  let held = false
  let release!: () => void
  const gate = new Promise<void>(ok => { release = ok })
  await page.route('**' + prefix + 'items/detail?**', async route => {
    const response = await route.fetch()
    held = response.ok()
    await gate
    await route.fulfill({ response }).catch(() => undefined)
  })
  await field(page, '选择 CJ-001').check()
  await row(page, 'CJ-001').getByRole('button', { name: '详情' }).click()
  await expect.poll(() => held).toBe(true)
  await changeAccount(other)
  release()
  await page.bringToFront()
  if (!page.url().includes(path)) await page.goto(path)
  await groupsOnly(page)
  await other.close()
})

test('W04 · 原生后退、页面缓存恢复与强退', async ({ browser, browserName }) => {
  const engine = browserName === 'chromium' ? await chromium.launch({ ignoreDefaultArgs: ['--disable-back-forward-cache'] }) : browser
  try {
    const context = await engine.newContext({ baseURL: origin, ignoreHTTPSErrors: true, locale: 'zh-CN', viewport: { width: 1440, height: 900 } })
    const page = await context.newPage()
    await page.addInitScript(() => window.addEventListener('pageshow', e => {
      document.documentElement.dataset.persisted = String(e.persisted)
    }))
    await enter(page, 'devread')
    await expect(row(page, 'CJ-001')).toBeVisible()
    await page.goto('/account')
    await page.goBack({ waitUntil: 'commit' })
    await expect(row(page, 'CJ-001')).toBeVisible()
    const persisted = await page.evaluate(() => document.documentElement.dataset.persisted === 'true')
    const reasons = await page.evaluate(() => {
      type Visit = PerformanceEntry & { notRestoredReasons?: { reasons?: { reason: string }[] } }
      return (performance.getEntriesByType('navigation')[0] as Visit)?.notRestoredReasons?.reasons?.map(v => v.reason).join(',')
    })
    record('device-cache', { engine: browserName, persisted, restored: true, reasons })
    const second = await page.context().newPage()
    await second.goto(path)
    await expect(row(second, 'CJ-001')).toBeVisible()
    await page.goto('/mark.svg')
    const admin = await device(browser)
    const user = await db.query("select id from users where username='devread'")
    await asAdmin(admin)
    await admin.goto('/system/users/' + user.rows[0].id)
    await operation(admin, '强退全部设备', 'devread')
    await page.goBack({ waitUntil: 'commit' })
    await expect(heading(page, '登录工作台')).toBeVisible()
    await expect(rows(page)).toHaveCount(0)
    await second.bringToFront()
    await second.evaluate(() => window.dispatchEvent(new Event('focus')))
    await expect(heading(second, '登录工作台')).toBeVisible()
    await expect(rows(second)).toHaveCount(0)
    await login(second, 'devgroups', adminPassword)
    await page.goto(path)
    await groupsOnly(page)
    await page.evaluate(() => {
      window.dispatchEvent(new PageTransitionEvent('pagehide', { persisted: true }))
      window.dispatchEvent(new PageTransitionEvent('pageshow', { persisted: true }))
    })
    await groupsOnly(page)
    await admin.close()
    await second.close()
    await context.close()
  } finally {
    if (engine !== browser) await engine.close()
  }
})

test('W08 · 离线时确认，恢复后不能重用旧预检', async ({ page }) => {
  await enter(page)
  let writes = 0
  page.on('request', r => { if (r.url().endsWith(prefix + 'items/register')) writes++ })
  await button(page, '登记设备').click()
  await field(page, '设备名称').fill('禁止离线补发')
  await field(page, '设备类型').selectOption({ label: '计' })
  await field(page, '设备编码').fill('NO-REPLAY')
  await button(page, '预检资料').click()
  await expect(button(page, '确认保存')).toBeEnabled()
  await page.context().setOffline(true)
  await button(page, '确认保存').click()
  await expect(heading(page, '暂时无法确认登录状态')).toBeVisible()
  await page.context().setOffline(false)
  await button(page, '重新查询').click()
  await expect(heading(page, '设备台账')).toBeVisible()
  await expect(dialog(page)).toHaveCount(0)
  await page.reload()
  await search(page, 'NO-REPLAY')
  await expect(rows(page)).toHaveCount(0)
  expect(writes).toBe(0)
})

test('W08 · 写入后断网，仅用操作号找回回执，无重发', async ({ page }) => {
  await enter(page)
  let writes = 0
  let id = ''
  let committed = false
  await page.route('**' + prefix + 'items/register', async route => {
    writes++
    id = route.request().postDataJSON().operationId
    committed = (await route.fetch()).ok()
    await route.abort('failed')
  })
  await button(page, '登记设备').click()
  await field(page, '设备名称').fill('离线核对')
  await field(page, '设备类型').selectOption({ label: '应变计' })
  await field(page, '设备编码').fill('OFFLINE')
  await button(page, '预检资料').click()
  await button(page, '确认保存').click()
  await expect(dialog(page)).toContainText('结果待核对')
  expect(committed).toBe(true)
  await expect(dialog(page)).toContainText(id)
  await expect(button(page, '确认保存')).toHaveCount(0)
  await page.context().setOffline(true)
  await page.context().setOffline(false)
  await page.reload()
  await button(page, '操作核对').click()
  await expect(dialog(page).getByRole('combobox', { name: '操作类型' })).toHaveValue('item')
  await field(page, '业务操作编号').fill(id)
  await button(page, '查询办理结果').click()
  await expect(dialog(page)).toContainText('已完成')
  expect(writes).toBe(1)
})

test('W07过期 · 8 秒空闲会话持续被动查询，不得续期', async ({ page }) => {
  page.on('response', response => {
    const pathname = new URL(response.url()).pathname
    if (pathname.startsWith(prefix) || pathname.endsWith('/auth/me')) record('device-idle-requests', {
      pathname, status: response.status(), passive: response.request().headers()['x-session-refresh'] === 'passive',
    })
  })
  await enter(page)
  await search(page, 'CJ-001')
  await field(page, '选择 CJ-001').check()
  await button(page, '导出已选').click()
  await button(page, '预检导出').click()
  await button(page, '确认导出 1 台').click()
  await expect(heading(page, '导出任务 · 可下载')).toBeVisible()
  const start = performance.now()
  let rounds = 0
  let expired = false
  while (performance.now() - start < 14500 && !expired) {
    await new Promise(resolve => setTimeout(resolve, 900))
    const action = page.waitForResponse(r => r.url().includes(prefix + 'export/status'))
    await button(page, '刷新状态').click()
    const response = await action
    expect(response.request().headers()['x-session-refresh']).toBe('passive')
    expired = response.status() === 401
    if (!expired) expect(response.status()).toBe(200)
    rounds++
  }
  const elapsed = Math.round(performance.now() - start)
  record('device-idle', { elapsed, rounds, expired })
  expect(expired).toBe(true)
  expect(rounds).toBeGreaterThan(3)
  await expect(heading(page, '登录工作台')).toBeVisible()
  await expect(dialog(page)).toHaveCount(0)
})

