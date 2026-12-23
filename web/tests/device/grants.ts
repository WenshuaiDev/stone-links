import { expect, type Page } from '@playwright/test'
import { adminPassword, button, field, heading, login, nav, review } from '../e2e/ui'

export const section = (page: Page, name: string) => page.getByRole('group', { name, exact: true })
export async function identity(page: Page, user: string, path: string) {
  await page.goto(path)
  await login(page, user, adminPassword)
  await expect(nav(page, '设备管理')).toHaveCount(user === 'admin' ? 1 : 0)
}
export async function begin(page: Page, username: string, role: string) {
  await page.goto('/system/grants/new')
  const search = page.getByRole('searchbox', { name: '搜索主体' })
  await search.fill(username)
  await search.press('Enter')
  await page.getByRole('checkbox', { name: new RegExp(username) }).check()
  await button(page, '下一步，选择角色').click()
  const input = page.getByRole('searchbox', { name: '搜索角色' })
  await input.fill(role)
  await input.press('Enter')
  await page.getByRole('radio', { name: role, exact: true }).check()
  await button(page, '下一步，配置范围').click()
}
export async function scope(page: Page, action: string, kind: string, values: string[] = []) {
  const group = section(page, 'device.item.' + action)
  const select = group.getByRole('combobox', { name: '条件 1' })
  await select.selectOption('device.item.' + kind)
  await expect(select.locator('option[value="device.item.target_groups"]')).toHaveCount(0)
  for (const label of values) {
    if (kind === 'by_id') {
      const search = group.getByRole('searchbox', { name: '搜索候选' })
      await search.fill(label)
      await search.press('Enter')
    }
    await group.getByRole('checkbox', kind === 'by_group' ? { name: label, exact: true } : { name: new RegExp(label) }).check()
  }
  return group
}
export async function finish(page: Page, read = true) {
  await field(page, '变更事由').fill('设备台账授权复核')
  await button(page, '下一步，核对授权').click()
  await review(page)
  await expect(heading(page, read ? '授权详情' : '工作台')).toBeVisible()
  return new URL(page.url()).pathname
}
export async function revoke(page: Page, path: string) {
  await page.goto(path)
  await button(page, '撤销').click()
  await page.getByRole('dialog').getByLabel('变更事由').fill('核验后撤销')
  await review(page)
  await expect(page.getByRole('dialog')).toHaveCount(0)
}
export async function membership(page: Page, user: string, pairs: [string, string[]][]) {
  await begin(page, user, '受控成员维护')
  await scope(page, 'read', 'all')
  const group = section(page, 'device.membership.manage')
  const targets = group.getByRole('combobox', { name: /目标组/ })
  const devices = group.getByRole('combobox', { name: /设备范围/ })
  for (const [index, [target, codes]] of pairs.entries()) {
    if (index) await group.getByRole('button', { name: '添加条件组（或）' }).click()
    await targets.nth(index).selectOption('device.item.target_groups')
    await expect(targets.nth(index).locator('option[value="device.item.all_target_groups"]')).toHaveCount(0)
    await devices.nth(index).selectOption('device.item.by_id')
    const targetGroup = group.locator('[data-slot-name="目标组"]').nth(index)
    const items = group.locator('[data-slot-name="设备范围"]').nth(index)
    await targetGroup.getByRole('checkbox', { name: target, exact: true }).check()
    for (const code of codes) {
      const search = items.getByRole('searchbox', { name: '搜索候选' })
      await search.fill(code)
      await search.press('Enter')
      await items.getByRole('checkbox', { name: new RegExp(code) }).check()
    }
  }
  await expect(targets).toHaveCount(pairs.length)
  await expect(devices).toHaveCount(pairs.length)
  return finish(page)
}

