import { expect, test, type Page, type Route } from '@playwright/test'
import { randomUUID } from 'node:crypto'
import { isolated, randomText } from '../isolated'
import {
  adminPassword, asAdmin, button, createUser, device, field, grantField,
  heading, login, monitor, nav, navigate, noSession, operation, origin, row, screenshot, search, setPassword,
} from './ui'

const { db } = isolated()
test.afterAll(() => db.end())

async function fits(page: Page) {
  const overflow = await page.evaluate(() => {
    const pageOverflow = document.documentElement.scrollWidth > window.innerWidth
    const clipped = Array.from(document.querySelectorAll('button')).some(b => {
      if (b.closest('table') || !b.offsetWidth) return false
      const bounds = b.getBoundingClientRect()
      return bounds.left < -1 || bounds.right > innerWidth + 1
    })
    return pageOverflow || clipped
  })
  expect(overflow).toBe(false)
}

test('W03 W04 W05 W06 W10 W11 W12 · 创建、冲突、重发和非敏感界面检查', async ({ browser }) => {
  const page = await device(browser), other = await device(browser)
  const { errors, samples } = monitor([page, other], browser)
  const username = 'profile.test'
  const name = '李'.repeat(64)
  const email = 'a'.repeat(64) + '@' + ['b'.repeat(63), 'c'.repeat(63), 'd'.repeat(61)].join('.')
  await test.step('全程键盘登录、查询、表单错误、取消及恢复焦点', async () => {
    await page.goto('/login')
    await expect(heading(page, '登录工作台')).toBeVisible()
    const keys = page.keyboard
    await keys.press('Tab')
    await expect(field(page, '用户名')).toBeFocused()
    await keys.type('admin')
    await keys.press('Tab')
    await keys.insertText(adminPassword)
    await keys.press('Enter')
    await expect(heading(page, '工作台')).toBeVisible()
    async function tabUntil(locator: ReturnType<typeof button>) {
      for (let n = 0; n < 50; n++) {
        await keys.press('Tab')
        if (await locator.evaluate(element => element === document.activeElement)) return
      }
      throw new Error('无法用键盘到达控件')
    }
    await tabUntil(button(page, '用户与角色'))
    await keys.press('Enter')
    await tabUntil(nav(page, '用户管理'))
    await keys.press('Enter')
    await expect(row(page, 'admin')).toBeVisible()
    await tabUntil(field(page, '关键词'))
    await keys.type('none.keyboard')
    await keys.press('Enter')
    await expect(page.getByText('没有符合条件的用户')).toBeVisible()
    await tabUntil(button(page, '新增用户'))
    await keys.press('Enter')
    await expect(field(page, '用户名')).toBeFocused()
    await keys.type('x')
    await keys.press('Enter')
    await expect(field(page, '用户名')).toHaveAttribute('aria-invalid', 'true')
    await expect(field(page, '用户名')).toBeFocused()
    await keys.press('Escape')
    await expect(heading(page, '放弃未保存的修改？')).toBeVisible()
    await tabUntil(button(page, '放弃修改'))
    await keys.press('Enter')
    await expect(button(page, '新增用户')).toBeFocused()
    await tabUntil(button(page, '退出登录'))
    await keys.press('Enter')
    await expect(heading(page, '登录工作台')).toBeVisible()
  })
  await test.step('重复用户名保留草稿，连续点击仅发送一次，筛选不包含新用户', async () => {
    await asAdmin(page, '/system/users')
    await search(page, 'not.in.filter')
    await button(page, '新增用户').click()
    await field(page, '用户名').fill('ADMIN')
    await field(page, '姓名').fill(name)
    await field(page, '邮箱').fill(email)
    await button(page, '创建用户').click()
    await expect(field(page, '用户名')).toBeFocused()
    await expect(field(page, '姓名')).toHaveValue(name)
    expect((await field(page, '邮箱').inputValue()) === email).toBe(true)
    await field(page, '用户名').fill(username)
    const before = samples.filter(sample => sample.endpoint === '/api/v1/users' && sample.operation).length
    await button(page, '创建用户').dblclick()
    await expect(grantField(page)).toBeVisible()
    expect(samples.filter(sample => sample.endpoint === '/api/v1/users' && sample.operation)).toHaveLength(before + 1)
    await expect(page.getByRole('dialog')).toContainText('不在当前筛选范围内')
    await page.getByRole('link', { name: '查看用户详情' }).click()
    await expect(heading(page, '用户详情')).toBeVisible()
    await expect(grantField(page)).toHaveCount(0)
    await expect(page.getByRole('definition').filter({ hasText: name })).toHaveCount(1)
  })
  await test.step('窄屏、笔记本和桌面均可操作详情、抽屉、列表、确认页、设密和登录', async () => {
    const path = page.url()
    for (const [width, height] of [[390, 844], [1280, 720], [1440, 900]] as const) {
      await page.setViewportSize({ width, height })
      await other.setViewportSize({ width, height })
      await fits(page)
      await button(page, '编辑资料').click()
      await fits(page)
      await expect(field(page, '用户名')).not.toBeEditable()
      await button(page, '取消').click()
      await button(page, '账号操作').click()
      await expect(button(page, '强退全部设备')).toHaveCount(0)
      await button(page, '禁用账号').click()
      await fits(page)
      await button(page, '取消').click()
      await navigate(page, '用户管理')
      await button(page, '重置').click()
      await expect(row(page, username)).toBeVisible()
      if (width === 390) {
        await expect(page.getByRole('list', { name: '用户列表' }).getByRole('listitem').filter({ hasText: username })).toHaveCount(1)
        await expect(row(page, username)).toContainText(name)
        await expect(row(page, username)).toContainText('待设密')
        await expect(row(page, username).getByRole('button', { name: '编辑 ' + username })).toBeVisible()
      } else {
        await expect(page.getByRole('columnheader').allTextContents()).resolves.toEqual(
          ['用户名', '姓名', '角色', '账号状态', '设密状态', '最后登录', '操作'])
      }
      await fits(page)
      if (width === 390) await screenshot(page, browser.browserType().name() + '-mobile')
      await page.goto(path)
      await expect(heading(page, '用户详情')).toBeVisible()
      await other.goto('/login')
      await expect(heading(other, '登录工作台')).toBeVisible()
      await fits(other)
      await other.getByRole('link', { name: '凭证设密' }).click()
      await expect(button(other, '设置密码')).toBeVisible()
      await fits(other)
    }
  })
  await test.step('跨入口草稿冲突，主动加载后再确认', async () => {
    await asAdmin(other, new URL(page.url()).pathname)
    await button(page, '编辑资料').click()
    await field(page, '姓名').fill('草稿姓名')
    await button(page, '取消').click()
    await button(page, '继续编辑').click()
    await button(other, '编辑资料').click()
    await field(other, '手机号').fill('+0000002')
    await button(other, '保存修改').click()
    await expect(other.getByRole('dialog')).toHaveCount(0)
    await page.bringToFront()
    await expect(field(page, '姓名')).toHaveValue('草稿姓名')
    await button(page, '保存修改').click()
    await expect(button(page, '加载最新版本')).toBeVisible()
    await expect(field(page, '姓名')).toHaveValue('草稿姓名')
    await button(page, '加载最新版本').click()
    await expect(button(page, '确认保存草稿')).toBeEnabled()
    await button(page, '确认保存草稿').click()
    await expect(heading(page, '草稿姓名')).toBeVisible()
    await expect(page.getByText('+0000002', { exact: true })).toBeVisible()
    await button(other, '退出登录').click()
    await expect(heading(other, '登录工作台')).toBeVisible()
  })
  await test.step('凭证确认不一致、粘贴显隐、真实到期及重发', async () => {
    await operation(page, '重发设密凭证', username)
    const expired = await grantField(page).inputValue()
    await button(page, '关闭凭证').click()
    await other.goto('/set-password')
    await field(other, '设密凭证').fill(expired)
    const next = randomText()
    await field(other, '新密码').focus()
    await other.keyboard.insertText(next)
    await button(other, '显示新密码').click()
    await expect(field(other, '新密码')).toHaveAttribute('type', 'text')
    await button(other, '隐藏新密码').click()
    await field(other, '确认新密码').fill(next + 'x')
    const before = samples.length
    await button(other, '设置密码').click()
    await expect(other.getByText('两次输入的密码不一致')).toBeVisible()
    expect(samples.slice(before).filter(sample => sample.endpoint.endsWith('set-password'))).toHaveLength(0)
    await db.query(`UPDATE password_tokens SET issued_at=clock_timestamp()-interval '31 minutes',
      expires_at=clock_timestamp()-interval '1 minute' WHERE user_id=(SELECT id FROM users WHERE username=$1)
      AND consumed_at IS NULL AND revoked_at IS NULL`, [username])
    await setPassword(other, expired, next, false)
    await operation(page, '重发设密凭证', username)
    await setPassword(other, await grantField(page).inputValue(), next)
    await button(page, '关闭凭证').click()
    await other.reload()
    await expect(heading(other, '登录工作台')).toBeVisible()
    expect(errors).toHaveLength(0)
    await Promise.all([other.close(), page.close()])
  })
})

async function restorePage(page: Page) {
  await page.evaluate(() => {
    window.dispatchEvent(new PageTransitionEvent('pagehide', { persisted: true }))
    window.dispatchEvent(new PageTransitionEvent('pageshow', { persisted: true }))
  })
}

test('Q06 Q07 W10 · 列表上下文、刷新失败、乱序响应和末页回退', async ({ browser }) => {
  const page = await device(browser)
  const { errors, samples } = monitor([page], browser)
  await asAdmin(page, '/system/users')
  const literalName = '<b id="literal-marker">翻页资料 +%_\'</b>'
  let roleId: string
  await test.step('用正式写接口创建 11 个匹配用户', async () => {
    const created = await page.evaluate(async literal => {
      const type = 'application/protojson'
      const me = await fetch('/api/v1/auth/me', { headers: { Accept: type } })
      const csrf = (await me.json()).session.csrfToken
      for (let i = 0; i < 11; i++) {
        const res = await fetch('/api/v1/users', {
          method: 'POST', headers: { Accept: type, 'Content-Type': type, 'X-CSRF-Token': csrf, 'X-Client-Request-Id': crypto.randomUUID() },
          body: JSON.stringify({ username: 'paging.' + i, displayName: i === 1 ? literal : '翻页资料' }),
        })
        if (res.status !== 200) return false
      }
      return true
    }, literalName)
    expect(created).toBe(true)
    const setup = await db.query(`UPDATE users AS u SET password_hash=source.password_hash
      FROM users source WHERE source.username='admin' AND u.username LIKE 'paging.%' RETURNING u.id`)
    const ids = setup.rows.map(r => r.id)
    expect(ids).toHaveLength(11)
    await db.query("UPDATE password_tokens SET revoked_at=clock_timestamp() WHERE user_id=ANY($1)", [ids])
    const initial = await db.query("SELECT role_id FROM grants WHERE user_id=ANY($1) GROUP BY role_id HAVING count(*)=11", [ids])
    roleId = initial.rows[0].role_id
  })
  await test.step('故障、刷新重试、空结果，并发查询以最后一次提交为准', async () => {
    const url = /\/api\/v1\/users(?:\?.*)?$/
    await page.route(url, route => route.abort(), { times: 1 })
    await page.reload()
    await button(page, '重新查询').click()
    await expect(row(page, 'paging.0')).toBeVisible()
    await page.route(url, route => route.abort(), { times: 1 })
    await button(page, '刷新').click()
    await expect(page.getByText(/刷新失败/)).toBeVisible()
    await button(page, '重新查询').click()
    await expect(button(page, '刷新')).toBeEnabled()
    let release!: () => void
    const barrier = new Promise<void>(resolve => { release = resolve })
    const first = page.waitForRequest(r => new URL(r.url()).searchParams.get('keyword') === 'admin')
    await page.route(url, async route => {
      const earlier = await route.fetch()
      await barrier
      await route.fulfill({ response: earlier }).catch(() => {})
    }, { times: 1 })
    await field(page, '关键词').fill('admin')
    await button(page, '查询').click()
    await first
    await search(page, 'missing.items')
    release()
    await expect(page.getByText('没有符合条件的用户')).toBeVisible()
    await expect(row(page, 'admin')).toHaveCount(0)
  })
  await test.step('筛选翻页、详情返回、刷新、移出筛选、重置', async () => {
    await search(page, '翻页资料')
    await field(page, '账号状态').selectOption('enabled')
    await field(page, '角色').selectOption(roleId)
    await field(page, '每页条数').selectOption('10')
    await button(page, '下一页').click()
    await expect(page.getByText('第 2 / 2 页')).toBeVisible()
    await row(page, 'paging.0').getByRole('link', { name: '详情' }).click()
    await expect(heading(page, '翻页资料')).toBeVisible()
    await page.goBack()
    await page.reload()
    await expect(field(page, '关键词')).toHaveValue('翻页资料')
    await expect(field(page, '账号状态')).toHaveValue('enabled')
    await expect(field(page, '角色')).toHaveValue(roleId)
    await expect(page.getByText('第 2 / 2 页')).toBeVisible()
    expect(new URL(page.url()).search).toBe('')
  })
  await test.step('Q06 · 缓存页面恢复时先隐藏旧列表，仅在原管理员会话核验成功后恢复筛选', async () => {
    let release!: () => void
    const barrier = new Promise<void>(resolve => { release = resolve })
    await page.route('**/api/v1/auth/me', async route => {
      await barrier
      await route.continue()
    }, { times: 1 })
    const check = page.waitForResponse(r => r.url().endsWith('/auth/me'))
    const list = page.waitForResponse(r => new URL(r.url()).pathname === '/api/v1/users')
    await restorePage(page)
    try {
      await expect(page.getByText('正在确认登录状态…')).toBeVisible()
      await expect(page.locator('table, [data-record-key], [role="dialog"]')).toHaveCount(0)
      expect(await page.evaluate(() => !sessionStorage.getItem('admin.users'))).toBe(true)
    } finally { release() }
    expect((await check).status()).toBe(200)
    const query = new URL((await list).url()).searchParams
    expect(query.get('roleId')).toBe(roleId)
    expect([query.get('keyword'), query.get('page'), query.get('pageSize')]).toEqual(['翻页资料', '2', '10'])
    await expect(field(page, '关键词')).toHaveValue('翻页资料')
    await expect(field(page, '账号状态')).toHaveValue('enabled')
    await expect(field(page, '角色')).toHaveValue(roleId)
    await expect(field(page, '每页条数')).toHaveValue('10')
    await expect(page.getByText('第 2 / 2 页')).toBeVisible()
  })
  await test.step('末页移出筛选后仅回退一次，再重置', async () => {
    await row(page, 'paging.0').getByRole('button', { name: '编辑' }).click()
    await field(page, '姓名').fill('移出当前筛选')
    const before = samples.length
    await button(page, '保存修改').click()
    await expect(page.getByText('第 1 / 1 页')).toBeVisible()
    await expect(page.getByText(/不在当前筛选范围内/)).toBeVisible()
    expect(samples.slice(before).filter(item => item.endpoint === '/api/v1/users')).toHaveLength(2)
    await button(page, '重置').click()
    await expect(field(page, '每页条数')).toHaveValue('20')
    await expect(field(page, '关键词')).toHaveValue('')
    await expect(field(page, '角色')).toHaveValue('')
    await expect(field(page, '账号状态')).toHaveValue('')
  })
  await test.step('S09 · 包含引号、HTML 和通配符的姓名按纯文本显示和匹配', async () => {
    await search(page, "+%_'")
    await expect(row(page, 'paging.1')).toContainText(literalName)
    await expect(page.getByRole('row')).toHaveCount(2)
    await expect(page.locator('#literal-marker')).toHaveCount(0)
  })
  await test.step('Q06 · 缓存恢复时验证失败，重试也不能复用上次关键词', async () => {
    await page.route('**/api/v1/auth/me', route => route.abort(), { times: 1 })
    await restorePage(page)
    await expect(heading(page, '暂时无法确认登录状态')).toBeVisible()
    expect(await page.evaluate(() => !sessionStorage.getItem('admin.users'))).toBe(true)
    await button(page, '重新查询').click()
    await expect(field(page, '关键词')).toHaveValue('')
    await expect(row(page, 'admin')).toBeVisible()
  })
  expect(errors).toHaveLength(0)
  await page.close()
})

test('W07 W08 U16 · 标签页换号、后退、会话撤销和并发 401', async ({ browser }) => {
  const context = await browser.newContext({ baseURL: origin, ignoreHTTPSErrors: true })
  const a = await context.newPage(), b = await context.newPage(), member = await device(browser)
  const detail = await context.newPage()
  const username = 'tab.person', password = randomText()
  const { errors } = monitor([a, b, member, detail], browser)
  await asAdmin(a, '/system/users')
  const token = await createUser(a, username, '切换测试')
  await setPassword(member, token, password)
  await b.goto('/system/users')
  await search(b, 'admin')
  await row(b, 'admin').getByRole('button', { name: '编辑' }).click()
  await field(b, '姓名').fill('隐藏草稿')
  await button(a, '关闭凭证').click()
  await test.step('W07 · 固定时钟下从另一标签退出，详情和编辑页均回到可用登录表单', async () => {
    const href = await row(a, username).getByRole('link', { name: '详情' }).getAttribute('href')
    await detail.clock.setFixedTime(new Date())
    await detail.goto(href!)
    await expect(button(detail, '编辑资料')).toBeVisible()
    const response = a.waitForResponse(r => r.url().endsWith('/auth/logout'))
    await button(a, '退出登录').click()
    expect((await response).status()).toBe(200)
    for (const page of [detail, b, a]) {
      await expect(page).toHaveURL(url => url.pathname === '/login')
      await expect(heading(page, '登录工作台')).toBeVisible()
      await expect(field(page, '用户名')).toBeEditable()
      await expect(field(page, '密码')).toBeEditable()
      await expect(button(page, '登录')).toBeEnabled()
      await expect(heading(page, '页面暂时无法加载')).toHaveCount(0)
      await expect(page.locator('table, [data-record-key], dl, [role="dialog"]')).toHaveCount(0)
    }
    expect(errors).toHaveLength(0)
    await detail.close()
  })
  await login(a, username, password)
  await b.bringToFront()
  await expect(heading(b, '已登录')).toBeVisible()
  await b.getByRole('link', { name: '进入工作台' }).click()
  await b.goBack()
  await expect(b.locator('table, [data-record-key], [data-list-mode]')).toHaveCount(0)
  await expect(b.getByRole('dialog')).toHaveCount(0)
  expect(await b.evaluate(() => !sessionStorage.getItem('admin.users'))).toBe(true)
  await button(a, '退出登录').click()
  await login(a, 'admin', adminPassword)
  await navigate(a, '用户管理')
  await row(a, 'admin').getByRole('link', { name: '详情' }).click()
  await operation(a, '强退全部设备', 'admin')
  await expect(heading(a, '登录工作台')).toBeVisible()
  await noSession(context)
  await expect(heading(b, '登录工作台')).toBeVisible()
  await asAdmin(a, '/system/users')
  await expect(row(a, 'admin')).toBeVisible()
  const terminal = async (route: Route) => {
    const id = randomUUID()
    await route.fulfill({
      status: 401, headers: { 'X-Request-Id': id }, contentType: 'application/protojson',
      json: { code: 401, requestId: id, message: 'expired', reason: 'ERROR_REASON_SESSION_INVALID', violations: [] },
    })
  }
  await a.route('**/api/v1/**', terminal)
  await a.evaluate(() => window.dispatchEvent(new Event('focus')))
  await expect(heading(a, '登录工作台')).toBeVisible()
  expect(errors).toHaveLength(0)
  await Promise.all([context.close(), member.close()])
})

test('W08 · 离开站点再后退，同账号新会话和换号均清除上次筛选', async ({ browser }) => {
  const context = await browser.newContext({ baseURL: origin, ignoreHTTPSErrors: true })
  const history = await context.newPage(), active = await context.newPage(), member = await device(browser)
  const { errors } = monitor([history, active, member], browser)
  const username = 'history.person', password = randomText()
  const keyword = 'review.previous'
  const hasKeyword = () => history.evaluate(word => JSON.stringify(sessionStorage).includes(word), keyword)
  await asAdmin(active, '/system/users')
  await setPassword(member, await createUser(active, username, '历史恢复测试'), password)
  await button(active, '关闭凭证').click()
  await history.goto('/system/users')
  for (const same of [true, false]) {
    await test.step(same ? '重新登录管理员，旧筛选已清空' : '切换到普通用户，403 页面不保留管理员筛选及凭证', async () => {
      await search(history, keyword)
      await expect(history.getByText('没有符合条件的用户')).toBeVisible()
      await expect.poll(hasKeyword).toBe(true)
      const grant = same ? undefined : await createUser(history, 'history.pending', '历史签发')
      await history.goto('about:blank')
      await active.bringToFront()
      await button(active, '退出登录').click()
      await login(active, same ? 'admin' : username, same ? adminPassword : password)
      await history.goBack()
      await history.bringToFront()
      if (same) {
        await expect(field(history, '关键词')).toHaveValue('')
        await expect(row(history, username)).toBeVisible()
      } else {
        const clean = async () => {
          await expect(heading(history, '403 · 无权访问此页面')).toBeVisible()
          await expect(history.locator('table, [data-record-key], dl, [role="dialog"]')).toHaveCount(0)
          expect(await history.evaluate(token => !sessionStorage.getItem('admin.users')
            && !Array.from(document.querySelectorAll('input')).some(input => input.value === token), grant)).toBe(true)
        }
        await clean()
        const check = history.waitForResponse(r => r.url().endsWith('/auth/me'))
        await restorePage(history)
        expect((await check).status()).toBe(200)
        await clean()
      }
      expect(await hasKeyword()).toBe(false)
    })
  }
  expect(errors).toHaveLength(0)
  await Promise.all([context.close(), member.close()])
})

