import { test, expect, type Page } from '@playwright/test'
import { button, device as newPage, field } from '../e2e/ui'
import { record } from '../isolated'
import { dialog, enter, path, prefix, preview, result, row, rows, search } from './controls'

async function remove(owner: Page, group: string, items: number[]) {
  await owner.bringToFront()
  await owner.goto(path)
  await search(owner, 'SPEC-D')
  for (const n of items) await field(owner, '选择 SPEC-D' + n).check()
  await button(owner, '移出分组').click()
  await dialog(owner).getByRole('radio', { name: group, exact: true }).check()
  await preview(owner, '移出分组')
  await button(owner, '确认移出分组').click()
  await result(owner, items.length)
}

test('V05现场 · D2 移出两组，D1 重新查看，移除最后来源', async ({ page, browser, browserName }) => {
  const owner = await newPage(browser)
  const station = '野外观测站 A', lab = '实验室 B'
  try {
    await enter(owner)
    await enter(page, 'fieldzhang')
    await expect(rows(page)).toHaveCount(5)
    await search(page, '振弦式')
    await expect(rows(page)).toHaveCount(4)
    for (const n of [1, 2, 3, 4]) await expect(row(page, 'SPEC-D' + n)).toHaveCount(1)
    await page.goto(path)
    for (const n of [2, 1]) {
      const code = 'SPEC-D' + n
      const current = row(page, code)
      await current.getByRole('button', { name: '详情', exact: true }).click()
      const started = page.waitForResponse(r => r.url().endsWith(prefix + 'materials/preview-start'))
      await button(page, '预览').click()
      await button(page, '查看预览').click()
      const source = (await started).request().postDataJSON().source
      expect(source.sourceDeviceId).toBe(await current.getAttribute('data-record-key'))
      const image = page.locator('.material-page img')
      await expect(image).toBeVisible()
      const blob = await image.getAttribute('src')
      expect(blob).toMatch(/^blob:/)
      if (n === 2) {
        await remove(owner, station, [2, 4])
        await remove(owner, lab, [2, 3, 5])
      } else await remove(owner, station, [1])
      await page.bringToFront()
      await page.evaluate(() => window.dispatchEvent(new Event('focus')))
      await expect(dialog(page)).toHaveCount(0)
      await expect(page.getByText('现场手册')).toHaveCount(0)
      await expect(rows(page)).toHaveCount(n - 1)
      await expect.poll(() => page.evaluate(async address => {
        const old = new Image()
        old.src = address
        try { await old.decode(); return old.naturalWidth > 0 } catch { return false }
      }, blob!)).toBe(false)
      record('walkthrough-loss', { browserName, code, id: source.sourceDeviceId, remaining: n - 1, revoked: true })
    }
    await page.reload()
    await expect(rows(page)).toHaveCount(0)
    await expect(button(page, '预览')).toHaveCount(0)
  } finally {
    await owner.close()
  }
})

test('V05现场 · 放大到 300 台，交叠五台，独立型号权限不增加设备数', async ({ page, browserName }) => {
  const listing = page.waitForResponse(r => r.url().endsWith(prefix + 'items/list'))
  await enter(page, 'boundvisible')
  const { total, items, distribution } = await (await listing).json()
  expect(total).toBe('20')
  expect(distribution.pending).toBe('20')
  expect(new Set(items.map((d: { deviceId: string }) => d.deviceId)).size).toBe(20)
  await expect(rows(page)).toHaveCount(20)
  await button(page, '导出所有匹配项').click()
  await button(page, '预检导出').click()
  await expect(button(page, '确认导出 20 台')).toBeVisible()
  record('walkthrough-scale', { browserName, total, pending: distribution.pending, exportable: 20 })
})
