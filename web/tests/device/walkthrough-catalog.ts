import { expect, test, type Browser, type Page } from '@playwright/test'
import { button, device as newPage, field, heading, nav, navigate } from '../e2e/ui'
import { record } from '../isolated'
import { dialog, enter, prefix, row, rows } from './controls'

const parent = '传感器 / 应变传感器'
const vibrating = parent + ' / 振弦式'
const resistance = parent + ' / 电阻式'
const code = (n: number) => 'SPEC-D' + n

type Assignment = { name: string; modelId: string; childKey: string; after: string; affectedDevices?: string }
type Child = { childKey: string; typeId: string }
type Device = { deviceId: string; deviceCode: string; effectiveType: { pathNames: string[] } }

async function split(page: Page, engine: string) {
  await enter(page, 'fieldclass')
  await expect(nav(page, '设备台账')).toHaveCount(0)
  await page.getByRole('treeitem', { name: '传感器', exact: true }).click()
  await page.getByRole('treeitem', { name: '应变传感器', exact: true }).click()
  await expect(heading(page, '当前型号 · 2')).toBeVisible()
  await expect(button(page, '查看可见设备')).toHaveCount(0)
  await button(page, '细分类型').click()
  await field(page, '子类型名称').fill('振弦式')
  await button(page, '添加子节点').click()
  await field(page, '子类型名称').nth(1).fill('电阻式')
  await field(page, '细分事由').fill('按测量原理区分振弦和电阻设备')
  await button(page, '分配型号').click()
  await expect(dialog(page)).toContainText('未分配 2 个')
  await field(page, '全选本页').check()
  await dialog(page).getByRole('combobox', { name: '批量指定（2）' }).selectOption({ label: '振弦式' })
  const second = dialog(page).getByRole('listitem').filter({ hasText: 'RS-20' })
  await second.getByRole('combobox', { name: '分配到' }).selectOption({ label: '电阻式' })
  const preview = page.waitForResponse(r => r.url().endsWith(prefix + 'types/split-preview'))
  await button(page, '预览细分').click()
  const assignments: Assignment[] = (await (await preview).json()).preview.assignments
  expect(assignments).toHaveLength(2)
  for (const [name, path] of [['振弦应变计', vibrating], ['电阻应变计', resistance]] as const) {
    const item = assignments.find(a => a.name === name)
    expect(item?.after).toBe(path)
    expect(item?.affectedDevices).toBeUndefined()
    await expect(dialog(page).getByRole('listitem').filter({ hasText: name })).toContainText(path)
  }
  const confirmed = page.waitForResponse(r => r.url().endsWith(prefix + 'types/split'))
  await button(page, '确认提交').click()
  const response = await confirmed
  expect(response.status()).toBe(200)
  const { type, receipt, children } = await response.json()
  expect(children).toHaveLength(2)
  const types = new Map<string, string>([[parent, type.typeId]])
  for (const item of assignments) {
    const child = (children as Child[]).find(c => c.childKey === item.childKey)!
    types.set(item.after, child.typeId)
    record('walkthrough-catalog', { engine, account: 'fieldclass', operationId: receipt.operationId,
      modelId: item.modelId, typeId: child.typeId, path: item.after, request: response.headers()['x-request-id'] })
  }
  await expect(dialog(page)).toContainText('操作已完成')
  await button(page, '完成').click()
  return types
}

async function verifyTotals(page: Page, engine: string, types: Map<string, string>) {
  await enter(page)
  const original = new Map<string, string>()
  for (let i = 1; i <= 7; i++) {
    const id = await row(page, code(i)).getAttribute('data-record-key')
    expect(id).toBeTruthy()
    original.set(code(i), id!)
  }
  expect(new Set(original.values()).size).toBe(7)
  for (const [path, descendants, numbers] of [
    [parent, true, [1, 2, 3, 4, 5, 7]], [parent, false, [4, 5]],
    [vibrating, true, [1, 2, 3]], [resistance, true, [7]],
  ] as const) {
    await navigate(page, '设备类型')
    await field(page, '搜索类型或路径').fill(path)
    await button(page, path).click()
    if (!descendants) await field(page, '包含下级').uncheck()
    await expect(heading(page, '可见设备 · ' + numbers.length)).toBeVisible()
    const next = page.waitForResponse(r => r.url().endsWith(prefix + 'items/list'))
    await button(page, '查看可见设备').click()
    const response = await next
    expect(response.status()).toBe(200)
    const { filter } = response.request().postDataJSON()
    expect(filter.typeIds).toEqual([types.get(path)])
    expect(filter.includeDescendants).toBe(descendants)
    const { items, total }: { items: Device[]; total: string } = await response.json()
    expect(total).toBe(String(numbers.length))
    expect(items.map(d => d.deviceCode).sort()).toEqual(numbers.map(code))
    await expect(rows(page)).toHaveCount(numbers.length)
    for (const device of items) {
      const { deviceCode, deviceId } = device
      expect(deviceId).toBe(original.get(deviceCode))
      await expect(row(page, deviceCode)).toHaveAttribute('data-record-key', deviceId)
      const expected = deviceCode === code(7) ? resistance : [code(4), code(5)].includes(deviceCode) ? parent : vibrating
      expect(device.effectiveType.pathNames.join(' / ')).toBe(expected)
      record('walkthrough-catalog', { engine, account: 'devfull', path, descendants, total, deviceCode, deviceId,
        effectivePath: expected, request: response.headers()['x-request-id'] })
    }
  }
}

async function checkRestricted(page: Page, engine: string) {
  await enter(page, 'fieldzhang')
  await expect(rows(page)).toHaveCount(5)
  for (let i = 1; i <= 5; i++) await expect(row(page, code(i))).toHaveCount(1)
  await field(page, '关键词').fill('电阻式')
  const next = page.waitForResponse(r => r.url().endsWith(prefix + 'items/list') && r.request().postDataJSON().filter.keyword === '电阻式')
  await button(page, '查询').click()
  const response = await next
  expect(response.status()).toBe(200)
  const { items, total } = await response.json()
  expect(total).toBe('0')
  expect(items).toEqual([])
  await expect(rows(page)).toHaveCount(0)
  record('walkthrough-catalog', { engine, account: 'fieldzhang', path: resistance, total, request: response.headers()['x-request-id'] })
}

export async function splitAndCheck(browser: Browser) {
  const engine = browser.browserType().name()
  const visit = async <T>(action: (page: Page) => Promise<T>) => {
    const page = await newPage(browser)
    try {
      return await action(page)
    } finally {
      await page.close()
    }
  }
  const types = await test.step('分类员细分应变传感器并确认两款型号归属', () => visit(page => split(page, engine)))
  await test.step('核对员从四个类型汇总进入明细并逐 ID 核对', () => visit(page => verifyTotals(page, engine, types)))
  await test.step('张三搜索电阻式可见设备为零', () => visit(page => checkRestricted(page, engine)))
}
