import { createHash, randomUUID } from 'node:crypto'
import { readFileSync } from 'node:fs'
import { expect, test, type Locator, type Page } from '@playwright/test'
import { button, field, heading, navigate } from '../e2e/ui'
import { isolated, record } from '../isolated'
import { enter, prefix, row } from './controls'

const rpc = prefix + 'materials/'
const pdf = '/fixture/material-preview.pdf'
const image = '/fixture/material-small.png'
const sha = (data: Buffer) => createHash('sha256').update(data).digest('hex')
const label = (name: string) => name + '-' + randomUUID().slice(0, 8)
const asset = (page: Page, title: string) => page.locator('.materials [data-record-key]').filter({ hasText: title })
const action = (root: Locator, name: string) => root.getByRole('button', { name, exact: true })
const panel = (page: Page) => page.getByRole('dialog').last()

async function library(page: Page) {
  await navigate(page, '设备型号')
  await field(page, '型号关键词').fill('MC-3200')
  await button(page, '查询').click()
  await action(row(page, 'MC-3200'), '详情').click()
  await button(page, '公共技术资料').click()
  await expect(button(page, '新增技术资料')).toBeVisible()
}
async function add(page: Page, title: string) {
  await button(page, '新增技术资料').click()
  await field(page, '资料标题').fill(title)
  await panel(page).getByLabel('版本标签', { exact: true }).fill('A')
}
async function upload(page: Page, path: string) {
  await field(page, '选择文件').setInputFiles(path)
  await button(page, '上传并校验').click()
  await expect(panel(page)).toContainText('可发布', { timeout: 30000 })
}
async function publish(page: Page, title: string) {
  await button(page, '预览变更').click()
  await expect(panel(page)).toContainText('变更影响所有关联此型号的设备')
  await button(page, '确认发布').click()
  await expect(panel(page)).toContainText('新修订已发布')
  await button(page, '返回资料列表').click()
  await expect(asset(page, title)).toHaveCount(1)
}
async function remove(page: Page, title: string) {
  await action(asset(page, title), '删除整份').click()
  await field(page, '删除事由').fill('核对后删除整份资料')
  await button(page, '核对删除影响').click()
  await expect(panel(page)).toContainText('版本记录')
  await button(page, '确认删除整份资料').click()
  await expect(panel(page)).toContainText('旧版也已停止交付')
  await button(page, '返回资料列表').click()
  await expect(asset(page, title)).toHaveCount(0)
}

test('H02 H06–H09 H12 H13 · 刷新后核对续传，发布两版，分页预览并校验历史原件', async ({ page, browserName }) => {
  const title = label('操作指南'), revised = label('新版手册')
  await enter(page)
  await library(page)
  await add(page, title)
  // Hold the second part before it reaches the server. Refresh ends the
  // request, so the user must inspect the task and re-select the same file.
  const route = '**' + rpc + 'upload-part'
  let interrupted = false
  const second = new Promise<void>(resolve => page.once('framenavigated', () => resolve()))
  await page.route(route, async request => {
    if (request.request().postDataJSON().part === 1) return request.continue()
    interrupted = true
    await second
    await request.abort().catch(() => undefined)
  })
  const begun = page.waitForResponse(r => r.url().endsWith(rpc + 'upload-begin'))
  await field(page, '选择文件').setInputFiles(pdf)
  await button(page, '上传并校验').click()
  const { upload: task } = await (await begun).json()
  await expect.poll(() => interrupted).toBe(true)
  await page.reload()
  await page.unroute(route)
  await library(page)
  await expect(asset(page, title)).toHaveCount(0)
  await add(page, title)
  await page.getByText('恢复本次登录的上传', { exact: true }).click()
  await field(page, '上传任务号').fill(task.uploadId)
  const status = page.waitForResponse(r => new URL(r.url()).pathname === rpc + 'upload-status')
  await button(page, '核对已上传内容').click()
  const response = await status
  expect((await response.json()).upload.nextPart).toBe(2)
  expect(response.request().headers()['x-session-refresh']).toBe('passive')
  await field(page, '选择文件').setInputFiles(pdf)
  await button(page, '核对并继续上传').click()
  await expect(panel(page)).toContainText('可发布', { timeout: 30000 })
  await publish(page, title)
  const open = action(asset(page, title), '预览')
  await open.focus()
  await page.keyboard.press('Enter')
  const first = page.waitForResponse(r => r.url().endsWith(rpc + 'preview-part'))
  await button(page, '查看预览').click()
  expect((await first).request().headers()['x-session-refresh']).toBe('passive')
  const img = page.locator('.material-page img')
  await expect(img).toBeVisible()
  await expect.poll(() => img.evaluate(el => (el as HTMLImageElement).naturalWidth)).toBeGreaterThan(0)
  await button(page, '下一页').click()
  await expect(img).toHaveAttribute('alt', title + ' 第 2 页')
  await button(page, '放大').click()
  await button(page, '旋转').click()
  await expect(img).toHaveAttribute('style', /90deg/)
  await button(page, '缩小').click()
  await button(page, '上一页').click()
  await expect(img).toHaveAttribute('alt', title + ' 第 1 页')
  await button(page, '取消预览').click()
  await expect(img).toHaveCount(0)
  await expect(panel(page)).toContainText('已取消，交付已关闭')
  await page.keyboard.press('Escape')
  await expect(open).toBeFocused()
  await action(asset(page, title), '编辑与替换').click()
  await field(page, '资料标题').fill(revised)
  await field(page, '变更说明').fill('复核设备使用说明')
  await publish(page, revised)
  await action(asset(page, revised), '版本历史').click()
  await expect(heading(page, '资料版本历史')).toBeVisible()
  const records = panel(page).locator('[data-record-key]')
  await expect(records).toHaveCount(2)
  await expect(records.first()).toContainText(revised)
  await expect(records.last()).toContainText(title)
  await action(records.last(), '下载').click()
  await expect(panel(page)).toContainText('修订 1（历史）')
  const file = page.waitForEvent('download')
  await button(page, '确认下载').click()
  const download = await file
  const parts: Buffer[] = []
  for await (const block of await download.createReadStream()) parts.push(block)
  const bytes = Buffer.concat(parts)
  expect(download.suggestedFilename()).toBe('material-preview.pdf')
  expect(sha(bytes)).toBe(sha(readFileSync(pdf)))
  await download.delete()
  await page.keyboard.press('Escape')
  await page.keyboard.press('Escape')
  await remove(page, revised)
  record('material-browser', { browserName, revisions: 2, pages: 2, resumedPart: 2, size: bytes.length, sha256: sha(bytes) })
})

test('H12 H13 · 断网后先核对再续传，预览和下载中断不冒充取消', async ({ page, browserName }) => {
  const title = label('中断续传')
  await enter(page)
  await library(page)
  await add(page, title)
  // Fail only the second request, after the first fragment has been committed.
  async function disconnectAtSecondPart(name: string, buttonName: string) {
    const route = '**' + rpc + name
    const failed = page.waitForEvent('requestfailed', r => r.url().endsWith(rpc + name))
    await page.route(route, async request => {
      if (request.request().postDataJSON().part !== 2) return request.continue()
      await page.context().setOffline(true)
      await request.abort('internetdisconnected')
    })
    try {
      await button(page, buttonName).click()
      const request = await failed
      expect(request.postDataJSON().part).toBe(2)
      await expect(panel(page).getByRole('alert')).toBeVisible()
      return request.postDataJSON()
    } finally {
      await page.context().setOffline(false)
      await page.unroute(route)
    }
  }
  await field(page, '选择文件').setInputFiles(pdf)
  const interrupted = await disconnectAtSecondPart('upload-part', '上传并校验')
  const order: string[] = []
  page.on('request', r => {
    if (new URL(r.url()).pathname === rpc + 'upload-status') order.push('inspect')
    if (r.url().endsWith(rpc + 'upload-part')) order.push('part-' + r.postDataJSON().part)
  })
  const status = page.waitForResponse(r => new URL(r.url()).pathname === rpc + 'upload-status')
  await button(page, '核对并继续上传').click()
  const { upload } = await (await status).json()
  expect(upload.uploadId).toBe(interrupted.uploadId)
  expect(upload.nextPart).toBe(2)
  await expect(panel(page)).toContainText('可发布', { timeout: 30000 })
  expect(order.slice(0, 2)).toEqual(['inspect', 'part-2'])
  await publish(page, title)
  await action(asset(page, title), '预览').click()
  const started = page.waitForResponse(r => r.url().endsWith(rpc + 'preview-start'))
  await button(page, '查看预览').click()
  const { delivery } = await (await started).json()
  const picture = page.locator('.material-page img')
  await expect(picture).toBeVisible()
  try {
    await page.context().setOffline(true)
    await button(page, '下一页').click()
    await expect(panel(page)).toContainText('内容已清除')
    await expect(picture).toHaveCount(0)
  } finally {
    await page.context().setOffline(false)
  }
  await page.keyboard.press('Escape')
  await action(asset(page, title), '下载').click()
  let downloads = 0
  page.on('download', () => { downloads++ })
  const original = await disconnectAtSecondPart('download-part', '确认下载')
  await expect(panel(page)).toContainText('内容已清除')
  expect(downloads).toBe(0)
  await page.keyboard.press('Escape')
  const { db } = isolated()
  try {
    const ids = [delivery.deliveryId, original.deliveryId]
    const result = await db.query('SELECT id,state,next_part FROM device_material_deliveries WHERE id=ANY($1::uuid[])', [ids])
    expect(result.rows).toHaveLength(2)
    expect(result.rows.every(row => row.state === 'ACTIVE')).toBe(true)
    expect(result.rows.find(row => row.id === original.deliveryId)?.next_part).toBe(2)
    record('material-interrupted', { browserName, resumedPart: upload.nextPart, downloads, active: result.rowCount })
  } finally {
    await db.end()
  }
  await remove(page, title)
})

test('H03–H05 H11 · 拒绝伪装文件，窄屏封面设置、外站取址及整份删除', async ({ page, browserName }) => {
  const photo = label('型号正面'), link = label('软件地址')
  await enter(page)
  await library(page)
  await page.setViewportSize({ width: 360, height: 800 })
  await add(page, photo)
  await panel(page).getByRole('combobox', { name: '类别', exact: true }).selectOption({ label: '型号图片' })
  await field(page, '选择文件').setInputFiles({ name: 'wrong.png', mimeType: 'image/png', buffer: Buffer.from('broken') })
  await button(page, '上传并校验').click()
  await expect(panel(page)).toContainText('校验失败', { timeout: 30000 })
  await expect(button(page, '预览变更')).toBeDisabled()
  await button(page, '选择新文件').click()
  await upload(page, image)
  await publish(page, photo)
  const item = asset(page, photo)
  await expect(item).toHaveJSProperty('tagName', 'LI')
  if (await action(item, '设为封面').isVisible()) await action(item, '设为封面').click()
  await action(item, '清除封面').click()
  await expect(page.locator('.materials')).toContainText('暂无型号封面')
  await action(item, '设为封面').click()
  await expect(action(item, '清除封面')).toBeVisible()
  await action(item, '预览').click()
  await button(page, '查看预览').click()
  await expect(page.locator('.material-page img')).toBeVisible()
  await page.keyboard.press('Escape')
  await remove(page, photo)
  await expect(page.locator('.materials')).toContainText('暂无型号封面')
  await add(page, link)
  await panel(page).getByRole('combobox', { name: '类别', exact: true }).selectOption({ label: '配套软件' })
  await panel(page).getByRole('combobox', { name: '资料来源', exact: true }).selectOption({ label: '外部链接' })
  const url = 'https://example.org/docs'
  await panel(page).getByLabel('公开 HTTPS 地址').fill(url)
  await publish(page, link)
  await expect(action(asset(page, link), '预览')).toHaveCount(0)
  await expect(page.locator('a[href="' + url + '"]')).toHaveCount(0)
  await action(asset(page, link), '访问外站').click()
  await expect(panel(page)).toContainText('将离开平台前往外部网站')
  await button(page, '确认取址').click()
  const external = page.getByRole('link', { name: '在新窗口打开外站' })
  await expect(external).toHaveAttribute('href', url)
  await expect(external).toHaveAttribute('referrerpolicy', 'no-referrer')
  await expect(external).toHaveAttribute('rel', 'noopener noreferrer')
  await page.keyboard.press('Escape')
  await expect(external).toHaveCount(0)
  await remove(page, link)
  record('material-browser', { browserName, width: 360, controlledExternal: true, clearedCover: true })
})

test('W07过期 C08 · 持续读取 L2 预览页不会延长原会话', async ({ page, browserName }) => {
  await enter(page, 'catalogcase2')
  await action(row(page, '权限样例实物'), '详情').click()
  await action(asset(page, '现场手册'), '预览').click()
  await button(page, '查看预览').click()
  await expect(page.locator('.material-page img')).toBeVisible()
  const start = performance.now()
  let rounds = 0, expired = false
  while (!expired && performance.now() - start < 14500) {
    await new Promise(resolve => setTimeout(resolve, 800))
    const response = page.waitForResponse(r => r.url().endsWith(rpc + 'preview-part'))
    await button(page, rounds % 2 ? '上一页' : '下一页').click()
    const result = await response
    expect(result.request().headers()['x-session-refresh']).toBe('passive')
    expect([200, 401]).toContain(result.status())
    expired = result.status() === 401
    rounds++
  }
  record('material-idle', { browserName, elapsed: Math.round(performance.now() - start), rounds, expired })
  expect(expired).toBe(true)
  expect(rounds).toBeGreaterThan(1)
  await expect(heading(page, '登录工作台')).toBeVisible()
  await expect(page.locator('.material-page img')).toHaveCount(0)
  await expect(page.getByText('现场手册')).toHaveCount(0)
})
