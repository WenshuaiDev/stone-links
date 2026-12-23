import { test, expect, type Page } from '@playwright/test'
import { join } from 'node:path'
import { button, field, heading, nav, navigate } from '../e2e/ui'
import { dialog, enter, prefix, row, rows, search } from './controls'

// These panels contain only generated sample labels and a synthetic manual.
async function screenshot(page: Page, name: string) {
  if (process.env.EVIDENCE_DIR) await page.screenshot({
    path: join(process.env.EVIDENCE_DIR, name + '.png'),
    mask: [page.locator('input[type=password], input[type=email]')],
  })
}
async function selectModel(page: Page, manufacturerCode: string) {
  const list = dialog(page).getByRole('combobox', { name: '设备型号', exact: true })
  const choice = list.locator('option').filter({ hasText: manufacturerCode })
  await expect(choice).toHaveCount(1)
  await list.selectOption(await choice.getAttribute('value') ?? '')
  await expect(dialog(page)).toContainText(manufacturerCode)
}
async function detail(page: Page, code: string) {
  await row(page, code).getByRole('button', { name: '详情' }).click()
  await expect(heading(page, '设备详情')).toBeVisible()
}
async function exit(page: Page) {
  await page.keyboard.press('Escape')
  await expect(dialog(page)).toHaveCount(0)
}

test('V05 V06 七台设备 · 张三仅经授权设备预览、补关联、取消更正及范围隔离', async ({ page }, info) => {
  const requests: string[] = []
  page.on('request', r => { if (r.url().includes(prefix)) requests.push(new URL(r.url()).pathname.slice(prefix.length)) })
  await enter(page, 'fieldzhang')
  await expect(rows(page)).toHaveCount(5)
  for (const tab of ['设备类型', '设备型号', '设备分组']) await expect(nav(page, tab)).toHaveCount(0)
  await search(page, 'VW-800')
  await expect(rows(page)).toHaveCount(4)
  await expect(page.getByText(/当前筛选.*待启用 1.*已启用 1.*已停用 1.*已退役 1/)).toBeVisible()
  await detail(page, 'SPEC-D2')
  await expect(dialog(page)).toContainText('振弦式')
  await expect(dialog(page)).toContainText('现场手册')
  await expect(button(page, '下载')).toHaveCount(0)
  await expect(button(page, '版本历史')).toHaveCount(0)
  await button(page, '预览').click()
  await button(page, '查看预览').click()
  await expect(page.getByRole('img', { name: /现场手册 第 1 页/ })).toBeVisible()
  await screenshot(page, 'device-current-manual-' + info.project.name)
  await page.keyboard.press('Escape')
  await expect(dialog(page)).toHaveCount(1)
  await exit(page)
  await detail(page, 'SPEC-D5')
  await expect(dialog(page)).toContainText('退役时型号')
  await expect(dialog(page)).not.toContainText('振弦式')
  await exit(page)
  await detail(page, 'SPEC-D3')
  await expect(button(page, '更正型号')).toHaveCount(0)
  await exit(page)
  await search(page, 'SPEC-D4')
  await detail(page, 'SPEC-D4')
  await button(page, '补关联型号').click()
  await button(page, '按类型树筛型号').click()
  for (const branch of ['传感器', '应变传感器', '振弦式']) await button(page, '进入类型 ' + branch).click()
  await expect(dialog(page).getByRole('combobox', { name: '设备型号', exact: true }).locator('option')).toHaveCount(2)
  await selectModel(page, 'VW-800')
  await page.setViewportSize({ width: 360, height: 780 })
  await expect.poll(() => page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true)
  await button(page, '预检关联').press('Enter')
  await expect(dialog(page)).toContainText('现场待核实')
  await expect(button(page, '确认补关联型号')).toBeDisabled()
  await field(page, '已核对类型和厂商差异').press('Space')
  await screenshot(page, 'device-bind-mobile-' + info.project.name)
  await button(page, '确认补关联型号').click()
  await button(page, '查看详情').click()
  await expect(dialog(page)).toContainText('VW-800')
  await expect(dialog(page)).toContainText('野外观测站 A')
  await exit(page)
  await page.setViewportSize({ width: 1360, height: 900 })
  await search(page, 'SPEC-D1')
  await detail(page, 'SPEC-D1')
  await button(page, '更正型号').click()
  await selectModel(page, 'RS-20')
  await field(page, '办理事由（必填）').fill('现场比对')
  await button(page, '预检关联').click()
  await expect(heading(page, '核对变更')).toBeVisible()
  await expect(dialog(page)).toContainText('电阻式')
  await page.keyboard.press('Escape')
  await button(page, '放弃修改').click()
  await detail(page, 'SPEC-D1')
  await expect(dialog(page)).toContainText('VW-800')
  expect(requests.filter(p => p === 'links/bind')).toHaveLength(1)
  expect(requests.filter(p => /^(types|models)\//.test(p) || p === 'links/replace')).toEqual([])
})

test('V05 U02 U04 U08 · 按型号登记、只读自动字段及解除后独立编辑', async ({ page }) => {
  await enter(page)
  await button(page, '登记设备').click()
  await field(page, '设备编码').fill('LINK-UI')
  await field(page, '设备名称').fill('浏览器型号登记')
  await field(page, '设备厂商').fill('暂记厂商')
  await field(page, '按型号登记').check()
  await selectModel(page, 'MC-3200')
  await expect(field(page, '设备厂商')).toHaveValue('丙厂')
  await expect(field(page, '设备厂商')).toHaveAttribute('readonly', '')
  await field(page, '直接选择类型').check()
  await expect(field(page, '设备厂商')).toHaveValue('暂记厂商')
  await field(page, '按型号登记').check()
  await selectModel(page, 'MC-3200')
  await button(page, '预检资料').click()
  await button(page, '确认保存').click()
  await button(page, '查看详情').click()
  await button(page, '解除关联').click()
  await field(page, '办理事由（必填）').fill('取消错误关联')
  await button(page, '预检关联').click()
  await button(page, '确认解除关联').click()
  await button(page, '查看详情').click()
  await expect(dialog(page)).toContainText('未关联')
  await button(page, '编辑').last().click()
  await expect(field(page, '设备厂商')).toHaveValue('丙厂')
  await expect(field(page, '设备厂商')).toBeEditable()
})

test('T12 U11 · 含中英文逗号的厂商在类型汇总与台账逐项一致', async ({ page }) => {
  await enter(page)
  const manufacturer = 'Alpha, Inc.，仪器厂'
  await navigate(page, '设备类型')
  await page.getByRole('treeitem', { name: '计', exact: true }).click()
  const details = page.waitForResponse(r => r.url().includes(prefix + 'types/detail?') && r.url().includes('manufacturer='))
  await page.getByRole('combobox', { name: '筛选厂商' }).selectOption({ label: manufacturer })
  expect((await (await details).json()).devices.total).toBe('1')
  const next = page.waitForResponse(r => r.url().endsWith(prefix + 'items/list'))
  await button(page, '查看可见设备').click()
  const list = await next
  expect(list.request().postDataJSON().filter.manufacturers).toEqual([manufacturer])
  expect((await list.json()).total).toBe('1')
  await expect(row(page, 'FULL-MAKER')).toHaveCount(1)
})

test('V04 N40 · 登记类型按完整路径区分长前缀相同的兄弟', async ({ page }) => {
  await enter(page)
  await button(page, '登记设备').click()
  const path = '根'.repeat(40) + '/' + '子'.repeat(40)
  const next = page.waitForResponse(r => r.url().endsWith(prefix + 'choices/create') && !!r.request().postDataJSON().pathQuery)
  await dialog(page).getByRole('searchbox', { name: '搜索设备类型' }).fill(path)
  const choices = await next
  expect(choices.request().postDataJSON().pathQuery).toBe(path)
  expect((await choices.json()).total).toBe('1')
  await expect(dialog(page).getByRole('combobox', { name: '设备类型', exact: true }).locator('option')).toHaveCount(2)
})
