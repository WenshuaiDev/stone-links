import { expect, test, type Page } from '@playwright/test'
import { randomText, record } from '../isolated'
import {
  adminPassword, button, createUser, db, device, field, grantField, heading, invalidated,
  login, monitor, nav, noSession, operation, read, row, screenshot, search, setPassword, state,
} from './ui'

test.afterAll(() => db.end())

async function verifyPrivateStorage(page: Page, secrets: string[]) {
  const safe = await page.evaluate(async markers => {
    const me = await fetch('/api/v1/auth/me', { headers: { Accept: 'application/protojson' } })
    if (me.ok) markers.push((await me.json()).session.csrfToken)
    const stores = JSON.stringify([sessionStorage, localStorage, history.state, location.href, document.cookie])
    return markers.every(value => !stores.includes(value))
  }, secrets)
  expect(safe).toBe(true)
}

test('F03 · 从唯一管理员到普通用户全生命周期', async ({ browser }) => {
  const a = await device(browser), u = await device(browser), other = await device(browser)
  const { samples, errors } = monitor([a, u, other], browser)
  const engine = browser.browserType().name()
  record('engines', { browser: engine, version: browser.version() })
  const first = randomText(), replacement = randomText(), final = randomText()
  const username = 'member.flow'
  let token: string
  await test.step('A04 A09 W01 W12 · 受保护地址登录返回，刷新后只有首位管理员', async () => {
    await a.goto('/system/users')
    await expect(heading(a, '登录工作台')).toBeVisible()
    await a.reload()
    await expect(heading(a, '登录工作台')).toBeVisible()
    await screenshot(a, engine + '-login')
    await login(a, 'admin', adminPassword)
    await expect(heading(a, '用户管理')).toBeVisible()
    await a.reload()
    await expect(a.getByRole('row')).toHaveCount(2)
    await expect(row(a, 'admin')).toBeVisible()
    const sid = (await a.context().cookies()).find(c => c.name === '__Host-admin_sid')
    expect(!!sid && sid.secure && sid.httpOnly && sid.sameSite === 'Lax' && sid.path === '/').toBe(true)
    expect(await a.evaluate(() => !document.cookie.includes('admin_sid'))).toBe(true)
    await screenshot(a, engine + '-users')
  })

  await test.step('U01 U03 U05 W03 · 创建普通用户，核对一次性凭证和未设密状态', async () => {
    token = await createUser(a, username, '白')
    expect(token.length).toBe(43)
    await verifyPrivateStorage(a, [token, adminPassword])
    await state(username, 1, 1)
    await button(a, '关闭凭证').click()
    await expect(grantField(a)).toHaveCount(0)
    await expect(row(a, username)).toContainText('待设密')
    await u.goto('/login')
    await login(u, username, first, false)
  })

  await test.step('W04 U03 · 本人设密，不自动登录，重放无效', async () => {
    await setPassword(u, token, first)
    await state(username, 2, 2)
    await noSession(u.context())
    await u.goBack()
    await u.reload()
    expect(await u.evaluate(value => !document.documentElement.outerHTML.includes(value)
      && !Array.from(document.querySelectorAll('input')).some(i => i.value === value)
      && !JSON.stringify(history.state).includes(value), token)).toBe(true)
    await setPassword(other, token, first, false)
    if (await u.getByRole('link', { name: '返回登录' }).isVisible()) await u.getByRole('link', { name: '返回登录' }).click()
    await login(u, username, first)
    await verifyPrivateStorage(u, [first, token])
    await expect(nav(u, '用户管理')).toHaveCount(0)
    await expect(heading(u, '工作台')).toBeVisible()
    await u.goto('/system/users')
    await expect(heading(u, '403 · 无权访问此页面')).toBeVisible()
    await expect(u.locator('table, [data-record-key], [data-list-mode]')).toHaveCount(0)
    expect(await read(u, '/users')).toBe(403)
    await nav(u, '个人账号').click()
  })

  await test.step('Q06 U06 U07 · 查询、详情编辑，原会话读取新资料', async () => {
    await search(a, username)
    await row(a, username).getByRole('link', { name: '详情' }).click()
    await button(a, '编辑资料').click()
    await expect(field(a, '用户名')).not.toBeEditable()
    await field(a, '邮箱').fill('fictional@EXAMPLE.TEST')
    await field(a, '手机号').fill('+000000001')
    await button(a, '保存修改').click()
    await expect(a.getByRole('dialog')).toHaveCount(0)
    await state(username, 3, 2)
    await a.getByRole('link', { name: '返回用户列表' }).click()
    await expect(field(a, '关键词')).toHaveValue(username)
    await u.reload()
    await expect(u.getByText('fictional@example.test')).toBeVisible()
    await expect(u.getByText('+000000001')).toBeVisible()
    await row(a, username).getByRole('link', { name: '详情' }).click()
  })

  await test.step('U09 W06 · 禁用，启用后旧会话仍失效', async () => {
    await operation(a, '禁用账号', username)
    await state(username, 4, 3)
    expect(await read(u, '/auth/me')).toBe(401)
    await expect(a.getByText('已禁用', { exact: true })).toBeVisible()
    await operation(a, '启用账号', username)
    await state(username, 5, 3)
    expect(await read(u, '/auth/me')).toBe(401)
    await invalidated(u)
    await login(u, username, first)
  })

  await test.step('U11 W02 · 提升再降级，分别检查菜单和服务端权限', async () => {
    await operation(a, '设为管理员', username)
    await state(username, 6, 4)
    await invalidated(u)
    await login(u, username, first)
    await nav(u, '用户管理').click()
    await expect(row(u, username)).toBeVisible()
    expect(await read(u, '/users')).toBe(200)
    await operation(a, '降为普通用户', username)
    await state(username, 7, 5)
    expect(await read(u, '/users')).toBe(401)
    await invalidated(u)
    await login(u, username, first)
    await expect(nav(u, '用户管理')).toHaveCount(0)
    expect(await read(u, '/users')).toBe(403)
  })

  await test.step('U15 · 强退两台设备后原密码仍可使用', async () => {
    await other.getByRole('link', { name: '返回登录' }).click()
    await login(other, username, first)
    await other.goto('/system/users/' + crypto.randomUUID())
    await other.reload()
    await expect(heading(other, '403 · 无权访问此页面')).toBeVisible()
    await operation(a, '强退全部设备', username)
    await state(username, 8, 6)
    await Promise.all([invalidated(u), invalidated(other)])
    await login(u, username, first)
    await login(other, username, first)
  })

  await test.step('U13 A11 · 重置、设密、改密，重放旧凭证、密码和会话', async () => {
    await operation(a, '重置密码', username)
    await state(username, 9, 7)
    const latest = await grantField(a).inputValue()
    await button(a, '关闭凭证').click()
    await Promise.all([invalidated(u), invalidated(other)])
    await login(u, username, first, false)
    await setPassword(u, latest, replacement)
    await state(username, 10, 8)
    await login(u, username, replacement)
    await nav(u, '个人账号').click()
    await field(u, '当前密码').fill(replacement)
    await field(u, '新密码').fill(final)
    await field(u, '确认新密码').fill(final)
    await button(u, '修改密码').click()
    await expect(heading(u, '登录工作台')).toBeVisible()
    await state(username, 11, 9)
    await noSession(u.context())
    await login(u, username, replacement, false)
    await setPassword(other, latest, final, false)
    await setPassword(other, token, final, false)
    await login(u, username, final)
    await verifyPrivateStorage(u, [token, latest, first, replacement, final])
    await button(u, '退出登录').press('Enter')
    await expect(heading(u, '登录工作台')).toBeVisible()
    await noSession(u.context())
    await state(username, 11, 9)
  })

  await test.step('S08 S12 F03 · 跨设备核对最终资料、成功与失败事件、操作编号', async () => {
    await a.reload()
    await expect(a.getByText('已设密', { exact: true })).toBeVisible()
    await expect(a.getByText('从未登录', { exact: true })).toHaveCount(0)
    await expect(a.getByText('fictional@example.test')).toBeVisible()
    for (const s of samples.filter(sample => sample.operation && !sample.endpoint.endsWith('/authorization/preview'))) {
      expect(!!s.id).toBe(true)
      const result = await db.query(
        'SELECT action,result,reason FROM audit_logs WHERE request_id=$1 AND client_request_id=$2',
        [s.id, s.operation],
      )
      expect(result.rowCount, s.endpoint + ' ' + s.status).toBe(1)
      expect(result.rows[0].result).toBe(s.status === 200 ? 'SUCCESS' : 'FAILURE')
      record('browser-audit', { id: s.id, operation: s.operation, ...result.rows[0] })
    }
    const events = await db.query('SELECT change_summary,reason FROM audit_logs')
    const evidence = JSON.stringify(events.rows)
    for (const secret of [first, replacement, final, token, 'fictional@example.test', '+000000001']) {
      expect(evidence.includes(secret)).toBe(false)
    }
    expect(errors).toHaveLength(0)
    await Promise.all([a.close(), u.close(), other.close()])
  })
})

