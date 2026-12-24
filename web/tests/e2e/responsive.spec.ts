import { expect, test, type Page } from '@playwright/test'
import { record } from '../isolated'
import { asAdmin, initialBindings, button, createUser, db, device, field, heading, monitor, nav, navigate, origin, row, screenshot, search } from './ui'

test.afterAll(() => db.end())

const sizes = [
  [390, 844], [320, 568], [360, 800], [768, 1024], [844, 390], [1024, 768], [1280, 720], [1440, 900], [1920, 1080],
  ...[640, 896, 960, 992, 1024, 1280].flatMap(w => [w - 1, w, w + 1].map(n => [n, 820] as const)),
] as const

async function resize(page: Page, width: number, height: number) {
  await page.setViewportSize({ width, height })
  await page.evaluate(() => new Promise<void>(done => requestAnimationFrame(() => requestAnimationFrame(() => done()))))
}

test('布局 · 四页首屏、导航和容器边界，纯重排不重新查询', async ({ browser }) => {
  test.setTimeout(180_000)
  const page = await device(browser)
  const { errors } = monitor([page], browser)
  const engine = browser.browserType().name()
  const reads: string[] = []
  page.on('request', request => {
    const path = new URL(request.url()).pathname
    if (path.startsWith('/api/v1/') && path !== '/api/v1/auth/me') reads.push(path)
  })
  await asAdmin(page)
  for (const [path, title, columns, limit] of [
    ['users', '用户列表', ['用户名', '姓名', '角色', '账号状态', '设密状态', '最后登录', '操作'], 896],
    ['roles', '角色列表', ['角色名称', '类型', '权限数', '关联主体', '授权数', '状态', '最近修改（上海时间）', '操作'], 896],
    ['grants', '授权列表', ['选择', '主体', '来源角色', '生效情况', '范围', '有效期（上海时间）', '操作'], 896],
    ['audits', '审计事件', ['时间（上海时间）', '操作', '操作者', '接收方', '目标', '结果', '请求编号'], 960],
  ] as const) await test.step(title + ' · 27 组视口及实际宽度', async () => {
    await page.goto('/system/' + path)
    const list = page.locator('[data-list-mode]')
    await expect(list.locator('[data-record-key]').first()).toBeVisible()
    const keys = () => list.locator('[data-record-key]').evaluateAll(nodes => nodes.map(n => n.getAttribute('data-record-key')))
    const ids = await keys()
    const initial = reads.length
    for (const [width, height] of sizes) {
      await resize(page, width, height)
      const geometry = await list.evaluate(el => {
        const box = el.getBoundingClientRect()
        const first = el.querySelector('[data-record-key]')!
        const links = [...first.querySelectorAll<HTMLElement>('a,button')]
        const bounds = links.map(a => a.getBoundingClientRect())
        return {
          width: box.width, top: first.getBoundingClientRect().top,
          content: el.scrollWidth, client: el.clientWidth, page: document.documentElement.scrollWidth,
          last: Math.max(...bounds.map(b => b.bottom)),
          controls: bounds.length, within: bounds.every(b => b.left >= box.left - 1 && b.right <= box.right + 1),
          touch: bounds.every(b => b.width >= 44 && b.height >= 44),
          mode: el.getAttribute('data-list-mode'), frame: document.querySelector('.workspace')?.getAttribute('data-navigation'),
        }
      })
      const mode = geometry.width < 640 ? 'cards' : geometry.width < limit ? 'compact' : 'full'
      const context = engine + ' ' + path + ' ' + width
      expect(geometry.page, context).toBeLessThanOrEqual(width)
      expect(geometry.content, context).toBeLessThanOrEqual(geometry.client)
      expect(geometry.frame, context).toBe(width < 992 ? 'drawer' : 'desktop')
      expect(geometry.mode, context).toBe(mode)
      expect(geometry.controls, context).toBeGreaterThan(0)
      expect(geometry.within, context).toBe(true)
      expect(geometry.touch, context).toBe(true)
      expect(await keys(), context).toEqual(ids)
      if (width === 390) {
        await screenshot(page, 'first-' + path)
        await expect(button(page, '筛选')).toBeVisible()
        await expect(button(page, '查询')).toBeVisible()
        await expect(page.getByRole('list', { name: title }).getByRole('listitem')).toHaveCount(ids.length)
        await expect(list.getByRole('table')).toHaveCount(0)
        expect(geometry.top).toBeLessThanOrEqual(420)
        expect(geometry.last).toBeLessThanOrEqual(height)
        await expect(list.locator('[data-record-key]').first().locator('.record-status')).toBeInViewport()
      }
      if (width === 1440) {
        await expect(page.getByRole('table', { name: title }).getByRole('columnheader')).toHaveText([...columns])
        await expect(list.getByRole('row')).toHaveCount(ids.length + 1)
      }
      record('layout', { engine, path, width, height, available: geometry.width, mode, top: geometry.top, content: geometry.content })
    }
    for (const w of [639, 640, 641, limit - 1, limit, limit + 1]) {
      await list.evaluate((el, width) => { el.style.width = width + 'px' }, w)
      await expect(list).toHaveAttribute('data-list-mode', w < 640 ? 'cards' : w < limit ? 'compact' : 'full')
    }
    expect(reads.slice(initial)).toEqual([])
  })
  expect(errors).toEqual([])
  await page.close()
})

test('布局 · 窄屏导航、筛选、键盘编辑、横竖切换和敏感操作取消', async ({ browser }) => {
  const page = await device(browser)
  const { errors, samples } = monitor([page], browser)
  const username = 'layout.review'
  await asAdmin(page, '/system/users')
  await createUser(page, username, '窄屏验收')
  await button(page, '关闭凭证').click()
  await expect(row(page, username)).toBeVisible()
  await button(page, '收起侧边栏').click()
  await resize(page, 390, 844)
  const menu = button(page, '打开导航菜单')
  await menu.press('Enter')
  await expect(nav(page, '角色管理')).toBeVisible()
  await expect(page.getByText('业务模块', { exact: true })).toBeVisible()
  await expect(button(page, '设备管理')).toBeVisible()
  await expect(button(page, '关闭导航菜单')).toBeFocused()
  await page.keyboard.press('Shift+Tab')
  await expect(nav(page, '个人账号')).toBeFocused()
  await page.keyboard.press('Tab')
  await expect(button(page, '关闭导航菜单')).toBeFocused()
  await page.keyboard.press('Escape')
  await expect(menu).toBeFocused()
  await menu.press('Enter')
  await resize(page, 1024, 768)
  await expect(page.getByRole('dialog')).toHaveCount(0)
  await resize(page, 1440, 900)
  await expect(button(page, '展开侧边栏')).toBeVisible()
  await button(page, '展开侧边栏').click()
  await resize(page, 390, 844)
  await navigate(page, '工作台')
  await expect(heading(page, '工作台')).toBeFocused()
  await navigate(page, '用户管理')
  await expect(heading(page, '用户管理')).toBeFocused()
  await button(page, '筛选').press('Enter')
  await field(page, '账号状态').selectOption('enabled')
  await button(page, '筛选 · 1').press('Enter')
  await expect(field(page, '账号状态')).not.toBeVisible()
  await button(page, '清除 已启用').click()
  await expect(button(page, '筛选')).toBeVisible()
  const keyword = field(page, '关键词')
  await keyword.fill(username)
  await keyword.press('Enter')
  await expect(page.getByText('共 1 条', { exact: true })).toBeVisible()
  const user = row(page, username)
  await expect(user).toContainText('窄屏验收')
  await expect(user).toContainText('已启用')
  await user.getByRole('button', { name: '更多信息' }).press('Enter')
  await expect(user).toContainText('从未登录')
  await keyword.fill('尚未提交')
  const marker = samples.length
  const edit = button(page, '编辑 ' + username)
  await edit.press('Enter')
  await field(page, '姓名').fill('尚未保存')
  for (const [w, h] of [[844, 390], [1024, 768], [1280, 720], [720, 450]] as const) {
    await resize(page, w, h)
    await expect(field(page, '用户名')).toHaveValue(username)
    await expect(field(page, '姓名')).toHaveValue('尚未保存')
    await expect(field(page, '姓名')).toBeFocused()
    await expect(page.getByRole('dialog')).toHaveCount(1)
  }
  await page.keyboard.press('Escape')
  await expect(heading(page, '放弃未保存的修改？')).toBeVisible()
  await page.keyboard.press('Escape')
  await expect(field(page, '姓名')).toHaveValue('尚未保存')
  await button(page, '取消').press('Enter')
  await button(page, '放弃修改').press('Enter')
  await expect(edit).toBeFocused()
  await resize(page, 390, 844)
  await expect(edit).toBeFocused()
  await expect(keyword).toHaveValue('尚未提交')
  await expect(page.getByText('待查询')).toBeVisible()
  await expect(user).toContainText('从未登录')
  await button(page, '更多操作 ' + username).click()
  await expect(page.getByRole('dialog')).toContainText('@' + username)
  await button(page, '禁用账号').click()
  await expect(page.getByRole('dialog')).toContainText('@' + username)
  await button(page, '取消').click()
  await expect(page.getByRole('dialog')).toHaveCount(0)
  await expect(button(page, '更多操作 ' + username)).toBeFocused()
  expect(samples.slice(marker).filter(r => !r.endpoint.endsWith('/auth/me'))).toEqual([])
  for (const [w, h] of [[390, 844], [1280, 720], [1440, 900]] as const) {
    await resize(page, w, h)
    await search(page, username)
    await edit.click()
    await field(page, '姓名').fill('验收 ' + w)
    await button(page, '保存修改').click()
    await expect(user).toContainText('验收 ' + w)
    await user.getByRole('link', { name: '详情 ' + username }).click()
    await expect(heading(page, '验收 ' + w)).toBeVisible()
    await page.getByRole('link', { name: '返回用户列表' }).click()
    await expect(keyword).toHaveValue(username)
    await expect(user).toHaveCount(1)
  }
  expect(errors).toEqual([])
  await page.close()
})

test('布局 · 第 2 页的长姓名、草稿和焦点在旋转及双倍像素密度下保持', async ({ browser }) => {
  const people = await db.query(`INSERT INTO users(username,display_name,status,created_at,password_hash,created_by)
    SELECT 'layout.page'||n,repeat('长',64),'USER_STATUS_ENABLED','2026-01-01T00:00:00Z',u.password_hash,u.id
    FROM users u CROSS JOIN generate_series(1,11)n WHERE u.username='admin' RETURNING id`)
  expect(people.rowCount).toBe(11)
  // Equivalent CSS space and pixel density of a 1440 × 900 screen at 200%.
  const page = await browser.newPage({ baseURL: origin, ignoreHTTPSErrors: true, locale: 'zh-CN',
    viewport: { width: 720, height: 450 }, deviceScaleFactor: 2 })
  const { errors, samples } = monitor([page], browser)
  await asAdmin(page, '/system/users')
  await initialBindings(page, 'layout.template', people.rows.map(r => r.id))
  await page.reload()
  await search(page, 'layout.page')
  await field(page, '每页条数').selectOption('10')
  await expect(page.getByText('第 1 / 2 页', { exact: true })).toBeVisible()
  await button(page, '下一页').press('Enter')
  const last = page.getByText('第 2 / 2 页', { exact: true })
  const item = page.locator('[data-record-key]')
  await expect(last).toBeVisible()
  await expect(item).toHaveCount(1)
  const id = await item.getAttribute('data-record-key')
  expect(id).toBeTruthy()
  const keyword = field(page, '关键词')
  await keyword.fill('草稿')
  const marker = samples.length
  for (const [w, h] of [[320, 568], [844, 390], [390, 844], [1440, 900], [720, 450]] as const) {
    await resize(page, w, h)
    await expect(keyword).toBeFocused()
    await expect(keyword).toHaveValue('草稿')
    await expect(item).toHaveAttribute('data-record-key', id!)
    await expect(item).toContainText('长'.repeat(64))
    await expect(last).toBeVisible()
    expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(w)
  }
  expect(samples.slice(marker).filter(r => !r.endpoint.endsWith('/auth/me'))).toEqual([])
  await item.getByRole('link', { name: /^详情 layout\.page/ }).press('Enter')
  await page.getByRole('link', { name: '返回用户列表' }).press('Enter')
  await expect(keyword).toHaveValue('草稿')
  await expect(page.getByText('待查询')).toBeVisible()
  await expect(button(page, '清除 关键词 layout.page')).toBeVisible()
  expect(await page.evaluate(() => [location.href, ...Object.values(sessionStorage), ...Object.values(localStorage)]
    .some(v => String(v).includes('草稿')))).toBe(false)
  await expect(last).toBeVisible()
  await expect(item).toHaveAttribute('data-record-key', id!)
  await expect(button(page, '下一页')).toBeDisabled()
  await button(page, '上一页').press('Enter')
  await expect(item).toHaveCount(10)
  await page.reload()
  await expect(keyword).toHaveValue('layout.page')
  await expect(page.getByText('待查询')).toHaveCount(0)
  expect(errors).toEqual([])
  await page.close()
})

test('布局 · 固定侧栏、分组折叠、工作台概览和移动端账号入口', async ({ browser }) => {
  const page = await device(browser)
  const { errors, samples } = monitor([page], browser)
  const login = page.waitForResponse(r => r.url().endsWith('/api/v1/auth/login'))
  await asAdmin(page)
  await expect(heading(page, '工作台')).toBeVisible()
  const { session } = await (await login).json() as {
    session: { permissions: string[]; user: { roles: { systemManaged: boolean }[] } }
  }
  const rights = page.getByRole('link', { name: '我的权限', exact: true })
  await expect(rights.getByText(String(session.permissions.length), { exact: true })).toBeVisible()
  const managed = session.user.roles.filter(r => r.systemManaged).length
  await expect(page.getByText('系统托管 ' + managed, { exact: true })).toBeVisible()
  await expect(page.getByText('其他角色 ' + (session.user.roles.length - managed), { exact: true })).toBeVisible()
  const rail = page.locator('aside.sidebar')
  await expect(rail).toHaveCSS('position', 'fixed')
  await expect(rail).toHaveCSS('width', '256px')
  await expect(rail.getByRole('button', { name: '退出登录' })).toBeInViewport()
  await expect(nav(page, '工作台')).toHaveAttribute('aria-current', 'page')
  await screenshot(page, 'dashboard')
  const marker = samples.length
  const group = button(page, '用户与角色')
  await expect(group).toHaveAttribute('aria-expanded', 'false')
  await expect(nav(page, '用户管理')).toBeHidden()
  await group.press('Space')
  await expect(nav(page, '用户管理')).toBeVisible()
  await group.press('Enter')
  await expect(nav(page, '用户管理')).toBeHidden()
  await button(page, '收起侧边栏').click()
  await expect(rail).toHaveCSS('width', '64px')
  await expect(nav(page, '工作台')).toBeVisible()
  await button(page, '展开侧边栏').click()
  await resize(page, 390, 844)
  await expect(rail).toHaveCount(0)
  await expect(page.getByRole('banner').getByRole('link', { name: '查看个人账号' })).toBeVisible()
  await expect(button(page, '打开导航菜单')).toBeVisible()
  expect(samples.slice(marker).filter(s => !s.endpoint.endsWith('/auth/me'))).toEqual([])
  await rights.click()
  await expect(heading(page, '我的权限')).toBeVisible()
  expect(errors).toEqual([])
  await page.close()
})

test('布局 · Tabler 二级菜单、独立设备地址和触屏导航', async ({ browser }) => {
  const page = await device(browser)
  const { errors } = monitor([page], browser)
  await asAdmin(page)
  const sidebar = page.locator('aside.navbar-vertical')
  const toggle = button(page, '设备管理')
  await expect(toggle).toHaveAttribute('aria-expanded', 'false')
  await expect(sidebar.locator('.dropdown-toggle .tabler-icon').first()).toBeVisible()
  await toggle.press('Enter')
  const entries = sidebar.locator('.dropdown-menu.show .dropdown-item')
  await expect(entries).toHaveText(['设备台账', '设备分组', '设备类型', '标准采集指标', '设备型号'])
  await entries.first().press('Escape')
  await expect(toggle).toBeFocused()
  await expect(entries).toHaveCount(0)
  await navigate(page, '设备分组', true)
  await expect(page).toHaveURL(/\/extensions\/device\/groups$/)
  await expect(nav(page, '设备分组')).toHaveAttribute('aria-current', 'page')
  await page.reload()
  await expect(nav(page, '设备分组')).toHaveClass(/active/)
  await expect(page.locator('main .page-title')).toHaveText('设备分组')
  await navigate(page, '设备台账')
  await expect(page.locator('main .page-title')).toHaveText('设备台账')
  await expect(page.locator('main').getByText('设备台账', { exact: true })).toHaveCount(1)
  await expect(page.locator('main .page-pretitle, main .page-description, main .section-tabs')).toHaveCount(0)
  await expect(page.locator('main .page-header .btn-primary')).toContainText('登记设备')
  await expect(page.locator('main .card .form-control').first()).toBeVisible()
  for (const width of [320, 390, 576, 768, 1024, 1440]) {
    await resize(page, width, 820)
    const title = await page.locator('main h1').boundingBox()
    const actions = await page.locator('main .page-tools').boundingBox()
    expect(title && actions && (title.x + title.width <= actions.x || title.y + title.height <= actions.y),
      '设备台账标题和操作区不得重叠 ' + width).toBe(true)
    expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(width)
  }
  await page.goBack()
  await expect(nav(page, '设备分组')).toHaveAttribute('aria-current', 'page')
  await button(page, '收起侧边栏').click()
  await toggle.click()
  await expect(page.getByRole('dialog').getByRole('link', { name: '设备类型' })).toBeVisible()
  await page.keyboard.press('Escape')
  await expect(toggle).toBeFocused()
  await resize(page, 390, 844)
  await navigate(page, '设备型号')
  await expect(page.locator('main .page-title')).toHaveText('设备型号')
  await expect(page.getByRole('dialog')).toHaveCount(0)
  await expect(page).toHaveURL(/\/extensions\/device\/models$/)
  await navigate(page, '标准采集指标')
  await expect(page.locator('main .page-title')).toHaveText('标准采集指标')
  await expect(page).toHaveURL(/\/extensions\/device\/standards$/)
  expect(errors).toEqual([])
  await page.close()
})

test('布局 · 设备子菜单后退关闭原页弹窗，未保存的分组仍须确认', async ({ browser }) => {
  const page = await device(browser)
  const { errors } = monitor([page], browser)
  await asAdmin(page, '/extensions/device/items')
  const groups = nav(page, '设备分组')
  const form = page.getByRole('dialog', { name: '新建分组' })
  const name = form.getByLabel('分组名称', { exact: true })
  const back = () => page.evaluate(() => window.history.back())
  const onLedger = async () => {
    await expect(page).toHaveURL(/\/extensions\/device\/items$/)
    await expect(page.getByRole('dialog')).toHaveCount(0)
    await expect(heading(page, '设备台账')).toBeFocused()
    await expect(groups).toBeVisible()
  }
  await groups.click()
  await button(page, '新建分组').click()
  await expect(form).toBeVisible()
  await back()
  await onLedger()
  await groups.click()
  await button(page, '新建分组').click()
  await name.fill('保留未提交的分组')
  await back()
  await button(page, '继续编辑').click()
  await expect(page).toHaveURL(/\/extensions\/device\/groups$/)
  await expect(name).toHaveValue('保留未提交的分组')
  await back()
  await button(page, '放弃修改').click()
  await onLedger()
  expect(errors).toEqual([])
  await page.close()
})

test('布局 · 短窗口收起导航后仍能滚动到末项和退出', async ({ browser }) => {
  const page = await device(browser)
  await asAdmin(page)
  await button(page, '收起侧边栏').click()
  const last = nav(page, '个人账号')
  const logout = button(page, '退出登录')
  const account = page.getByRole('link', { name: '查看个人账号' })
  for (const height of [450, 390, 320]) {
    await resize(page, 1024, height)
    await last.scrollIntoViewIfNeeded()
    for (const target of [last, account, logout]) {
      await expect(target).toBeInViewport()
      await target.click({ trial: true, timeout: 3000 })
    }
  }
  await logout.click()
  await expect(heading(page, '登录工作台')).toBeVisible()
  await page.close()
})
