import { expect, type Page } from '@playwright/test'
import { adminPassword, button, field, heading, login } from '../e2e/ui'

export const path = '/extensions/device'
export const prefix = '/api/device/v1/'
export const rows = (page: Page) => page.locator('.device-page [data-record-key]')
export const row = (page: Page, code: string) => rows(page).filter({ hasText: code })
export const dialog = (page: Page) => page.getByRole('dialog')

export async function enter(page: Page, username = 'devfull') {
  await page.goto(path)
  await login(page, username, adminPassword)
  await expect(page.locator('main h1')).toHaveText(/^设备(台账|分组|型号|类型)$/)
  await expect(page).toHaveURL(new RegExp(path + '$'))
}

export async function search(page: Page, keyword: string) {
  await field(page, '关键词').fill(keyword)
  const done = page.waitForResponse(r => r.url().endsWith(prefix + 'items/list') &&
    r.request().postDataJSON().filter.keyword === keyword)
  await button(page, '查询').click()
  expect((await done).status()).toBe(200)
}

export async function preview(page: Page, action: string, confirm = true) {
  await button(page, '预检' + action).click()
  await expect(heading(page, '核对' + action + '清单')).toBeVisible()
  await expect(button(page, '确认' + action)).toBeDisabled()
  if (confirm) await field(page, action === '退役' ? '确认退役不可恢复且永久占用编码' : '已核对清单及影响').check()
}

export async function result(page: Page, total: number, success = total, timeout = 10000) {
  await expect(heading(page, '办理完成')).toBeVisible({ timeout })
  await expect(dialog(page)).toContainText('共 ' + total + ' 项 · 成功 ' + success + ' · 失败 ' + (total - success) + ' · 跳过 0')
}

