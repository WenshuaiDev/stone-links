import { randomUUID } from 'node:crypto'
import { expect, test, type Page, type Route } from '@playwright/test'
import { randomText, record } from '../isolated'
import { asAdmin, button, device, field, heading, monitor, nav, row } from './ui'
const loginURL = '**/api/v1/auth/login'
const listURL = /\/api\/v1\/users(?:\?.*)?$/
const statuses = [
  [403, 'FORBIDDEN', '没有执行此操作的权限'],
  [409, 'VERSION_CONFLICT', '资料已被修改'],
  [429, 'RATE_LIMITED', '7 秒后再试'],
  [503, 'DEPENDENCY_UNAVAILABLE', '服务暂时不可用'],
] as const

async function inject(page: Page, login: boolean, fault: (route: Route) => Promise<void>) {
  let attempts = 0
  const capture = async (route: Route) => {
    attempts++
    await fault(route)
  }
  const path = login ? loginURL : listURL
  await page.route(path, capture)
  if (login) {
    await field(page, '用户名').fill('sample')
    await field(page, '密码').fill(randomText())
    await button(page, '登录').click()
  } else await button(page, '刷新').click()
  await expect.poll(() => attempts).toBe(1)
  await expect(page.getByRole('alert').first()).toBeVisible({ timeout: 15_000 })
  await page.unroute(path, capture)
  expect(attempts).toBe(1)
}

function reply(code: number, reason: string, requestId: string) {
  return async (route: Route) => {
    await route.fulfill({
      status: code, contentType: 'application/protojson',
      headers: { 'X-Request-Id': requestId, 'Retry-After': '7' },
      body: JSON.stringify({ code, requestId, message: 'Controlled', reason: 'ERROR_REASON_' + reason, violations: [] }),
    })
  }
}

test('W01 · 外站、协议相对和多重编码返回地址', async ({ browser }) => {
  const page = await device(browser)
  for (const path of ['https://elsewhere.test', '//elsewhere.test', '/%252Felsewhere.test']) {
    await asAdmin(page, '/login?returnTo=' + encodeURIComponent(path))
    await expect(heading(page, '工作台')).toBeVisible()
    expect(page.url()).toBe('https://web/')
    await button(page, '退出登录').click()
    await expect(heading(page, '登录工作台')).toBeVisible()
  }
  await page.close()
})

test('W09 · 登录和已认证页面的协议错误、超时、离线、网关及恢复', async ({ browser }) => {
  const page = await device(browser)
  const { errors } = monitor([page], browser)
  const initID = randomUUID()
  await page.route('**/api/v1/auth/me', reply(503, 'DEPENDENCY_UNAVAILABLE', initID), { times: 1 })
  await page.goto('/login')
  await expect(page.getByText('暂时无法确认登录状态')).toBeVisible()
  await expect(page.getByText('请求编号 ' + initID)).toBeVisible()
  await button(page, '重新查询').click()
  await expect(heading(page, '登录工作台')).toBeVisible()
  for (const login of [true, false]) {
    if (!login) {
      await asAdmin(page, '/system/users')
      await expect(row(page, 'admin')).toBeVisible()
    }
    for (const [code, reason, title] of statuses) {
      await test.step((login ? '登录 ' : '用户列表 ') + String(code), async () => {
        const id = randomUUID()
        await inject(page, login, reply(code, reason, id))
        await expect(page.getByRole('alert').first()).toContainText(title)
        await expect(page.getByRole('alert').first()).toContainText(id)
        if (!login) await expect(nav(page, '用户管理')).toBeVisible()
        record('browser-errors', { requestId: id, code, reason, login })
      })
    }
    for (const mode of ['offline', 'html', 'timeout']) {
      await test.step((login ? '登录 ' : '用户列表 ') + mode, async () => {
        await page.reload()
        if (login) await expect(heading(page, '登录工作台')).toBeVisible()
        else await expect(row(page, 'admin')).toBeVisible()
        await inject(page, login, async route => {
          if (mode === 'html') return route.fulfill({ status: 502, contentType: 'text/html', body: '<html>gateway</html>' })
          if (mode === 'timeout') await new Promise(resolve => setTimeout(resolve, 10_500))
          await route.abort('internetdisconnected').catch(() => {})
        })
        await expect(page.getByRole('alert').first()).toContainText(login ? '结果待核对' : '未收到有效响应')
        if (login) await expect(page.getByRole('alert').first()).toContainText('操作编号')
        else {
          await button(page, '重新查询').click()
          await expect(page.getByRole('alert')).toHaveCount(0)
          await expect(row(page, 'admin')).toBeVisible()
        }
      })
    }
    if (login) {
      await page.reload()
      await inject(page, true, reply(401, 'INVALID_CREDENTIALS', randomUUID()))
      await expect(heading(page, '登录工作台')).toBeVisible()
      await expect(page.getByText('用户名或密码不正确')).toBeVisible()
    } else {
      await page.route(listURL, reply(401, 'SESSION_INVALID', randomUUID()), { times: 1 })
      await button(page, '刷新').click()
      await expect(heading(page, '登录工作台')).toBeVisible()
      await expect(page.locator('table, [data-record-key], [data-list-mode]')).toHaveCount(0)
    }
  }
  expect(errors).toHaveLength(0)
  await page.close()
})

