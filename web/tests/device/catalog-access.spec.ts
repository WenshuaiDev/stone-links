import { readFileSync } from 'node:fs'
import { expect, test, type Page } from '@playwright/test'
import { button, db, device as newPage, field, heading, review } from '../e2e/ui'
import { record } from '../isolated'
import { dialog, enter, path, prefix, preview, result, row, rows, search } from './controls'
import { begin, finish, identity, scope, section } from './grants'

type Case = {
  username: string
  index: number
  modelId: string
  sourceDeviceId: string
  assetId: string
  revisionId: string
  previousRevisionId: string
}

const directory = ['', 'preview-list', 'download-list', 'history-list', 'download-list', 'manage-list', 'delete-list']
const materials = prefix + 'materials/'
const action = (page: Page, key: string, label: string) =>
  page.locator('[data-record-key="' + key + '"]').getByRole('button', { name: label, exact: true })

async function download(page: Page, id: string, historical: boolean) {
  const started = page.waitForRequest(r => r.url().endsWith(materials + 'download-start'))
  await button(page, '确认下载').click()
  const request = (await started).postDataJSON()
  expect(request.target.revisionId).toBe(id)
  expect(!!request.historical).toBe(historical)
  await expect(page.getByText('校验通过，已交给浏览器保存。')).toBeVisible()
  await button(page, '返回').click()
}

test.afterAll(async () => { await db.end() })

test('A01 · 超级管理员从设备详情主动打开型号库并预览当前手册', async ({ page, browserName }) => {
  const users: Case[] = JSON.parse(readFileSync(process.env.EVIDENCE_DIR + '/catalog-accounts.json', 'utf8'))
  const fixture = users[0]!
  const library: string[] = []
  page.on('request', request => {
    const url = new URL(request.url())
    if (url.pathname.startsWith(prefix + 'models/') || url.pathname.startsWith(materials)) library.push(url.pathname)
  })
  await enter(page, 'admin')
  await search(page, '权限样例实物')
  const linked = page.waitForResponse(r => new URL(r.url()).pathname === prefix + 'items/linked-model')
  await row(page, '权限样例实物').getByRole('button', { name: '详情', exact: true }).click()
  expect((await (await linked).json()).modelSummary.modelId).toBe(fixture.modelId)
  const open = button(page, '从型号库查看资料')
  await expect(open).toBeVisible()
  expect(library).toEqual([])
  const detail = page.waitForResponse(r => new URL(r.url()).pathname === prefix + 'models/detail')
  await open.click()
  expect((await (await detail).json()).model.modelId).toBe(fixture.modelId)
  await action(page, fixture.assetId, '预览').click()
  const started = page.waitForRequest(r => r.url().endsWith(materials + 'preview-start'))
  await button(page, '查看预览').click()
  const request = (await started).postDataJSON()
  expect(request.source).toEqual({ source: 'L1', modelId: fixture.modelId })
  expect(request.target.revisionId).toBe(fixture.revisionId)
  await expect(page.getByRole('img', { name: '现场手册 第 1 页' })).toBeVisible()
  record('managed-catalog', { browserName, modelId: fixture.modelId, revisionId: fixture.revisionId, source: request.source.source })
})

for (let index = 1; index <= directory.length; index++) {
  test('A11 · 资料访问第 ' + index + ' 行的入口、正文和历史资格', async ({ page }) => {
    const users: Case[] = JSON.parse(readFileSync(process.env.EVIDENCE_DIR + '/catalog-accounts.json', 'utf8'))
    const user = users[index - 1]!
    expect(user.index).toBe(index)
    const device = index <= 2
    const allowed = new Set<string>()
    const seen: string[] = []
    const restricted: string[] = []
    const list = directory[index - 1]!
    if (list) allowed.add(list)
    page.on('request', req => {
      const path = new URL(req.url()).pathname
      if (path.startsWith(materials)) {
        const method = path.slice(materials.length)
        seen.push(method)
        if (!allowed.has(method)) restricted.push(method)
      }
      if (path.startsWith(prefix + (device ? 'models/' : 'items/'))) restricted.push(path)
    })
    await enter(page, user.username)
    const detail = page.waitForResponse(r => new URL(r.url()).pathname === prefix + (device ? 'items/linked-model' : 'models/detail'))
    const name = device ? '权限样例实物' : '权限样例型号'
    await row(page, name).getByRole('button', { name: '详情', exact: true }).click()
    const metadata = await (await detail).json()
    expect((metadata.modelSummary ?? metadata.model).modelId).toBe(user.modelId)
    expect(JSON.stringify(metadata)).not.toMatch(/externalUrl|contentBase64|thumbnail|https?:\/\/|ticket/i)
    if (device) await expect(button(page, '从型号库查看资料')).toHaveCount(0)
    if (!device) {
      expect(metadata).not.toHaveProperty('devices')
      await button(page, '公共技术资料').click()
    }
    const section = page.getByRole('region', { name: '型号技术资料' })
    if (index === 1) {
      await expect(heading(page, '型号公共资料')).toBeVisible()
      await expect(section).toHaveCount(0)
      await expect(page.getByText('现场手册')).toHaveCount(0)
      expect(seen).toEqual([])
    } else {
      await expect(section.getByText('现场手册', { exact: true })).toBeVisible()
      expect(seen).toContain(list)
      const buttons: [string, boolean][] = [
        ['预览', index === 2], ['下载', index === 3 || index === 5],
        ['版本历史', index === 4 || index === 5], ['编辑与替换', index === 6], ['删除整份', index === 7],
      ]
      for (const [label, visible] of buttons) {
        await expect(action(page, user.assetId, label)).toHaveCount(visible ? 1 : 0)
      }
      if (index === 2) {
        await action(page, user.assetId, '预览').click()
        allowed.add('preview-start')
        allowed.add('preview-part')
        const started = page.waitForRequest(req => req.url().endsWith(materials + 'preview-start'))
        await button(page, '查看预览').click()
        expect((await started).postDataJSON().source.sourceDeviceId).toBe(user.sourceDeviceId)
        await expect(page.getByRole('img', { name: '现场手册 第 1 页' })).toBeVisible()
        await button(page, '下一页').click()
        await expect(page.getByRole('img', { name: '现场手册 第 2 页' })).toBeVisible()
      }
      if (index === 3 || index === 5) {
        await action(page, user.assetId, '下载').click()
        allowed.add('download-start')
        allowed.add('download-part')
        await download(page, user.revisionId, false)
      }
      if (index === 4 || index === 5) {
        allowed.add('versions')
        await action(page, user.assetId, '版本历史').click()
        await expect(heading(page, '资料版本历史')).toBeVisible()
        await expect(page.locator('[data-record-key="' + user.previousRevisionId + '"]')).toContainText('操作手册')
        await expect(action(page, user.previousRevisionId, '预览')).toHaveCount(0)
        const old = action(page, user.previousRevisionId, '下载')
        if (index === 4) {
          await expect(old).toHaveCount(0)
          await expect(page.getByText('可看版本记录，不能读取旧版文件。')).toBeVisible()
        } else {
          await old.click()
          await download(page, user.previousRevisionId, true)
        }
      }
      if (index === 6 || index === 7) {
        await action(page, user.assetId, index === 6 ? '编辑与替换' : '删除整份').click()
        await expect(heading(page, index === 6 ? '编辑与替换资料' : '删除整份资料')).toBeVisible()
      }
    }
    expect(restricted).toEqual([])
    record('catalog-access', { index, modelId: user.modelId, assetId: user.assetId, paths: [...new Set(seen)].join(',') })
  })
}

test('A02 A04 A14 · 从角色配置、双入口授权到具体修订模拟', async ({ page, browser, browserName }) => {
  const users: Case[] = JSON.parse(readFileSync(process.env.EVIDENCE_DIR + '/catalog-accounts.json', 'utf8'))
  const fixture = users[0]!
  const via = 'device.model.via_device'
  const library = 'device.model.library'
  const previewCode = 'device.material.preview'
  const roleName = '关联预览核验 ' + browserName
  const checkbox = (code: string) => page.getByRole('checkbox', { name: code, exact: true })
  await identity(page, 'devrole', '/system/roles')
  await button(page, '新增角色').click()
  await dialog(page).getByLabel('角色名称', { exact: true }).fill(roleName)
  await button(page, '保存角色').click()
  await expect(heading(page, '角色详情')).toBeVisible()
  await field(page, '权限模块').selectOption('device')
  await expect(checkbox('device.material.delete')).toBeDisabled()
  await checkbox(previewCode).check()
  await field(page, '变更事由').fill('限定经实物预览')
  await expect(button(page, '预览影响')).toBeDisabled()
  await expect(page.getByText('请为预览技术资料选择至少一个入口权限。')).toBeVisible()
  await checkbox('device.item.read').check()
  await expect(checkbox('device.model.read')).not.toBeChecked()
  await review(page)
  await expect(page.getByText('功能权限已更新', { exact: true })).toBeVisible()

  const restricted: string[] = []
  const author = await newPage(browser)
  const verify = await newPage(browser)
  for (const tab of [author, verify]) {
    tab.on('request', r => { if (r.url().includes(prefix)) restricted.push(new URL(r.url()).pathname) })
  }
  try {
    await identity(author, 'devgrant', '/system/grants/new')
    await begin(author, 'catalogwizard', roleName)
    await scope(author, 'read', 'by_id', ['权限样例实物'])
    const choose = async (code: string, source: string, excluded: string) => {
      const group = section(author, code)
      const select = group.getByRole('combobox', { name: '条件 1' })
      await select.selectOption(source)
      await expect(select.locator('option[value="' + excluded + '"]')).toHaveCount(0)
      await expect(group.getByText('无需参数')).toBeVisible()
    }
    await choose(previewCode, via, library)
    await finish(author, false)
    await begin(author, 'catalogwizard', '资料访问样例5')
    await expect(section(author, 'device.model.read').getByRole('combobox')).toHaveCount(0)
    await choose('device.material.download', library, via)
    await choose('device.material.history', library, via)
    await finish(author, false)

    await identity(verify, 'devsimulate', '/system/grants/inspect')
    const search = verify.getByRole('searchbox', { name: '搜索主体' })
    await search.fill('catalogwizard')
    await search.press('Enter')
    await verify.getByRole('radio', { name: /catalogwizard/ }).check()
    const operation = verify.getByRole('combobox', { name: '检查操作' })
    await operation.selectOption(previewCode)
    await field(verify, '目标 ID').fill(fixture.modelId)
    await verify.getByRole('textbox', { name: /^资料入口/ }).fill('L2')
    await verify.getByRole('textbox', { name: /^来源设备 ID/ }).fill(fixture.sourceDeviceId)
    await field(verify, '资料条目 ID').fill(fixture.assetId)
    await field(verify, '修订 ID').fill(fixture.revisionId)
    await expect(button(verify, '模拟检查')).toBeDisabled()
    await verify.getByRole('combobox', { name: '布尔值' }).selectOption('false')
    await button(verify, '模拟检查').click()
    await expect(heading(verify, '允许执行')).toBeVisible()
    await field(verify, '修订 ID').fill(fixture.previousRevisionId)
    await verify.getByRole('combobox', { name: '布尔值' }).selectOption('true')
    await button(verify, '模拟检查').click()
    await expect(heading(verify, '拒绝执行')).toBeVisible()
    await operation.selectOption('device.material.download')
    await field(verify, '目标 ID').fill(fixture.modelId)
    await verify.getByRole('textbox', { name: /^资料入口/ }).fill('L1')
    await field(verify, '资料条目 ID').fill(fixture.assetId)
    await field(verify, '修订 ID').fill(fixture.previousRevisionId)
    await verify.getByRole('combobox', { name: '布尔值' }).selectOption('true')
    await button(verify, '模拟检查').click()
    await expect(heading(verify, '允许执行')).toBeVisible()
    expect(restricted).toEqual([])
  } finally {
    await author.close()
    await verify.close()
  }
})

test('A07 · 独立只读来源不能补齐另一条授权的更正和预览条件', async ({ page }) => {
  const materialsRequested: string[] = []
  page.on('request', r => {
    if (r.url().includes(materials)) materialsRequested.push(new URL(r.url()).pathname)
  })
  await enter(page, 'catalogoverlap')
  const show = async (code: string) => {
    const linked = page.waitForResponse(r => new URL(r.url()).pathname === prefix + 'items/linked-model')
    await row(page, code).getByRole('button', { name: '详情', exact: true }).click()
    expect((await linked).status()).toBe(200)
    await expect(heading(page, '设备详情')).toBeVisible()
  }
  await show('SPEC-D1')
  await expect(dialog(page).getByRole('button', { name: '更正型号' })).toHaveCount(0)
  await expect(page.getByRole('region', { name: '型号技术资料' })).toHaveCount(0)
  expect(materialsRequested).toEqual([])
  await page.keyboard.press('Escape')
  await show('SPEC-D2')
  await expect(dialog(page).getByRole('button', { name: '预览', exact: true })).toBeVisible()
  await button(page, '更正型号').click()
  const select = dialog(page).getByRole('combobox', { name: '设备型号' })
  const value = await select.locator('option').filter({ hasText: 'RS-20' }).getAttribute('value')
  await select.selectOption(value!)
  await field(page, '办理事由（必填）').fill('核对可更正目标')
  await button(page, '预检关联').click()
  await expect(button(page, '确认更正型号')).toBeVisible()
  expect(materialsRequested).toContain(materials + 'preview-list')
})

test('A18 · 移出当前设备即清除资料，剩余设备须独立发起预览', async ({ page, browser, browserName }) => {
  const owner = await newPage(browser)
  const sources = new Set<string>()
  const revoke = async (code: string) => {
    await owner.bringToFront()
    await owner.goto(path)
    await search(owner, code)
    await field(owner, '选择 ' + code).check()
    await button(owner, '移出分组').click()
    await dialog(owner).getByRole('radio', { name: '其他组', exact: true }).check()
    await preview(owner, '移出分组')
    await button(owner, '确认移出分组').click()
    await result(owner, 1)
    await page.bringToFront()
    await page.evaluate(() => window.dispatchEvent(new Event('focus')))
  }
  const readable = (address: string) => page.evaluate(async url => {
    const image = new Image()
    image.src = url
    try {
      await image.decode()
      return image.naturalWidth > 0
    } catch { return false }
  }, address)
  try {
    await enter(owner)
    await enter(page, 'catalogcache')
    await expect(rows(page)).toHaveCount(2)
    const starts: string[] = []
    page.on('request', request => {
      if (request.url().endsWith(materials + 'preview-start')) starts.push(request.postDataJSON().source.sourceDeviceId)
    })
    for (const [code, remaining] of [['CACHE-D2', 1], ['CACHE-D5', 0]] as const) {
      const detail = page.waitForResponse(r => new URL(r.url()).pathname === prefix + 'items/detail')
      await row(page, code).getByRole('button', { name: '详情', exact: true }).click()
      const id = (await (await detail).json()).detail.device.deviceId
      expect(sources.has(id)).toBe(false)
      sources.add(id)
      await button(page, '预览').click()
      await button(page, '查看预览').click()
      const image = page.locator('.material-page img')
      await expect(image).toBeVisible()
      expect(starts).toEqual([...sources])
      const address = await image.getAttribute('src')
      expect(address).toMatch(/^blob:/)
      expect(await readable(address!)).toBe(true)
      await revoke(code)
      await expect(dialog(page)).toHaveCount(0)
      await expect(image).toHaveCount(0)
      await expect(page.getByText('现场手册')).toHaveCount(0)
      await expect(row(page, code)).toHaveCount(0)
      await expect(rows(page)).toHaveCount(remaining)
      await expect.poll(() => readable(address!)).toBe(false)
      expect(starts).toEqual([...sources])
      record('catalog-cache-clear', { browserName, code, remaining, starts: starts.length, revoked: true })
    }
  } finally {
    await owner.close()
  }
})
