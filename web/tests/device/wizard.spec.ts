import { test, expect, type Page } from '@playwright/test'
import { button, device, field, heading, review } from '../e2e/ui'
import { isolated } from '../isolated'
import { dialog, enter, prefix, preview, result, row, rows, search } from './controls'
import { begin, finish, identity, scope, section } from './grants'

const { db } = isolated()
test.afterAll(async () => { await db.end() })

test('W03 · 21 台跨页勾选、分段办理暂停、重新核对和筛选清理', async ({ page }) => {
  await enter(page)
  let pause!: () => void
  const paused = new Promise<void>(ok => { pause = ok })
  await page.route('**' + prefix + 'import/confirm', async route => {
    const response = await route.fetch()
    await paused
    await route.fulfill({ response })
  }, { times: 1 })
  await button(page, '导入').click()
  await page.locator('input[type=file]').setInputFiles('/fixture/paging.xlsx')
  await preview(page, '导入')
  await button(page, '确认导入').click()
  await button(page, '本段完成后暂停').click()
  pause()
  await expect(heading(page, '办理尚未完成')).toBeVisible()
  await expect(dialog(page)).toContainText('未执行 1')
  await button(page, '继续未执行的项目').click()
  await result(page, 21)
  await page.keyboard.press('Escape')
  await search(page, 'UI-PAGE')
  await expect(rows(page)).toHaveCount(20)
  await field(page, '全选本页').check()
  await button(page, '下一页').click()
  await expect(rows(page)).toHaveCount(1)
  await field(page, '全选本页').check()
  await expect(page.getByText(/本页已选 1，共选 21/)).toBeVisible()
  await page.setViewportSize({ width: 375, height: 812 })
  await button(page, '查看已选').click()
  await expect(page.getByRole('button', { name: /^移除 PG-/ })).toHaveCount(21)
  await page.setViewportSize({ width: 812, height: 375 })
  await expect(page.getByText(/本页已选 1，共选 21/)).toBeVisible()
  await page.setViewportSize({ width: 1440, height: 900 })
  await button(page, '重置').click()
  await expect(heading(page, '更换筛选并清空选择？')).toBeVisible()
  await button(page, '取消').click()
  await expect(page.getByText('第 2 / 2 页')).toBeVisible()
  await button(page, '重置').click()
  await button(page, '清空并查询').click()
  await expect(button(page, '查看已选')).toHaveCount(0)
  await expect(rows(page)).toHaveCount(20)
})

test('W06 · 候选列表撑开前一项后，后续范围选择仍可操作', async ({ page }) => {
  await identity(page, 'devgrant', '/system/grants/new')
  await begin(page, 'devzhang', '设备资料员')
  await scope(page, 'read', 'by_group', ['野外观测站', '实验室'])
  for (const [action, label] of [['update', '野外观测站'], ['export', '实验室']] as const) {
    const select = section(page, 'device.item.' + action).getByRole('combobox', { name: '条件 1' })
    await expect(select).toBeVisible()
    await scope(page, action, 'by_group', [label])
    await expect(select).toHaveValue('device.item.by_group')
  }
})

test('W06 · 角色维护、普通创建候选、跨页选择及逐动作授权', async ({ page, browser }) => {
  await identity(page, 'devrole', '/system/roles')
  await button(page, '新增角色').click()
  await dialog(page).getByLabel('角色名称', { exact: true }).fill('浏览器资料员')
  await button(page, '保存角色').click()
  await expect(heading(page, '角色详情')).toBeVisible()
  await field(page, '权限模块').selectOption('device')
  await page.getByRole('checkbox', { name: 'device.item.update', exact: true }).press('Space')
  await button(page, '确认联动').click()
  await expect(page.getByRole('checkbox', { name: 'device.item.read', exact: true })).toBeChecked()
  await page.getByRole('checkbox', { name: 'device.item.export', exact: true }).check()
  await field(page, '变更事由').fill('分离角色维护与授权职责')
  await review(page)
  await expect(page.getByText('功能权限已更新', { exact: true })).toBeVisible()
  const author = await device(browser)
  const unexpected: string[] = []
  author.on('request', r => { if (r.url().includes(prefix)) unexpected.push(new URL(r.url()).pathname) })
  await identity(author, 'devgrant', '/system/grants/new')
  await begin(author, 'devcreate', '浏览器资料员')
  const read = await scope(author, 'read', 'by_id')
  const candidates = read.getByRole('checkbox')
  await expect(candidates).toHaveCount(20)
  await candidates.first().check()
  await read.getByRole('button', { name: '下一页' }).click()
  await expect(read.getByText('第 2 / 2 页')).toBeVisible()
  await candidates.first().check()
  await expect(read.getByRole('button', { name: /^移除 .* · / })).toHaveCount(2)
  await button(author, '上一步').click()
  await button(author, '下一步，配置范围').click()
  await expect(read.getByRole('button', { name: /^移除 .* · / })).toHaveCount(2)
  await read.getByRole('combobox', { name: '条件 1' }).selectOption('device.item.by_group')
  await expect(read).toContainText('包含今后入组设备')
  for (const name of ['野外观测站', '实验室']) await read.getByRole('checkbox', { name, exact: true }).check()
  await scope(author, 'update', 'by_group', ['野外观测站'])
  await scope(author, 'export', 'by_group', ['实验室'])
  await finish(author, false)
  expect(unexpected).toEqual([])
  await author.close()
})

for (const user of ['devinspect', 'devsimulate']) {
  test('W06 · 检查意图独立于设备操作资格 ' + user, async ({ page }) => {
    const calls: string[] = []
    page.on('request', req => calls.push(new URL(req.url()).pathname))
    await identity(page, user, '/system/grants/inspect')
    const actor = page.getByRole('searchbox', { name: '搜索主体' })
    await actor.fill('devzhang')
    await actor.press('Enter')
    await page.getByRole('radio', { name: /devzhang/ }).check()
    if (user === 'devinspect') {
      await expect(page.getByText('device.item.update', { exact: true })).toBeVisible()
      await expect(button(page, '模拟检查')).toHaveCount(0)
    } else {
      const ids = await db.query("select id,device_code from devices where device_code in ('CJ-001','YB-002') and deleted_at is null")
      expect(ids.rowCount).toBe(2)
      await page.getByRole('combobox', { name: '检查操作' }).selectOption('device.item.update')
      for (const { id, device_code } of ids.rows) {
        await field(page, '目标 ID').fill(id)
        await button(page, '模拟检查').click()
        await expect(heading(page, device_code === 'CJ-001' ? '允许执行' : '拒绝执行')).toBeVisible()
      }
      expect(calls.some(path => path.endsWith('/effective-permissions'))).toBe(false)
    }
    expect(calls.some(path => path.startsWith(prefix))).toBe(false)
  })
}

test('W06 · 重新打开授权时按原编号查回改名或失效的候选', async ({ page, browser }) => {
  await identity(page, 'admin', '/system/grants/new')
  const maintainer = await device(browser)
  await enter(maintainer)
  await button(maintainer, '设备分组').click()
  await button(maintainer, '新建分组').click()
  await dialog(maintainer).getByLabel('分组名称', { exact: true }).fill('测试候选')
  await button(maintainer, '保存分组').click()
  await button(maintainer, '完成').click()
  await begin(page, 'devregister', '岗位台账查阅')
  await scope(page, 'read', 'by_group', ['测试候选'])
  const grant = await finish(page)
  await maintainer.reload()
  await button(maintainer, '设备分组').click()
  await row(maintainer, '测试候选').getByRole('button', { name: '编辑' }).click()
  await dialog(maintainer).getByLabel('分组名称', { exact: true }).fill('改名后候选')
  await button(maintainer, '保存分组').click()
  await button(maintainer, '完成').click()
  async function edit(tab: Page) {
    await tab.goto(grant + '/edit')
    await tab.getByRole('radio', { name: /重新确认完整角色/ }).check()
    await button(tab, '下一步，配置范围').click()
    return section(tab, 'device.item.read')
  }
  await expect((await edit(page)).getByRole('button', { name: '移除 改名后候选' })).toBeVisible()
  await button(maintainer, '更多操作 改名后候选').click()
  await button(maintainer, '删除空组').click()
  await button(maintainer, '核对删除影响').click()
  await button(maintainer, '确认删除空组').click()
  await expect(heading(maintainer, '分组已删除')).toBeVisible()
  const fresh = await page.context().newPage()
  await expect(await edit(fresh)).toContainText('候选已失效')
  await fresh.close()
  await maintainer.close()
})

