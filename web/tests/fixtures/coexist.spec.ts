import { expect, test } from '@playwright/test'
import { adminPassword, db, heading, login, nav, button } from '../e2e/ui'

const phase = process.env.EXTENSION_PHASE
test.afterAll(() => db.end())
test('V03 · ' + phase + ' · 同号跨模块列表与入口', async ({ page }) => {
  await page.goto('/login')
  await login(page, 'devzhang', adminPassword)
  await expect(nav(page, '示例 A')).toBeVisible()
  await expect(nav(page, '示例 B')).toBeVisible()
  await expect(button(page, '设备管理')).toHaveCount(phase === 'installed' ? 1 : 0)
  await nav(page, '示例 A').click()
  await expect(page.getByText('同号记录', { exact: true })).toBeVisible()
  await nav(page, '示例 B').click()
  await expect(page.getByText('Fifth', { exact: true })).toBeVisible()
  await expect(page.getByText('Sixth', { exact: true })).toBeVisible()
  await expect(page.getByText('First', { exact: true })).toHaveCount(0)
  await page.goto('/extensions/device')
  if (phase === 'removed') await expect(heading(page, '404 · 未找到页面')).toBeVisible()
  if (phase === 'installed') await expect(heading(page, '设备台账')).toBeVisible()
  if (phase !== 'installed') await expect(heading(page, '设备台账')).toHaveCount(0)
})
