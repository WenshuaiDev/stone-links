import { expect, test, type Locator, type Page } from '@playwright/test'
import { adminPassword, asAdmin, button, db, device, field, heading, login, monitor, nav, screenshot, navigate } from '../e2e/ui'

test.afterAll(() => db.end())
const phase = process.env.EXTENSION_PHASE
if (!phase || !['F1', 'F2', 'F3', 'F4'].includes(phase)) throw new Error('需要独立扩展验收环境')

async function select(page: Page, title: string) {
  await page.goto('/system/grants/new')
  await page.getByRole('checkbox', { name: /viewer002/ }).check()
  await button(page, '下一步，选择角色').click()
  const search = page.getByRole('searchbox', { name: '搜索角色' })
  await search.fill(title)
  await search.press('Enter')
  await page.getByRole('radio', { name: title, exact: true }).check()
  await button(page, '下一步，配置范围').click()
}

async function preview(page: Page) {
  await field(page, '变更事由').fill('核对范围及候选')
  await button(page, '下一步，核对授权').click()
  await button(page, '预览影响').click()
  await expect(page.getByRole('dialog', { name: '确认变更影响' })).toBeVisible()
  await button(page, '取消预览').press('Enter')
  await expect(button(page, '预览影响')).toBeFocused()
  await page.getByRole('link', { name: '返回授权列表' }).click()
  await button(page, '放弃修改').click()
  await expect(heading(page, '授权管理')).toBeVisible()
}

async function levelAndScore(group: Locator) {
  await group.getByRole('combobox', { name: '条件 1' }).selectOption('sample_b.entry.by_level')
  await group.getByRole('radio', { name: 'L1' }).check()
  await group.getByRole('button', { name: '添加条件（且）' }).click()
  await group.getByRole('combobox', { name: '条件 2' }).selectOption('sample_b.entry.score_between')
  await group.getByLabel('最小值（含）').fill('10')
  await group.getByLabel('上限（不含）').fill('20')
}

test(phase + ' · 独立装配的页面、受限列表、候选和类型化编辑器', async ({ browser }) => {
  const user = await device(browser), admin = await device(browser)
  const { samples, errors } = monitor([user, admin], browser)
  const engine = browser.browserType().name()
  await user.goto('/login')
  await login(user, 'viewer001', adminPassword)
  await asAdmin(admin, '/system/grants/new')
  const issuer = admin.getByRole('combobox', { name: '提供方' })
  await admin.getByRole('combobox', { name: '主体种类' }).selectOption({ label: '应用' })
  await expect(issuer.getByRole('option')).toHaveCount(2)
  await issuer.selectOption('partner_two')
  await expect(issuer).toHaveValue('partner_two')
  await admin.getByRole('combobox', { name: '主体种类' }).selectOption({ label: '用户' })
  const installed = { a: phase === 'F1' || phase === 'F3', b: phase !== 'F1' }
  for (const module of ['a', 'b'] as const) {
    const label = '示例 ' + module.toUpperCase()
    await expect(nav(admin, label)).toHaveCount(installed[module] ? 1 : 0)
    if (!installed[module]) {
      await expect(nav(user, label)).toHaveCount(0)
      await user.goto('/extensions/sample_' + module)
      await expect(heading(user, '404 · 未找到页面')).toBeVisible()
      continue
    }
    await user.setViewportSize({ width: 390, height: 844 })
    // A resize can finish before the desktop links unmount. Verify the new
    // navigation and its permitted entries before following a mobile link.
    await expect(user.locator('.workspace')).toHaveAttribute('data-navigation', 'drawer')
    await expect(nav(user, label)).toHaveCount(0)
    await button(user, '打开导航菜单').click()
    const drawer = user.getByRole('dialog', { name: '导航菜单' })
    await expect(drawer).toBeVisible()
    for (const key of ['a', 'b'] as const) {
      await expect(drawer.getByRole('link', { name: '示例 ' + key.toUpperCase(), exact: true })).toHaveCount(installed[key] ? 1 : 0)
    }
    await drawer.getByRole('link', { name: label, exact: true }).click()
    await expect(drawer).toHaveCount(0)
    const expected = module === 'a' ? ['A2', 'A3', 'A6', 'A7'] : ['B2', 'B3', 'B6']
    const title = module === 'a' ? '记录' : '条目'
    const cards = user.getByRole('list', { name: title }).getByRole('listitem')
    await expect(cards).toHaveCount(expected.length)
    const ids = (items: Locator) => items.evaluateAll(nodes => nodes.map(el => el.getAttribute('data-record-key')).sort())
    expect(await ids(cards)).toEqual(expected)
    for (const id of expected) await expect(cards.filter({ hasText: id })).toHaveCount(1)
    if (module === 'b') await expect(cards.first()).toContainText('当前条目')
    await screenshot(user, engine + '-' + module)
    await user.setViewportSize({ width: 1440, height: 900 })
    const table = user.getByRole('table', { name: title })
    await expect(table.getByRole('columnheader')).toHaveText(module === 'a' ? ['编号', '名称'] : ['条目编号', '标题'])
    expect(await ids(table.locator('tbody tr'))).toEqual(expected)
    await button(user, '收起侧边栏').click()
    await expect(button(user, '业务模块')).toHaveCount(1)
    await button(user, '业务模块').click()
    for (const key of ['a', 'b'] as const) {
      await expect(nav(user, '示例 ' + key.toUpperCase())).toHaveCount(installed[key] ? 1 : 0)
    }
    await user.keyboard.press('Escape')
    await expect(button(user, '业务模块')).toBeFocused()
    await button(user, '展开侧边栏').click()
    if (module === 'b') await verifyEmbedded(user)
  }
  if (installed.a) {
    await select(admin, '第二段记录')
    const read = admin.getByRole('group', { name: 'sample_a.record.read' })
    await read.getByRole('combobox', { name: '条件 1' }).selectOption('sample_a.record.by_id')
    await read.getByRole('searchbox', { name: '搜索候选' }).fill('记录3')
    await read.getByRole('button', { name: '搜索', exact: true }).press('Enter')
    await read.getByRole('checkbox', { name: '记录3' }).press('Space')
    await read.getByRole('button', { name: '添加条件（且）' }).press('Enter')
    await read.getByRole('combobox', { name: '条件 2' }).selectOption('sample_a.record.created_between')
    await read.getByLabel(/数据开始/).fill('2026-01-01T08:00')
    await read.getByLabel(/数据截止/).fill('2026-02-01T08:00')
    await preview(admin)
  }
  if (installed.b) {
    await select(admin, '条目操作')
    const read = admin.getByRole('group', { name: 'sample_b.entry.read' })
    const write = admin.getByRole('group', { name: 'sample_b.entry.update' })
    await levelAndScore(read)
    await read.getByRole('button', { name: '添加条件组（或）' }).click()
    await read.getByRole('combobox', { name: '条件 1' }).last().selectOption('sample_b.entry.by_level')
    await read.getByRole('radio', { name: 'L2' }).last().check()
    await read.getByRole('button', { name: '添加条件（且）' }).last().click()
    await read.getByRole('combobox', { name: '条件 2' }).last().selectOption('sample_b.entry.by_attribute')
    await read.getByRole('combobox', { name: 'by_attribute' }).selectOption('red')
    await levelAndScore(write)
    await write.getByRole('button', { name: '添加条件（且）' }).click()
    await write.getByRole('combobox', { name: '条件 3' }).selectOption('sample_b.entry.by_attribute')
    await write.getByRole('combobox', { name: 'by_attribute' }).selectOption('red')
    await screenshot(admin, engine + '-editor')
    await preview(admin)
  }
  if (phase === 'F4') await test.step('模块退役后托管角色只读，失效动作无需手动补配', async () => {
    await navigate(admin, '角色管理')
    await field(admin, '角色名称').fill('超级管理员')
    await button(admin, '查询').click()
    await admin.getByRole('link', { name: '超级管理员', exact: true }).click()
    await expect(admin.getByText(/已随目录停用/)).toContainText('sample_a.record.read')
    await expect(admin.getByText(/保存当前有效权限/)).toHaveCount(0)
    await expect(button(admin, '预览影响')).toHaveCount(0)
  })
  if (installed.a) await test.step('UI03 UI11 · 跨页读取 101 个独立权限，核对 100 项上限和三种视口', async () => {
    await navigate(admin, '角色管理')
    await field(admin, '角色名称').fill('第二段记录')
    await button(admin, '查询').click()
    await admin.getByRole('link', { name: '第二段记录', exact: true }).click()
    await field(admin, '权限模块').selectOption('sample_a')
    await field(admin, '搜索权限').fill('op_')
    const actions = admin.getByRole('checkbox', { name: /^sample_a\.record\.op_\d{3}$/ })
    await expect(actions).toHaveCount(101)
    await expect(heading(admin, '功能权限 · 已选 1 项')).toBeVisible()
    for (let i = 0; i < 99; i++) await actions.nth(i).press('Space')
    await field(admin, '变更事由').fill('核对数量边界')
    await expect(heading(admin, '功能权限 · 已选 100 项')).toBeVisible()
    await expect(button(admin, '预览影响')).toBeEnabled()
    await actions.last().press('Space')
    await expect(button(admin, '预览影响')).toBeDisabled()
    for (const [width, height] of [[1440, 900], [1280, 720], [390, 844]] as const) {
      await admin.setViewportSize({ width, height })
      await admin.getByText('每个角色最多 100 项权限。').scrollIntoViewIfNeeded()
      await expect(button(admin, '预览影响')).toBeVisible()
      expect(await admin.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true)
      await screenshot(admin, engine + '-permissions-' + width)
    }
    await admin.getByRole('link', { name: '返回角色列表' }).click()
    await button(admin, '放弃修改').click()
    await expect(field(admin, '角色名称')).toHaveValue('第二段记录')
    expect(samples.some(r => r.operation && r.endpoint.startsWith('/api/v1/roles/'))).toBe(false)
  })
  expect(samples.some(r => r.operation && r.endpoint.startsWith('/api/v1/grants'))).toBe(false)
  expect(errors).toHaveLength(0)
  await Promise.all([user.close(), admin.close()])
})

async function verifyEmbedded(page: Page) {
  const requested: string[] = []
  page.on('request', r => { if (r.url().endsWith('/api/sample_b/v1/entries')) requested.push('read') })
  await button(page, '检查内嵌列表').click()
  const list = (width: number) => page.getByRole('region', { name: '内嵌 ' + width })
  for (const [width, mode] of [[960, 'full'], [720, 'compact'], [520, 'cards']] as const) {
    await expect(list(width).locator('[data-list-mode]')).toHaveAttribute('data-list-mode', mode)
  }
  const parent = list(960)
  const search = parent.getByRole('searchbox')
  await search.fill('B2')
  await search.press('Enter')
  await expect(parent.locator('[data-record-key]')).toHaveCount(1)
  await parent.getByRole('checkbox', { name: '选择 B2' }).check()
  for (const width of [959, 960, 961, 897, 896, 895, 641, 640, 639, 520, 720, 960]) {
    await parent.evaluate((el, w) => { el.style.width = w + 'px' }, width)
    await expect(parent.locator('[data-list-mode]')).toHaveAttribute('data-list-mode', width < 640 ? 'cards' : width < 896 ? 'compact' : 'full')
    await expect(parent.getByRole('checkbox', { name: '选择 B2' })).toBeChecked()
    await expect(search).toHaveValue('B2')
    await expect(list(720).getByRole('searchbox')).toHaveValue('')
    await expect(list(520).getByRole('checkbox', { name: '选择 B2' })).not.toBeChecked()
    await expect(list(520).getByRole('listitem')).toHaveCount(3)
  }
  const compare = page.getByRole('region', { name: '条目对照' })
  await expect(page.getByText('可向右滚动查看更多列')).toBeVisible()
  await compare.focus()
  await compare.press('ArrowRight')
  await expect(page.getByText('可向左右滚动查看更多列')).toBeVisible()
  await compare.evaluate(el => { el.scrollLeft = el.scrollWidth })
  await expect(page.getByText('可向左滚动查看更多列')).toBeVisible()
  await page.getByRole('region', { name: '宽表样例' }).evaluate(el => { el.style.width = '100%' })
  await expect(page.getByText(/滚动查看更多列/)).toHaveCount(0)
  expect(requested).toEqual([])
}
