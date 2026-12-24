import { randomUUID } from 'node:crypto'
import { inflateRawSync } from 'node:zlib'
import { test, expect, type Page } from '@playwright/test'
import { button, device, field, heading, origin, navigate } from '../e2e/ui'
import { isolated, record } from '../isolated'
import { dialog, enter, path, prefix, preview, result, row, rows, search } from './controls'
import { begin, finish, identity, membership, revoke, scope } from './grants'

const { db } = isolated()
test.afterAll(async () => { await db.end() })
const A = '野外观测站', B = '实验室'
const D1 = 'CJ-001', D2 = 'YB-001', D3 = 'YB-002', D4 = 'YB-003'

async function reset(page: Page, keyword?: string) {
  await page.goto(path)
  await expect(heading(page, '设备台账')).toBeVisible()
  if (keyword) await search(page, keyword)
}

async function confirm(page: Page, action: string, total: number, success = total) {
  await preview(page, action)
  await button(page, '确认' + action).click()
  await result(page, total, success)
  await page.keyboard.press('Escape')
  await expect(dialog(page)).toHaveCount(0)
}
async function move(page: Page, group: string, join: boolean, codes: string[]) {
  await reset(page, codes.length === 1 ? codes[0] : 'YB-')
  for (const code of codes) await field(page, '选择 ' + code).check()
  const name = join ? '加入分组' : '移出分组'
  await button(page, name).click()
  await dialog(page).getByRole('radio', { name: group, exact: true }).check()
  await confirm(page, name, codes.length)
}

async function zhang(page: Page) {
  await enter(page, 'devzhang')
  await expect(rows(page)).toHaveCount(3)
  for (const code of [D1, D2, D3]) await expect(row(page, code)).toBeVisible()
  await expect(row(page, D3).getByRole('button', { name: '编辑' })).toHaveCount(0)
}

async function denied(page: Page, endpoint: string, data: object) {
  const headers = { Accept: 'application/protojson' }
  const session = (await (await page.request.get('/api/v1/auth/me', { headers })).json()).session
  const response = await page.request.post(prefix + endpoint, {
    headers: { ...headers, 'Content-Type': headers.Accept, Origin: origin,
      'X-CSRF-Token': session.csrfToken, 'X-Client-Request-Id': randomUUID() },
    data,
  })
  record('device-rejected', { endpoint, status: response.status(), requestId: response.headers()['x-request-id'] })
  return response.status()
}

// Read only the first worksheet from the actual downloaded archive. The
// independent server suite checks headers, shared strings and formula safety.
async function exported(page: Page) {
  const promise = page.waitForEvent('download', { timeout: 10000 })
  await button(page, '下载文件').click()
  const file = await promise
  const stream = await file.createReadStream()
  const bytes: Buffer[] = []
  for await (const part of stream) bytes.push(part)
  const archive = Buffer.concat(bytes)
  const name = Buffer.from('xl/worksheets/sheet1.xml')
  const entry = archive.lastIndexOf(name) - 46
  expect(archive.readUInt32LE(entry)).toBe(0x02014b50)
  const local = archive.readUInt32LE(entry + 42)
  const start = local + 30 + name.length + archive.readUInt16LE(local + 28)
  const compressed = archive.subarray(start, start + archive.readUInt32LE(entry + 20))
  const xml = (archive.readUInt16LE(entry + 10) === 8 ? inflateRawSync(compressed) : compressed).toString()
  expect(xml.match(/<row\b/g)).toHaveLength(3)
  for (const code of [D2, D3]) expect(xml.includes('>' + code + '<')).toBe(true)
  for (const code of [D1, D4]) expect(xml.includes('>' + code + '<')).toBe(false)
}

test('业务场景 1、2 · 跨组去重，直接越权被拒，两个导出入口均仅交付两行', async ({ page }) => {
  await zhang(page)
  await page.getByRole('button', { name: /^(更多条件|筛选)/ }).click()
  for (const name of [A, B]) await page.getByRole('checkbox', { name, exact: true }).check()
  const answer = page.waitForResponse(r => r.url().endsWith(prefix + 'items/list'))
  await button(page, '查询').click()
  const { items, total } = await (await answer).json()
  expect(total).toBe('3')
  await expect(page.getByText('共 3 条')).toBeVisible()
  const d = items.find((r: { deviceCode: string }) => r.deviceCode === D3)
  expect(await denied(page, 'items/update-preview', {
    target: { deviceId: d.deviceId, expectedVersion: d.version, expectedMembershipVersion: d.membershipVersion, catalogStamp: d.catalogStamp },
    input: { changedFields: ['DEVICE_FIELD_NAME'], name: '越权编辑' },
  })).toBe(403)
  await button(page, '导出所有匹配项').click()
  await button(page, '预检导出').click()
  await button(page, '确认导出 2 台').click()
  await expect(heading(page, '导出任务 · 可下载')).toBeVisible()
  await exported(page)
  await page.keyboard.press('Escape')
  await field(page, '全选本页').check()
  await button(page, '导出已选').click()
  const inspected = page.waitForResponse(r => r.url().endsWith(prefix + 'export/preview'))
  await button(page, '预检导出').click()
  const { preview } = await (await inspected).json()
  await expect(dialog(page).locator('[data-failed=true]')).toContainText('1 号采集器')
  const operationId = randomUUID()
  const status = await denied(page, 'export/start', { operationId, previewToken: preview.previewToken,
    confirmedDeviceIds: items.map((r: { deviceId: string }) => r.deviceId) })
  expect([400, 403, 409]).toContain(status)
  expect((await db.query('SELECT id FROM device_export_jobs WHERE operation_id = $1', [operationId])).rowCount).toBe(0)
  await button(page, '仅提交可导出的 2 台').click()
  await expect(heading(page, '导出任务 · 可下载')).toBeVisible()
  await exported(page)
})

test('业务场景 6 · 导出途中增权未加行，失权停止交付', async ({ page, browser }) => {
  await zhang(page)
  const owner = await device(browser)
  await enter(owner)
  await button(page, '导出所有匹配项').click()
  await button(page, '预检导出').click()
  const response = page.waitForResponse(r => r.url().endsWith(prefix + 'export/start'))
  await button(page, '确认导出 2 台').click()
  const { job } = await (await response).json()
  await expect(heading(page, '导出任务 · 可下载')).toBeVisible()
  const reopen = async () => {
    await reset(page)
    await button(page, '操作核对').click()
    await dialog(page).getByRole('combobox', { name: '操作类型' }).selectOption('export')
    await dialog(page).getByLabel('业务操作编号').fill(job.operationId)
    await button(page, '查询办理结果').click()
  }
  await move(owner, B, true, [D4])
  await reopen()
  await expect(heading(page, '导出任务 · 可下载')).toBeVisible()
  await exported(page)
  await move(owner, B, false, [D3])
  const checked = page.waitForResponse(r => new URL(r.url()).pathname === prefix + 'export/status')
  await reopen()
  const current = await checked
  const { job: updated } = await current.json()
  expect(updated.status).toBe('CANCELLED')
  expect(current.request().headers()['x-session-refresh']).toBe('passive')
  record('device-export-recheck', { status: updated.status, passive: true })
  await expect(heading(page, '导出任务 · 已取消')).toBeVisible()
  await expect(button(page, '下载文件')).toHaveCount(0)
  await move(owner, B, false, [D4])
  await move(owner, B, true, [D3])
  await owner.close()
})

test('业务场景 7 · 确认疑似、重复行、成功项加入分组、首次启用与停用后锁码', async ({ page, browser }) => {
  await enter(page)
  await button(page, '导入').click()
  await page.locator('input[type=file]').setInputFiles('/fixture/mixed.xlsx')
  await preview(page, '导入', false)
  await expect(dialog(page)).toContainText('需确认 1')
  await expect(dialog(page)).toContainText('第 4 行 · 失败')
  await expect(dialog(page)).toContainText('第 5 行 · 失败')
  await button(page, '确认全部 1 行疑似项').click()
  await expect(dialog(page)).toContainText('已确认 1 行')
  await field(page, '已核对清单及影响').check()
  const imported = page.waitForResponse(r => r.url().endsWith(prefix + 'import/confirm'))
  await button(page, '确认导入').click()
  await result(page, 4, 2)
  const { batch: receipt } = await (await imported).json()
  await field(page, '按结果筛选').selectOption('SUCCESS')
  for (const code of ['OK-01', 'OK-02']) await dialog(page).getByLabel('选择 ' + code).check()
  await button(page, '加入分组（2 / 200）').click()
  await dialog(page).getByRole('radio', { name: A, exact: true }).check()
  await confirm(page, '加入分组', 2)
  const reader = await device(browser)
  await enter(reader, 'devzhang')
  await expect(rows(reader)).toHaveCount(5)
  for (const code of ['OK-01', 'OK-02']) await expect(row(reader, code)).toContainText('待启用')
  await reader.close()
  const enabled = page.waitForRequest(r => r.url().endsWith(prefix + 'items/enable'))
  for (const action of ['启用', '停用', '移出分组']) {
    await reset(page, 'OK-')
    await expect(rows(page)).toHaveCount(2)
    await field(page, '全选本页').check()
    await button(page, action === '移出分组' ? action : '批量' + action).click()
    if (action === '移出分组') await dialog(page).getByRole('radio', { name: A, exact: true }).check()
    await confirm(page, action, 2)
  }
  await test.step('C07 · 核对办理时状态，按当前版本单独入组', async () => {
    const { operationId } = (await enabled).postDataJSON()
    await button(page, '操作核对').click()
    await expect(dialog(page).getByRole('combobox', { name: '操作类型' })).toHaveValue('item')
    await dialog(page).getByLabel('业务操作编号').fill(operationId)
    await button(page, '查询办理结果').click()
    const first = dialog(page).locator('.device-rows > li').filter({ hasText: 'OK-01' })
    await expect(first).toContainText('已启用')
    await expect(first).toContainText('办理时 · 资料版本 2')
    await expect(first).toContainText('当前 · OK-01 · 合格 · 资料版本 3')
    await page.keyboard.press('Escape')
    await button(page, '操作核对').click()
    await dialog(page).getByRole('combobox', { name: '操作类型' }).selectOption('import')
    await dialog(page).getByLabel('批次编号').fill(receipt.batchId)
    await button(page, '查询办理结果').click()
    await field(page, '按结果筛选').selectOption('SUCCESS')
    await expect(first).toContainText('办理时 · 资料版本 1')
    await dialog(page).getByLabel('选择 OK-01').check()
    await button(page, '加入分组（1 / 200）').click()
    await dialog(page).getByRole('radio', { name: '空组' }).check()
    await confirm(page, '加入分组', 1)
  })
  await reset(page, 'OK-01')
  await row(page, 'OK-01').getByRole('button', { name: '编辑' }).click()
  await expect(field(page, '设备编码')).toHaveJSProperty('readOnly', true)
})

test('B12 · 仅导入的登记员无后续入组入口', async ({ page }) => {
  await enter(page, 'devregister')
  await button(page, '导入').click()
  await page.locator('input[type=file]').setInputFiles('/fixture/fixed.xlsx')
  await preview(page, '导入')
  await button(page, '确认导入').click()
  await result(page, 2)
  await expect(dialog(page).getByRole('checkbox')).toHaveCount(0)
  await expect(page.getByRole('button', { name: /加入分组/ })).toHaveCount(0)
})

test('业务场景 8 · 删除后复用编码，退役后不可恢复且永久占用', async ({ page }) => {
  await enter(page)
  const register = async () => {
    await button(page, '登记设备').click()
    await field(page, '设备名称').fill('待撤测试档案')
    await field(page, '设备编码').fill('LIFE-01')
    await field(page, '设备类型').selectOption({ label: '计' })
    await button(page, '预检资料').click()
  }
  for (const action of ['删除', '退役']) {
    await register()
    await button(page, '确认保存').click()
    await button(page, '返回台账').click()
    await reset(page, 'LIFE-01')
    await field(page, '选择 LIFE-01').check()
    await button(page, '批量' + action).click()
    if (action === '退役') {
      await expect(button(page, '预检退役')).toBeDisabled()
      await field(page, '退役原因（必填）').fill('测试样本退役')
    }
    await confirm(page, action, 1)
  }
  await reset(page, 'LIFE-01')
  await expect(row(page, 'LIFE-01')).toContainText('已退役')
  await row(page, 'LIFE-01').getByRole('button', { name: '详情' }).click()
  for (const label of ['删除', '启用', '恢复', '编辑']) await expect(dialog(page).getByRole('button', { name: label })).toHaveCount(0)
  await page.keyboard.press('Escape')
  await register()
  await expect(dialog(page)).toContainText('设备编码已占用')
})

test('F11 G09 · 仅目标组在目录和详情提供成员维护', async ({ page, browser }) => {
  const admin = await device(browser)
  await identity(admin, 'admin', '/system/grants/new')
  const grant = await membership(admin, 'devgroups', [['空组', [D4]]])
  await enter(page, 'devgroups')
  await navigate(page, '设备分组')
  for (const name of [A, B, '空组']) {
    const allowed = name === '空组'
    const more = button(page, '更多操作 ' + name)
    await expect(rows(page).filter({ has: page.getByText(name, { exact: true }) })).toBeVisible()
    await expect(more).toHaveCount(allowed ? 1 : 0)
    await rows(page).filter({ has: page.getByText(name, { exact: true }) }).getByRole('button', { name: '详情' }).click()
    await expect(dialog(page).getByRole('heading', { name, exact: true })).toBeVisible()
    for (const action of ['添加成员', '移出成员']) {
      await expect(dialog(page).getByRole('button', { name: action, exact: true })).toHaveCount(allowed ? 1 : 0)
    }
    if (allowed) {
      const loaded = page.waitForResponse(r => new URL(r.url()).pathname === prefix + 'members/options')
      await button(page, '添加成员').click()
      expect((await loaded).status()).toBe(200)
      await expect(dialog(page)).toContainText(D4)
    }
    await page.keyboard.press('Escape')
    await expect(dialog(page)).toHaveCount(0)
  }
  await revoke(admin, grant)
  await admin.close()
})

test('业务场景 4 W06 · P15 两行独立条件，阻止单台及批量自行扩权', async ({ page, browser }) => {
  const admin = await device(browser)
  await identity(admin, 'admin', '/system/grants/new')
  const grant = await membership(admin, 'devzhang', [[A, [D1, D3]], [B, [D2]]])
  await enter(page, 'devzhang')
  await search(page, 'YB-')
  await row(page, D3).getByRole('button', { name: '详情' }).click()
  await button(page, '加入分组').click()
  await dialog(page).getByRole('radio', { name: A, exact: true }).check()
  await confirm(page, '加入分组', 1, 0)
  await field(page, '选择 ' + D2).check()
  await field(page, '选择 ' + D3).check()
  await button(page, '加入分组').click()
  await dialog(page).getByRole('radio', { name: A, exact: true }).check()
  await confirm(page, '加入分组', 2, 0)
  await expect(row(page, D3).getByRole('button', { name: '编辑' })).toHaveCount(0)
  await revoke(admin, grant)
  await admin.close()
})

test('业务场景 3 W04 W07 · 两个标签页、旧编辑与单来源撤销', async ({ page, browser }) => {
  await zhang(page)
  const viewer = await page.context().newPage()
  await reset(viewer)
  await expect(rows(viewer)).toHaveCount(3)
  const owner = await device(browser)
  const admin = await device(browser)
  await identity(admin, 'admin', '/system/grants')
  await enter(owner)
  const initial = await db.query("select g.id from grants g join users u on u.id=g.user_id join roles r on r.id=g.role_id where u.username='devzhang' and r.name='设备资料员' and g.status='ACTIVE'")
  expect(initial.rowCount).toBe(1)
  await row(page, D2).getByRole('button', { name: '编辑' }).click()
  await field(page, '设备名称').fill('失权不得写入')
  await button(page, '预检资料').click()
  await expect(button(page, '确认保存')).toBeVisible()
  await move(owner, A, false, [D2])
  if (await button(page, '确认保存').isVisible()) await button(page, '确认保存').click()
  await expect(dialog(page)).toHaveCount(0)
  await expect(row(page, D2)).toContainText('1 号应变计')
  await expect(row(page, D2).getByRole('button', { name: '编辑' })).toHaveCount(0)
  await begin(admin, 'devzhang', '岗位台账查阅')
  await scope(admin, 'read', 'by_id', [D2])
  const extra = await finish(admin)
  await revoke(admin, '/system/grants/' + initial.rows[0].id)
  const started = performance.now()
  await viewer.bringToFront()
  await expect(rows(viewer)).toHaveCount(1, { timeout: 32000 })
  await expect(row(viewer, D2)).toBeVisible()
  record('device-revocation', { elapsed: Math.round(performance.now() - started) })
  await page.bringToFront()
  await page.evaluate(() => window.dispatchEvent(new Event('focus')))
  await expect(rows(page)).toHaveCount(1)
  await move(owner, A, true, [D2])
  const author = await device(browser)
  await identity(author, 'devgrant', '/system/grants/new')
  await begin(author, 'devzhang', '设备资料员')
  await scope(author, 'read', 'by_group', [A, B])
  await scope(author, 'update', 'by_group', [A])
  await scope(author, 'export', 'by_group', [B])
  await finish(author, false)
  await author.close()
  await revoke(admin, extra)
  await owner.close()
  await admin.close()
  await viewer.close()
})

test('业务场景 5 · 删除与同名重建不恢复旧引用', async ({ page, browser }) => {
  await zhang(page)
  const owner = await device(browser)
  const operator = await device(browser)
  const admin = await device(browser)
  await enter(owner)
  await enter(operator, 'devgroupops')
  const remove = async () => {
    await operator.goto(path)
    await button(operator, '更多操作 ' + B).click()
    await button(operator, '删除空组').click()
    await button(operator, '核对删除影响').click()
  }
  await remove()
  await expect(dialog(operator)).toContainText('组内仍有成员')
  await button(operator, '取消').click()
  await move(owner, B, false, [D2, D3])
  await remove()
  await button(operator, '确认删除空组').click()
  await expect(heading(operator, '分组已删除')).toBeVisible()
  await reset(owner)
  await navigate(owner, '设备分组')
  await button(owner, '新建分组').click()
  await dialog(owner).getByLabel('分组名称', { exact: true }).fill(B)
  await button(owner, '保存分组').click()
  await button(owner, '完成').click()
  await identity(admin, 'admin', '/system/grants/new')
  await membership(admin, 'devread', [[B, [D4]]])
  const second = await device(browser)
  await enter(second, 'devread')
  await move(second, B, true, [D4])
  await reset(page)
  await expect(rows(page)).toHaveCount(2)
  await expect(row(page, D4)).toHaveCount(0)
  await expect(row(page, D2).getByRole('button', { name: '编辑' })).toBeVisible()
  if (await button(page, '导出所有匹配项').isVisible()) {
    await button(page, '导出所有匹配项').click()
    await button(page, '预检导出').click()
    await expect(button(page, '确认导出 0 台')).toBeDisabled()
  }
  for (const other of [owner, operator, admin, second]) await other.close()
})

test('F03 · 删除末页唯一设备后仍按原筛选和排序回最后有效页', async ({ page }) => {
  await enter(page)
  await button(page, '导入').click()
  await page.locator('input[type=file]').setInputFiles('/fixture/last.xlsx')
  await confirm(page, '导入', 41)
  const sort = page.getByRole('combobox', { name: '排序', exact: true })
  const order = page.getByRole('combobox', { name: '顺序', exact: true })
  await sort.selectOption('deviceCode')
  await order.selectOption('false')
  await search(page, '末页验证')
  await expect(page.getByText('共 41 条', { exact: true })).toBeVisible()
  for (const number of [2, 3]) {
    await button(page, '下一页').click()
    await expect(page.getByText('第 ' + number + ' / 3 页')).toBeVisible()
  }
  await expect(rows(page)).toHaveCount(1)
  await expect(row(page, 'LAST-41')).toBeVisible()
  await field(page, '全选本页').check()
  await button(page, '批量删除').click()
  await confirm(page, '删除', 1)
  await expect(page.getByText('第 2 / 2 页')).toBeVisible()
  await expect(page.getByText('共 40 条', { exact: true })).toBeVisible()
  await expect(field(page, '关键词')).toHaveValue('末页验证')
  await expect(sort).toHaveValue('deviceCode')
  await expect(order).toHaveValue('false')
  await expect(rows(page)).toHaveCount(20)
  await expect(rows(page).first()).toContainText('LAST-21')
  await expect(rows(page).last()).toContainText('LAST-40')
  await expect(button(page, '查看已选')).toHaveCount(0)
  await expect(field(page, '全选本页')).not.toBeChecked()
})

test('F03 F11 · 创建和删除分组后目录沿用已提交筛选', async ({ page }) => {
  await enter(page)
  const keyword = '筛选验证'
  await navigate(page, '设备分组')
  await field(page, '分组名称').fill(keyword)
  await button(page, '查询').click()
  await expect(page.getByText('没有符合条件的分组')).toBeVisible()
  await button(page, '新建分组').click()
  await dialog(page).getByLabel('分组名称', { exact: true }).fill(keyword)
  await button(page, '保存分组').click()
  await button(page, '完成').click()
  await expect(row(page, keyword)).toBeVisible()
  await expect(rows(page)).toHaveCount(1)
  await field(page, '分组名称').fill('未提交的搜索')
  await button(page, '更多操作 ' + keyword).click()
  await button(page, '删除空组').click()
  await button(page, '核对删除影响').click()
  await button(page, '确认删除空组').click()
  await expect(heading(page, '分组已删除')).toBeVisible()
  await page.keyboard.press('Escape')
  await expect(field(page, '分组名称')).toHaveValue(keyword)
  await expect(page.getByText('没有符合条件的分组')).toBeVisible()
  await expect(rows(page)).toHaveCount(0)
})
