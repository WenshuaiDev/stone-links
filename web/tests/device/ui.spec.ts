import { test, expect, type Download, type Page } from '@playwright/test'
import { adminPassword, button, device, field, heading, login, nav, screenshot, navigate } from '../e2e/ui'
import { record } from '../isolated'
import { dialog, enter, path, prefix, preview, result, row, rows, search } from './controls'

const mobile = { width: 390, height: 844 }
const desktop = { width: 1440, height: 900 }
async function fits(page: Page) {
  await expect.poll(() => page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true)
}
async function rotate(page: Page) {
  for (const size of [mobile, { width: mobile.height, height: mobile.width }, mobile, desktop]) {
    await page.setViewportSize(size)
    await fits(page)
  }
}
async function close(page: Page) {
  await page.keyboard.press('Escape')
  await expect(dialog(page)).toHaveCount(0)
}
async function workbook(file: Promise<Download>) {
  const download = await file
  expect(await download.failure()).toBeNull()
  const stream = await download.createReadStream()
  const parts: Buffer[] = []
  for await (const block of stream) parts.push(block)
  const content = Buffer.concat(parts)
  expect(content.subarray(0, 4)).toEqual(Buffer.from([80, 75, 3, 4]))
  expect(content.includes('xl/workbook.xml')).toBe(true)
}

async function checkOrdinaryAccess(page: Page) {
  const calls: string[] = []
  page.on('request', req => { if (req.url().includes(prefix)) calls.push(new URL(req.url()).pathname) })
  await page.goto('/login')
  await login(page, 'devnone', adminPassword)
  await expect(heading(page, '工作台')).toBeVisible()
  await expect(page.locator('.entry[href="' + path + '"]')).toHaveCount(0)
  await page.goto(path)
  await expect(heading(page, '403 · 无权访问此页面')).toBeVisible()
  await expect(button(page, '设备管理')).toHaveCount(0)
  record('device-entry', { user: 'devnone', requests: calls.join(',') })
  expect(calls).toEqual([])
}

for (const user of ['admin', 'devread', 'devgroups', 'devcreate', 'devfull']) {
  test('W01 导航、回跳、直达及实际请求 · ' + user, async ({ page, browser }) => {
    const requests: string[] = []
    page.on('request', r => {
      const pathname = new URL(r.url()).pathname
      if (pathname.startsWith(prefix)) requests.push(pathname.slice(prefix.length))
    })
    if (user === 'admin') {
      const ordinary = await device(browser)
      try { await checkOrdinaryAccess(ordinary) } finally { await ordinary.close() }
    }
    await enter(page, user)
    await expect(button(page, '设备管理')).toBeVisible()
    const catalog = user === 'devfull' || user === 'admin'
    for (const label of ['设备类型', '设备型号']) await expect(nav(page, label)).toHaveCount(catalog ? 1 : 0)
    if (user === 'devcreate') {
      await expect(heading(page, '设备分组')).toBeVisible()
      await expect(page.getByRole('table')).toHaveCount(0)
      await button(page, '新建分组').click()
      await field(page, '分组名称').fill('浏览器建组')
      await button(page, '保存分组').click()
      await expect(heading(page, '空组已创建')).toBeVisible()
      await button(page, '完成').click()
      await button(page, '操作核对').click()
      await page.getByRole('button', { name: /^创建分组 · / }).click()
      await expect(dialog(page)).toContainText('办理结果')
      await close(page)
    } else if (user === 'devgroups') {
      await rows(page).filter({ has: page.getByText('野外观测站', { exact: true }) }).getByRole('button', { name: '详情' }).click()
      await expect(dialog(page)).toContainText('无设备查看权限')
      await expect(dialog(page)).not.toContainText('CJ-001')
      await close(page)
    } else {
      await expect(row(page, 'CJ-001')).toBeVisible()
      if (catalog) {
        await expect(button(page, '登记设备')).toBeVisible()
        await navigate(page, '设备分组')
        await expect(rows(page).filter({ has: page.getByText('实验室', { exact: true }) })).toBeVisible()
      } else {
        await expect(nav(page, '设备分组')).toHaveCount(0)
        await expect(button(page, '登记设备')).toHaveCount(0)
        await page.goto(path + '/groups')
        await expect(heading(page, '403 · 无权访问此页面')).toBeVisible()
        await page.goto(path + '/unknown')
        await expect(heading(page, '404 · 未找到页面')).toBeVisible()
      }
    }
    await page.goto('/')
    await expect(heading(page, '工作台')).toBeVisible()
    await expect(page.locator('.entry[href="' + path + '"]')).toHaveCount(1)
    const permitted: Record<string, string[]> = {
      admin: ['items/list', 'groups/list'], devread: ['items/list'], devgroups: ['groups/list', 'groups/detail'],
      devcreate: ['groups/create', 'groups/creation'], devfull: ['items/list', 'groups/list'],
    }
    record('device-entry', { user, requests: requests.join(',') })
    expect(requests).toEqual(permitted[user])
  })
}

test('W02 W03 · 台账断点、录入、修改、首次启用与历史', async ({ page }, info) => {
  const calls: string[] = []
  page.on('request', r => { if (r.url().includes(prefix)) calls.push(new URL(r.url()).pathname) })
  await enter(page)
  await expect(row(page, 'CJ-001')).toBeVisible()
  await test.step('四个实际容器宽度与横竖屏', async () => {
    const list = page.locator('.device-page .data-list')
    for (const width of [639, 640, 895, 896]) {
      await list.evaluate((el, w) => { el.style.width = w + 'px' }, width)
      const mode = width < 640 ? 'cards' : width < 896 ? 'compact' : 'full'
      await expect(list).toHaveAttribute('data-list-mode', mode)
      await expect(row(page, 'CJ-001').getByText('1 号采集器', { exact: true })).toBeVisible()
      await expect(list.getByText('CJ-001', { exact: true })).toBeVisible()
      await expect(row(page, 'CJ-001').getByText('待启用', { exact: true })).toBeVisible()
      await fits(page)
      await screenshot(page, 'device-' + info.project.name + '-' + width)
    }
    await list.evaluate(el => el.style.removeProperty('width'))
    await rotate(page)
    expect(calls).toHaveLength(1)
  })
  await test.step('登记预览、返回修改、缩放与单次提交', async () => {
    await button(page, '登记设备').click()
    await field(page, '设备名称').fill('长名称'.repeat(32))
    await field(page, '设备类型').selectOption({ label: '传感器' })
    await field(page, '设备编码').fill(' ui-register ')
    await rotate(page)
    await expect(field(page, '设备名称')).toHaveValue('长名称'.repeat(32))
    await button(page, '预检资料').click()
    await expect(heading(page, '核对资料')).toBeVisible()
    await expect(dialog(page)).toContainText('UI-REGISTER')
    await button(page, '返回修改').click()
    await field(page, '备注').fill('测'.repeat(500))
    await button(page, '预检资料').click()
    await expect(heading(page, '核对资料')).toBeVisible()
    const count = calls.length
    await rotate(page)
    expect(calls.length).toBe(count)
    await button(page, '确认保存').click()
    await expect(heading(page, '登记成功')).toBeVisible()
    await expect(dialog(page)).toContainText('待启用')
    await button(page, '返回台账').click()
    expect(calls.filter(c => c.endsWith('/register'))).toHaveLength(1)
  })
  await test.step('编辑与批量启用', async () => {
    await search(page, 'UI-REGISTER')
    await expect(rows(page)).toHaveCount(1)
    await row(page, 'UI-REGISTER').getByRole('button', { name: '编辑' }).click()
    await field(page, '设备厂商').fill('M0001')
    await rotate(page)
    await expect(field(page, '设备厂商')).toHaveValue('M0001')
    await button(page, '预检资料').click()
    await expect(dialog(page)).toContainText('M0001')
    await button(page, '确认保存').click()
    await expect(heading(page, '资料已更新')).toBeVisible()
    await button(page, '返回台账').click()
    await field(page, '选择 UI-REGISTER').check()
    await rotate(page)
    await expect(field(page, '选择 UI-REGISTER')).toBeChecked()
    await button(page, '批量启用').click()
    await preview(page, '启用')
    await expect(dialog(page)).toContainText('永久')
    await rotate(page)
    await expect(field(page, '已核对清单及影响')).toBeChecked()
    await button(page, '确认启用').click()
    await result(page, 1)
    await close(page)
    await expect(row(page, 'UI-REGISTER')).toContainText('已启用')
    await row(page, 'UI-REGISTER').getByRole('button', { name: '详情' }).click()
    await button(page, '操作历史').click()
    await expect(dialog(page)).toContainText('首次启用')
    await expect(dialog(page)).toContainText('M0001')
    await close(page)
    await expect(field(page, '关键词')).toHaveValue('UI-REGISTER')
  })
})

test('W05 · 手机键盘确认导入、下载失败报告、焦点恢复与成功项入组', async ({ page }) => {
  await enter(page)
  await page.setViewportSize(mobile)
  await button(page, '导入').press('Enter')
  const template = page.waitForEvent('download')
  await button(page, '下载导入模板').press('Enter')
  await workbook(template)
  await page.locator('input[type=file]').setInputFiles('/fixture/sample.xlsx')
  await button(page, '预检导入').press('Enter')
  await expect(dialog(page)).toContainText('第 3 行 · 失败')
  await expect(dialog(page)).toContainText('第 4 行 · 失败')
  await fits(page)
  await expect(button(page, '确认导入')).toBeDisabled()
  await field(page, '已核对清单及影响').press('Space')
  await button(page, '确认导入').press('Enter')
  await result(page, 3, 1)
  await field(page, '按结果筛选').press('Home')
  await field(page, '按结果筛选').press('ArrowDown')
  await expect(field(page, '按结果筛选')).toHaveValue('SUCCESS')
  await field(page, '按结果筛选').press('ArrowDown')
  await expect(field(page, '按结果筛选')).toHaveValue('FAILED')
  await expect(dialog(page).locator('.device-rows > li')).toHaveCount(2)
  const download = page.waitForEvent('download')
  await button(page, '下载失败清单').press('Enter')
  await workbook(download)
  await close(page)
  await expect(button(page, '导入')).toBeFocused()
  await button(page, '操作核对').press('Enter')
  await page.getByRole('button', { name: /^导入 · / }).press('Enter')
  await result(page, 3, 1)
  await field(page, '按结果筛选').press('ArrowDown')
  await dialog(page).getByLabel('选择 UI-01').press('Space')
  await page.getByRole('button', { name: '加入分组（1 / 200）' }).press('Enter')
  await dialog(page).getByRole('radio', { name: '空组' }).press('Space')
  await preview(page, '加入分组')
  await button(page, '确认加入分组').press('Enter')
  await result(page, 1)
  await close(page)
})

test('W07 · 张三显式缩小导出集合、被动轮询及文件交付', async ({ page }) => {
  const checks: (string | undefined)[] = []
  page.on('request', r => {
    if (r.url().includes(prefix + 'export/status')) checks.push(r.headers()['x-session-refresh'])
  })
  await enter(page, 'devzhang')
  await expect(rows(page)).toHaveCount(3)
  await expect(row(page, 'YB-002').getByRole('button', { name: '编辑' })).toHaveCount(0)
  await field(page, '全选本页').check()
  await button(page, '导出已选').click()
  await button(page, '预检导出').click()
  await expect(dialog(page).locator('li[data-failed=true]')).toContainText('1 号采集器')
  await button(page, '仅提交可导出的 2 台').click()
  await expect(heading(page, '导出任务 · 可下载')).toBeVisible()
  await expect.poll(() => checks.length).toBeGreaterThan(0)
  expect(checks.every(v => v === 'passive')).toBe(true)
  const file = page.waitForEvent('download')
  await button(page, '下载文件').click()
  await workbook(file)
  await expect(dialog(page)).toContainText('全部分段校验通过')
})

