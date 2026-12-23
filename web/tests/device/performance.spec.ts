import { test, expect, type Request } from '@playwright/test'
import { button, db, field, heading } from '../e2e/ui'
import { record } from '../isolated'
import { enter, path, prefix, preview, result, rows, search } from './controls'

test.afterAll(async () => { await db.end() })

test('V10 性能 · 确认至可核对最终结果', async ({ page }) => {
  test.setTimeout(300000)
  const load = process.env.STONE_LOAD ?? 'idle'
  expect(['idle', 'busy']).toContain(load)
  const segments = new Map<Request, number>()
  const stats: { path: string; elapsed: number; status: number }[] = []
  page.on('request', req => {
    if (req.url().includes(prefix)) segments.set(req, performance.now())
  })
  page.on('response', response => {
    const start = segments.get(response.request())
    if (!start) return
    const path = new URL(response.url()).pathname.slice(prefix.length)
    const elapsed = Math.round(performance.now() - start)
    const status = response.status()
    record('device-segments', { load, path, elapsed, status })
    stats.push({ path, elapsed, status })
    segments.delete(response.request())
  })
  async function measure(name: string, success: number, limitMs: number, action: string) {
    const start = performance.now()
    await button(page, action).click()
    if (name === 'export') {
      await expect(heading(page, '导出任务 · 可下载')).toBeVisible({ timeout: limitMs + 10000 })
      await expect(page.getByRole('dialog').getByText(String(success), { exact: true })).toBeVisible()
    } else await result(page, success, success, limitMs + 10000)
    const elapsed = Math.round(performance.now() - start)
    record('device-performance', { load, name, elapsed, success, limitMs })
    expect(elapsed).toBeLessThanOrEqual(limitMs)
    expect(stats.every(v => v.status === 200)).toBe(true)
  }

  await enter(page)
  await test.step('200 台启用 · 两页全选', async () => {
    await search(page, load + 'V10-enable')
    await expect(page.getByText('共 200 条', { exact: true })).toBeVisible()
    await field(page, '每页条数').selectOption('100')
    await expect(rows(page)).toHaveCount(100)
    await field(page, '全选本页').check()
    await button(page, '下一页').click()
    await expect(page.getByText('第 2 / 2 页', { exact: true })).toBeVisible()
    await expect(rows(page)).toHaveCount(100)
    await field(page, '全选本页').check()
    await expect(page.getByText(/共选 200 \/ 200/)).toBeVisible()
    await button(page, '批量启用').click()
    await preview(page, '启用')
    await measure('enable', 200, 30000, '确认启用')
    expect(stats.filter(r => r.path === 'items/enable').length).toBeGreaterThanOrEqual(10)
  })
  await test.step('1,000 行导入', async () => {
    await page.goto(path)
    await button(page, '导入').click()
    await page.locator('input[type=file]').setInputFiles('/fixture/' + load + '-import.xlsx')
    await preview(page, '导入')
    await measure('import', 1000, 120000, '确认导入')
    expect(stats.filter(r => r.path === 'import/confirm').length).toBeGreaterThanOrEqual(50)
  })
  await test.step('10,000 行导出', async () => {
    await page.goto(path)
    await search(page, load + 'V10-export')
    await expect(page.getByText('共 10000 条', { exact: true })).toBeVisible()
    await button(page, '导出所有匹配项').click()
    await button(page, '预检导出').click()
    await expect(button(page, '确认导出 10000 台')).toBeEnabled()
    await measure('export', 10000, 60000, '确认导出 10000 台')
  })
})

