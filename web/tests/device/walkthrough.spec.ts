import { join } from 'node:path'
import { test, expect } from '@playwright/test'
import { button, heading } from '../e2e/ui'
import { record } from '../isolated'
import { enter, prefix, row, rows } from './controls'
import { downloadHistory } from './walkthrough-manual'
import { splitAndCheck } from './walkthrough-catalog'

test('V05现场 · 张三按两个组的并集导出，李工下载第一版，分类员细分', async ({ page, browser, browserName }) => {
  await enter(page, 'fieldzhang')
  await expect(rows(page)).toHaveCount(5)
  await page.locator('.filter-submit button[aria-expanded]').click()
  for (const group of ['野外观测站 A', '实验室 B']) {
    await page.getByRole('checkbox', { name: group, exact: true }).check()
  }
  const list = page.waitForResponse(r => r.url().endsWith(prefix + 'items/list') && r.request().postDataJSON().filter.groupIds?.length === 2)
  await button(page, '查询').click()
  const response = await (await list).json()
  expect(response.total).toBe('5')
  for (let n = 1; n <= 5; n++) await expect(row(page, 'SPEC-D' + n)).toHaveCount(1)
  await button(page, '导出所有匹配项').click()
  await button(page, '预检导出').click()
  await button(page, '确认导出 3 台').click()
  await expect(heading(page, '导出任务 · 可下载')).toBeVisible()
  const saved = page.waitForEvent('download')
  await button(page, '下载文件').click()
  const file = await saved
  await file.saveAs(join(process.env.EVIDENCE_DIR!, 'walkthrough.xlsx'))
  expect(await file.failure()).toBeNull()
  record('walkthrough', { browserName, actor: 'fieldzhang', total: Number(response.total), submitted: 3 })
  await downloadHistory(browser)
  await splitAndCheck(browser)
})
