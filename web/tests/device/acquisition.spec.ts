import { readFileSync } from 'node:fs'
import { join } from 'node:path'
import { expect, test, type Locator, type Page, type TestInfo } from '@playwright/test'
import { adminPassword, asAdmin, button, device, field, heading, login, origin } from '../e2e/ui'
import { isolated, record } from '../isolated'
import { dialog, enter, path, prefix, search } from './controls'
import { revoke } from './grants'

const { db } = isolated()
const out = process.env.EVIDENCE_DIR!
const seed = () => JSON.parse(readFileSync(join(out, 'acquisition-seed.json'), 'utf8'))
const area = (page: Page) => page.locator('.acq-workspace')
const row = (page: Page, code: string) => area(page).locator('[data-record-key]').filter({ hasText: code })
const when = (at: string, delta = 0) => new Date(Date.parse(at) + 8 * 3600_000 + delta).toISOString().slice(0, 19).replace(/:00$/, '')
const waitFor = (page: Page, path: string) => page.waitForResponse(r => new URL(r.url()).pathname === prefix + path)
const press = (scope: Locator, name: string) => scope.getByRole('button', { name, exact: true }).click()
const count = (page: Page, name: string, n: number) => expect(area(page).locator('[data-count="' + name + '"] strong')).toHaveText(String(n))
const picture = async (page: Page, info: TestInfo, tag: string) => {
  await page.screenshot({ path: join(out, info.project.name + '-' + tag + '.png'), fullPage: true })
}
const mark = (info: TestInfo, id: string, checks: string) => record('acquisition-browser', { id, engine: info.project.name, checks })
test.afterAll(async () => { await db.end() })
test.beforeEach(async ({ page }, info) => captureRequests(page, info))
function captureRequests(page: Page, info: TestInfo) {
  page.on('response', r => {
    const path = new URL(r.url()).pathname
    if (path.startsWith(prefix)) record('acquisition-requests', {
      engine: info.project.name, path, requestId: r.headers()['x-request-id'], status: r.status(),
    })
  })
}
async function start(page: Page, role: string, code: string) {
  await enter(page, seed().users[role].username)
  await expect(page.locator('.device-page [data-record-key]').first()).toBeVisible()
  await select(page, code)
}
async function select(page: Page, code: string) {
  await search(page, code)
  await button(page, '更多操作 ' + code).click()
  await button(page, '采集配置').click()
  await expect(area(page)).toContainText(code)
}
async function back(page: Page) {
  await press(area(page), '返回台账')
  await expect(area(page)).toHaveCount(0)
}
async function openAction(page: Page, code: string, action: string) {
  await press(row(page, code), '更多操作 ' + code)
  await button(page, action).click()
}
async function effective(page: Page, at: string, preview = '预览变更') {
  const panel = dialog(page)
  await panel.locator('input[type=datetime-local]').first().fill(when(at))
  await panel.getByLabel('事由').fill('验收样本补登 ' + test.info().title.split(' ')[1])
  await press(panel, preview)
  await expect(panel).toContainText('核对变更清单')
  await expect(panel).not.toContainText('整单未提交')
  await expect(button(page, '确认提交')).toBeDisabled()
}
async function confirm(page: Page, path: string, n: number) {
  const panel = dialog(page)
  for (const item of await panel.getByRole('checkbox').all()) await item.check()
  const saved = waitFor(page, path)
  await press(panel, '确认提交')
  const response = await saved
  expect(response.status()).toBe(200)
  const { receipt, rows } = await response.json()
  expect(rows).toHaveLength(n)
  await expect(heading(page, '办理完成')).toBeVisible()
  await expect(panel).toContainText(receipt.operationId)
  await expect(panel).toContainText(receipt.requestId)
  const lookup = await page.request.get(prefix + 'acquisition/operation', {
    params: { operationId: receipt.operationId, page: 1, pageSize: 100 }, headers: { Accept: 'application/protojson' },
  })
  expect(lookup.status()).toBe(200)
  expect((await lookup.json()).receipt).toEqual(receipt)
  record('acquisition-requests', { engine: test.info().project.name, path: prefix + 'acquisition/operation',
    requestId: lookup.headers()['x-request-id'], status: lookup.status() })
  const { rows: [event] } = await db.query(
    'select e.id, e.action, a.id audit, count(x.row_number)::int as details from device_acquisition_events e ' +
    'join device_acquisition_rows x on e.id=x.event_id join audit_logs a on a.request_id=e.request_id::text and a.actor_id=e.actor_id ' +
    'and a.action=e.action and a.operation_id=e.operation_id and a.target_id=e.target_id and a.version_after=e.version ' +
    "and a.category='SECURITY' and a.result='SUCCESS' where e.operation_id=$1 and e.request_id=$2 and e.target_id=$3 group by e.id,a.id",
    [receipt.operationId, receipt.requestId, receipt.targetId])
  expect(event?.details).toBe(n)
  record('acquisition-audit', { operationId: receipt.operationId, requestId: receipt.requestId, ...event })
  await press(panel, '完成并返回')
  await expect(panel).toHaveCount(0)
}
async function add(page: Page, key: string, nature: string, custom?: string) {
  const panel = dialog(page)
  if (await button(page, '继续添加指标').isVisible()) await press(panel, '继续添加指标')
  await panel.getByRole('button', { name: new RegExp(' · ' + key + ' · ') }).click()
  await panel.getByLabel('输出性质').last().selectOption(nature)
  if (custom) await panel.getByLabel('局部键').last().fill(custom)
  await panel.getByRole('checkbox', { name: '启用指标' }).last().check()
}
async function choose(page: Page, code: string) {
  await field(page, '查找传感器').fill(code)
  await button(page, '查找传感器').click()
  await button(page, '选择 ' + code).click()
}
async function resolve(page: Page, key: string, at?: string, subsecond?: string) {
  const root = area(page)
  await root.getByLabel('局部键').fill(key)
  if (at) {
    await root.getByLabel('指定历史时刻').check()
    await root.locator('input[type=datetime-local]').fill(at)
    await root.getByLabel('采集时刻微秒').fill(subsecond ?? '')
  }
  const done = waitFor(page, at ? 'acquisition/resolve-at' : 'acquisition/resolve')
  await press(root, at ? '试查历史归属' : '试查当前归属')
  const { resolution } = await (await done).json()
  const result = root.getByRole('region', { name: '试查结果' })
  await expect(result).toContainText(resolution.metric.metricId)
  await expect(result).toContainText(key)
  await expect(result).toContainText('已匹配')
  if (resolution.connection) await expect(result).toContainText(resolution.connection.start.peer.deviceCode)
  return resolution
}
async function reverse(page: Page, code: string, peer: string) {
  await press(row(page, code), '详情')
  await press(dialog(page), '按通道查接线')
  await press(row(page, code), '反查传感器')
  await expect(area(page)).toContainText(peer)
  const link = row(page, code)
  await link.locator('summary').filter({ hasText: /按时段查看指标/ }).click()
  await expect(link).toContainText('frequency')
  await expect(link).toContainText('temperature')
}
test('采集验收 V02 · 无型号加一路及本机温湿度', async ({ page }, info) => {
  const { t0 } = seed()
  await test.step('配甲在 CJ-003 明确建通道并追加两个指标', async () => {
    await start(page, '配甲', 'CJ-003')
    await count(page, '物理位置', 0)
    await press(area(page), '新建通道')
    await field(page, '通道编号').fill('CH01')
    await field(page, '通道名称').fill('振弦测温')
    await field(page, '模式键').fill('VW')
    await field(page, '启用通道').check()
    await effective(page, t0)
    await confirm(page, 'acquisition/channel', 1)
    await count(page, '物理位置', 1)
    await press(row(page, 'CH01'), '追加指标')
    await add(page, 'frequency', 'RAW')
    await add(page, 'temperature', 'CONVERTED')
    await effective(page, t0)
    await confirm(page, 'acquisition/metric', 2)
    await count(page, '通道指标', 2)
    await back(page)
  })
  await test.step('配甲在 WS-001 登记本机输出', async () => {
    await select(page, 'WS-001')
    await press(area(page), '新建本机指标')
    await add(page, 'temperature', 'SELF')
    await add(page, 'humidity', 'SELF')
    await effective(page, t0)
    await confirm(page, 'acquisition/metric', 2)
    await count(page, '本机指标', 2)
    await button(page, '退出登录').click()
    await expect(heading(page, '登录工作台')).toBeVisible()
  })
  await test.step('维甲接线，反查两个指标并按键核对', async () => {
    await start(page, '维甲', 'CJ-003')
    await openAction(page, 'CH01', '关联传感器')
    await choose(page, 'YB-001')
    await dialog(page).getByLabel('用途', { exact: true }).fill('振弦测温')
    await effective(page, t0)
    await confirm(page, 'connections/change', 1)
    await count(page, '可见接线', 1)
    await page.reload()
    await select(page, 'CJ-003')
    await reverse(page, 'CH01', 'YB-001')
    await picture(page, info, 'V02-reverse')
    await press(row(page, 'CH01'), '打开采集仪')
    await openAction(page, 'CH01', '核对归属')
    const found = await resolve(page, 'frequency')
    expect(found.connection.start.peer.deviceCode).toBe('YB-001')
    await back(page)
    await select(page, 'WS-001')
    await count(page, '本机指标', 2)
    await press(area(page), '归属试查')
    for (const key of ['humidity', 'temperature']) {
      const local = await resolve(page, key)
      expect(local.connectionState).toBe('不适用')
      expect(local.metric.definition.nature).toBe('SELF')
      expect(local.metric.channelId).toBeUndefined()
    }
    await picture(page, info, 'V02-local')
    expect((await db.query('select count(*)::int n from devices')).rows[0].n).toBe(40)
  })
  mark(info, 'V02', 'CJ-003 × 1/2, WS-001 × 2, YB-001, 40 devices')
})

async function identities(id: string) {
  const { rows } = await db.query('select c.code,c.id channel,m.id metric,m.metric_key from device_channels c ' +
    'join device_metrics m on m.device_id=c.device_id and m.channel_id=c.id where c.device_id=$1 order by c.code,m.metric_key', [id])
  expect(new Set(rows.map(r => r.channel)).size).toBe(32)
  expect(new Set(rows.map(r => r.metric)).size).toBe(64)
  const snapshot = rows.map(r => [r.code, r.channel, r.metric_key, r.metric])
  record('acquisition-identities', { owner: id, rows: JSON.stringify(snapshot) })
  return rows
}
async function wireCounts(id: string, current: number, total: number) {
  const { rows } = await db.query('select count(*)::int total, count(*) filter(where valid_to is null)::int active ' +
    'from device_connections where device_id=$1', [id])
  expect(rows).toEqual([{ total, active: current }])
  record('acquisition-counts', { owner: id, total, current })
}
test('采集验收 V03 · 按型号配置、批量接线、换件边界和本机输出', async ({ page }, info) => {
  const { devices, t0, t1 } = seed()
  const id = devices['CJ-001'].deviceId
  const root = area(page), panel = dialog(page)
  await test.step('按 MC-3200 生成 32/64 并核对首末行', async () => {
    await start(page, '维全', 'CJ-001')
    await press(root, '按型号生成')
    await panel.getByLabel('启用所选通道和指标').check()
    await expect(panel).toContainText('已选 32 路 · 通道指标 64 · 本机指标 0')
    await effective(page, t0, '预览生成清单')
    await expect(panel.locator('[data-batch-row="1"]')).toContainText('CH01')
    await press(panel, '下一页')
    await expect(panel.locator('[data-batch-row="32"]')).toContainText('CH32')
    await confirm(page, 'acquisition/generate', 32)
    await count(page, '物理位置', 32)
    await count(page, '启用位置', 32)
    await count(page, '通道指标', 64)
    await wireCounts(id, 0, 0)
  })
  const before = await identities(id)
  await test.step('粘贴 32 行，一次确认并反查第七路', async () => {
    await press(root, '批量接线')
    const lines = Array.from({ length: 32 }, (_, i) => 'CH' + String(i + 1).padStart(2, '0') + '\tYB-' + String(i + 1).padStart(3, '0'))
    await panel.getByLabel(/粘贴接线表/).fill(lines.join('\n'))
    await press(panel, '解析并核对')
    await panel.getByLabel('统一用途').fill('振弦测温')
    await effective(page, t0, '预览接线清单')
    for (const n of [1, 7, 32]) {
      if (n === 32) await press(panel, '下一页')
      const entry = panel.locator('[data-batch-row="' + n + '"]')
      const [channel, peer] = lines[n - 1]!.split('\t')
      await expect(entry).toContainText(channel!)
      await expect(entry).toContainText(peer!)
    }
    await confirm(page, 'connections/change', 32)
    await count(page, '可见接线', 32)
    await wireCounts(id, 32, 32)
    await reverse(page, 'CH07', 'YB-007')
    await picture(page, info, 'V03-reverse')
    await press(row(page, 'CH07'), '打开采集仪')
  })
  await test.step('10:00 同一时刻换件，核对全部 ID 和历史区间', async () => {
    await openAction(page, 'CH07', '更换传感器')
    await choose(page, 'YB-033')
    await effective(page, t1)
    await expect(panel.locator('[data-batch-row="1"]')).toContainText('YB-007')
    await expect(panel.locator('[data-batch-row="1"]')).toContainText('YB-033')
    await confirm(page, 'connections/change', 1)
    await expect(row(page, 'CH07')).toContainText('YB-033')
    await wireCounts(id, 32, 33)
    expect(await identities(id)).toEqual(before)
    await openAction(page, 'CH07', '核对归属')
    const key = before.find(r => r.code === 'CH07' && r.metric_key === 'frequency')
    for (const [delta, micros, code] of [[-1000, '', 'YB-007'], [-1000, '999999', 'YB-007'], [0, '', 'YB-033']] as const) {
      const r = await resolve(page, 'frequency', when(t1, delta), micros)
      expect(r.connection.peerId).toBe(devices[code].deviceId)
      expect(r.metric.metricId).toBe(key.metric)
      expect(r.channel.channelId).toBe(key.channel)
      await picture(page, info, 'V03-' + code + micros)
      record('acquisition-boundary', { at: r.at, channel: r.channel.channelId, metric: r.metric.metricId,
        connection: r.connection.connectionId, peer: r.connection.peerId })
    }
    await press(root, '设备连接')
    const history = page.waitForResponse(r => r.url().endsWith(prefix + 'connections/list') && r.request().postDataJSON().history === true)
    await root.getByLabel('包含历史接线').check()
    expect((await (await history).json()).total).toBe('33')
  })
  await test.step('单列本机供电电压和机箱温度，重新打开核对 66 项', async () => {
    await press(root, '通道')
    await press(root, '新建本机指标')
    await add(page, 'voltage', 'SELF', 'supply_voltage')
    await add(page, 'temperature', 'SELF', 'cabinet_temperature')
    await effective(page, t1)
    await confirm(page, 'acquisition/metric', 2)
    await page.reload()
    await select(page, 'CJ-001')
    await count(page, '通道指标', 64)
    await count(page, '本机指标', 2)
    await count(page, '总指标', 66)
    await count(page, '可见接线', 32)
    expect(await identities(id)).toEqual(before)
    await picture(page, info, 'V03-66')
  })
  mark(info, 'V03', '32 channels, 64 channel metrics, 2 local metrics, 32/33 connections, identity and bounds')
})

async function fits(page: Page, name: string, primary: Locator) {
  await expect(primary).toBeVisible()
  await expect.poll(() => page.evaluate(() => document.documentElement.scrollWidth - innerWidth)).toBeLessThanOrEqual(0)
  const width = page.viewportSize()!.width
  const target = await primary.boundingBox()
  expect(target!.width).toBeGreaterThanOrEqual(44)
  expect(target!.height).toBeGreaterThanOrEqual(44)
  record('acquisition-layout', { engine: test.info().project.name, width, name, pixelRatio: await page.evaluate(() => devicePixelRatio),
    targetWidth: target!.width, targetHeight: target!.height })
}

test('采集验收 V04 · 响应式布局、键盘与粘贴原行', async ({ page, browser }, info) => {
  test.setTimeout(240_000)
  const root = area(page), panel = dialog(page)
  const channel = row(page, 'CH01')
  const display = async (w: number, h: number) => {
    await page.setViewportSize({ width: w, height: h })
    await expect(page.locator('.workspace')).toHaveAttribute('data-navigation', w < 992 ? 'drawer' : 'desktop')
  }
  await test.step('读甲只见获准操作，窄屏保留接线限制', async () => {
    await start(page, '读甲', 'CJ-001')
    await expect(root).toContainText('接线未核验')
    await expect(root).not.toContainText('YB-017')
    await expect(button(page, '新建通道')).toHaveCount(0)
    await expect(button(page, '批量接线')).toHaveCount(0)
    await display(390, 844)
    await fits(page, '只读通道', channel.getByRole('button', { name: '详情' }))
    await expect(row(page, 'CH17')).toContainText('关联详情受限')
    await picture(page, info, 'V04-restricted')
    await display(1440, 900)
    await button(page, '退出登录').click()
    await expect(heading(page, '登录工作台')).toBeVisible()
  })
  await start(page, '维全', 'CJ-001')
  for (const [w, h] of [[1440, 900], [768, 1024], [390, 844], [360, 800]] as const) {
    await test.step('视口 ' + w + '×' + h + ' 核对入口、卡片、差异及历史', async () => {
      await display(w, h)
      await press(root, '通道')
      await fits(page, '新建通道', button(page, '新建通道'))
      await expect(channel).toContainText('已启用')
      await expect(channel).toContainText('VW')
      await expect(channel).toContainText('frequency')
      if (w <= 390) await expect(root.getByRole('list', { name: '通道列表' })).toBeVisible()
      if (w === 1440) await expect(root.getByRole('table', { name: '通道列表' })).toBeVisible()
      await picture(page, info, 'V04-' + w)
      await press(root, '批量接线')
      await panel.getByLabel(/粘贴接线表/).fill('通道编号\t传感器编码\nCH01\tYB-001\n\nCH02\t')
      await press(panel, '解析并核对')
      const line = panel.locator('[data-wire-line="4"]')
      await expect(line.getByLabel('通道编号')).toBeFocused()
      await line.getByLabel('传感器编码').fill('YB-002')
      await expect(line.getByLabel('传感器编码')).toHaveValue('YB-002')
      await fits(page, '粘贴编辑', button(page, '解析并核对'))
      await picture(page, info, 'V04-paste-' + w)
      await press(panel, '取消')
      await press(root, '型号对比')
      await expect(root).toContainText('现场配置与当前能力的差异')
      await fits(page, '差异', button(page, '按型号生成'))
      const loaded = waitFor(page, 'acquisition/history')
      await press(root, '配置历史')
      const response = await loaded
      const events = await response.json()
      expect(response.status()).toBe(200)
      expect(events.items.length).toBeGreaterThan(0)
      await expect(root).toContainText('操作号')
      await fits(page, '配置历史', button(page, '筛选历史'))
      const first = root.locator('[data-batch-row]').first()
      await expect(first.locator('summary')).toBeVisible()
      await first.locator('summary').press('Enter')
      await expect(first.locator('summary')).toHaveAttribute('aria-expanded', 'true')
    })
  }
  await test.step('以 200% 等效视口用键盘打开详情、返回并复核原筛选与焦点', async () => {
    const zoom = await browser.newPage({ baseURL: origin, ignoreHTTPSErrors: true, locale: 'zh-CN',
      viewport: { width: 720, height: 450 }, deviceScaleFactor: 2 })
    captureRequests(zoom, info)
    try {
      await start(zoom, '维全', 'CJ-001')
      expect(await zoom.evaluate(() => devicePixelRatio)).toBe(2)
      await button(zoom, '通道').press('Enter')
      await row(zoom, 'CH01').getByRole('button', { name: '详情' }).press('Enter')
      await expect(dialog(zoom)).toContainText('通道 ID')
      await fits(zoom, '200% 详情', dialog(zoom).getByRole('button', { name: '管理指标' }))
      await zoom.keyboard.press('Escape')
      await expect(dialog(zoom)).toHaveCount(0)
      await button(zoom, '返回台账').press('Enter')
      await expect(field(zoom, '关键词')).toHaveValue('CJ-001')
      await expect.poll(() => zoom.evaluate(() => !!document.activeElement?.closest('[data-record-key]'))).toBe(true)
      await picture(zoom, info, 'V04-back')
    } finally { await zoom.close() }
  })
  await wireCounts(seed().devices['CJ-001'].deviceId, 32, 32)
  mark(info, 'V04', '1440, 768, 390, 360, 720 CSS pixels, 44px, line 4, focus')
})

test('采集验收 V05 · 跨页选择、延迟读取、编辑撤权和切换身份', async ({ page, browser }, info) => {
  test.setTimeout(240_000)
  const root = area(page), panel = dialog(page)
  const { devices, users, t1 } = seed()
  const operator = users['维甲']
  const owner = devices['CJ-001'].deviceId
  const before = await identities(owner)
  await test.step('显式选 20 行跨两页，改变筛选后核对全量预览请求', async () => {
    await start(page, '维甲', 'CJ-001')
    await root.getByLabel('全选本页可操作通道').check()
    await expect(root).toContainText('已选 20 / 100')
    await root.getByLabel('选择通道 CH01', { exact: true }).uncheck()
    await press(root, '下一页')
    await root.getByLabel('选择通道 CH21', { exact: true }).check()
    await root.getByLabel('编号或名称').fill('CH02')
    await press(root, '筛选通道')
    await press(root, '保留选择并筛选')
    await expect(root.locator('[data-record-key]')).toHaveCount(1)
    await expect(root).toContainText('已选 20 / 100')
    await press(root, '批量追加指标')
    await add(page, 'resistance', 'RAW')
    await expect(panel).toContainText('选中通道 20 · 待追加 20 个指标')
    await panel.locator('input[type=datetime-local]').first().fill(when(t1))
    await panel.getByLabel('事由').fill('验收样本补登 V05')
    const done = waitFor(page, 'acquisition/metric-preview')
    await press(panel, '预览变更')
    const preview = await done
    const rows: { rowNumber: number; channel: { channelId: string } }[] = preview.request().postDataJSON().rows
    const expected = [...new Set(before.filter(r => r.code >= 'CH02' && r.code <= 'CH21').map(r => r.channel))]
    expect(rows.map(v => v.channel.channelId)).toEqual(expected)
    expect(rows.map(v => v.rowNumber)).toEqual(Array.from({ length: 20 }, (_, i) => i + 1))
    const body = await preview.json()
    expect(JSON.stringify(body)).not.toContain('YB-021')
    if (preview.status() === 200) {
      expect(body.preview.rows).toHaveLength(20)
      expect(body.preview.previewToken).toBeUndefined()
      await expect(panel).toContainText('整单未提交')
    } else {
      expect([403, 404]).toContain(preview.status())
    }
    await expect(button(page, '确认提交')).toHaveCount(0)
    await picture(page, info, 'V05-selection')
    await page.keyboard.press('Escape')
    await expect(panel).toHaveCount(0)
    await press(root, '重置筛选')
    await press(root, '清空选择并筛选')
    await expect(root).toContainText('已选 0 / 100')
    await expect(row(page, 'CH01')).toBeVisible()
  })
  await test.step('延迟 CJ-001 的过滤响应，切到 CJ-003 后再放行', async () => {
    let held = false, settled = false, release!: () => void
    const gate = new Promise<void>(done => { release = done })
    await page.route('**' + prefix + 'acquisition/channels', async route => {
      if (route.request().postDataJSON().keyword !== 'CH07') return route.continue()
      const response = await route.fetch()
      held = response.ok()
      await gate
      await route.fulfill({ response }).catch(() => undefined)
      settled = true
    })
    await root.getByLabel('编号或名称').fill('CH07')
    await press(root, '筛选通道')
    await expect.poll(() => held).toBe(true)
    await back(page)
    await select(page, 'CJ-003')
    release()
    await expect.poll(() => settled).toBe(true)
    await count(page, '物理位置', 0)
    await expect(root).not.toContainText('CH07')
    await page.unroute('**' + prefix + 'acquisition/channels')
    await back(page)
  })
  await test.step('编辑中另一会话撤销授权，下一请求拒绝且轮询在 32 秒内擦除', async () => {
    await select(page, 'CJ-001')
    await openAction(page, 'CH01', '编辑通道')
    await panel.getByLabel('通道名称').fill('撤权前现场草稿')
    const admin = await device(browser)
    await asAdmin(admin)
    await revoke(admin, '/system/grants/' + operator.grant.id)
    const started = performance.now()
    const denied = await page.request.get(prefix + 'acquisition/summary', {
      params: { deviceId: owner }, headers: { Accept: 'application/protojson' },
    })
    expect(denied.status()).toBe(403)
    expect(await denied.text()).not.toMatch(/CH01|YB-001|frequency/)
    record('acquisition-requests', { engine: info.project.name, path: prefix + 'acquisition/summary',
      requestId: denied.headers()['x-request-id'], status: denied.status() })
    await page.bringToFront()
    await expect(root).toHaveCount(0, { timeout: 32000 })
    await expect(panel).toHaveCount(0)
    const elapsed = Math.round(performance.now() - started)
    expect(elapsed).toBeLessThanOrEqual(32000)
    record('acquisition-revocation', { engine: info.project.name, elapsed, selected: 20, status: denied.status() })
    await admin.close()
    await picture(page, info, 'V05-revoked')
  })
  await test.step('后退、同一账号重登、切为只读岗，均无旧数据回填', async () => {
    await page.goto('/account')
    await page.goBack()
    await expect(button(page, '退出登录')).toBeVisible()
    await expect(root).toHaveCount(0)
    await expect(page.locator('input[value="撤权前现场草稿"]')).toHaveCount(0)
    await button(page, '退出登录').click()
    await expect(heading(page, '登录工作台')).toBeVisible()
    await login(page, operator.username, adminPassword)
    await page.goto(path)
    await expect(heading(page, '403 · 无权访问此页面')).toBeVisible()
    await expect(root).toHaveCount(0)
    await button(page, '退出登录').click()
    await expect(heading(page, '登录工作台')).toBeVisible()
    await start(page, '读甲', 'CJ-001')
    await expect(row(page, 'CH01')).not.toContainText('撤权前现场草稿')
    await expect(button(page, '批量追加指标')).toHaveCount(0)
    await expect(panel).toHaveCount(0)
  })
  await wireCounts(owner, 32, 32)
  expect(await identities(owner)).toEqual(before)
  mark(info, 'V05', '20 explicit targets, stale read discarded, revoked 403, session cleared, relogin')
})

test('采集验收 K09 · 断开成功换件的回执', async ({ page }, info) => {
  const { t1, devices } = seed()
  const owner = devices['CJ-001'].deviceId
  await start(page, '维全', 'CJ-001')
  await wireCounts(owner, 32, 32)
  await test.step('换件确认后隔离服务端回执', async () => {
    await openAction(page, 'CH07', '更换传感器')
    await choose(page, 'YB-033')
    await effective(page, t1)
  })
  let attempts = 0, operationId = ''
  await page.route('**' + prefix + 'connections/change', async route => {
    attempts++
    const response = await route.fetch()
    const { receipt } = await response.json()
    operationId = receipt.operationId
    record('acquisition-disconnected', { operationId, requestId: receipt.requestId, target: receipt.targetId, status: response.status() })
    record('acquisition-requests', { engine: info.project.name, path: prefix + 'connections/change',
      requestId: response.headers()['x-request-id'], status: response.status() })
    await route.abort('failed')
  })
  const panel = dialog(page)
  for (const item of await panel.getByRole('checkbox').all()) await item.check()
  await press(panel, '确认提交')
  await expect(panel).toContainText('结果待核对')
  await expect(panel).toContainText(operationId)
  await expect(panel).not.toContainText('办理完成')
  await expect(button(page, '确认提交')).toHaveCount(0)
  await expect(button(page, '核对本次操作')).toBeVisible()
  await wireCounts(owner, 32, 33)
  await picture(page, info, 'K09-uncertain')
  expect(attempts).toBe(1)
})

test('采集验收 K09 · 重启正式服务后以原操作号查回执', async ({ page }, info) => {
  const { users } = seed()
  const old = JSON.parse(readFileSync(join(out, 'acquisition-disconnected.ndjson'), 'utf8'))
  await enter(page, users['维全'].username)
  await button(page, '操作核对').click()
  const panel = dialog(page)
  await panel.getByLabel('操作类型').selectOption('acquisition')
  await panel.getByLabel('业务操作编号').fill(old.operationId)
  const lookup = waitFor(page, 'acquisition/operation')
  await test.step('核对原业务操作号及行明细', () => press(panel, '查询办理结果'))
  const { receipt, rows } = await (await lookup).json()
  expect(receipt).toMatchObject({ operationId: old.operationId, requestId: old.requestId, targetId: old.target, outcome: 'SUCCESS' })
  expect(rows).toHaveLength(1)
  await expect(panel).toContainText(old.requestId)
  await expect(panel).toContainText('YB-007')
  await expect(panel).toContainText('YB-033')
  await wireCounts(old.target, 32, 33)
  const { rows: [event] } = await db.query('select e.id, a.id audit, e.action, e.row_count details from device_acquisition_events e ' +
    'join audit_logs a on a.request_id=e.request_id::text and a.actor_id=e.actor_id and a.operation_id=e.operation_id ' +
    "and a.result='SUCCESS' and a.category='SECURITY' where e.operation_id=$1 and e.request_id=$2", [old.operationId, old.requestId])
  expect(event?.details).toBe(1)
  record('acquisition-audit', { operationId: old.operationId, requestId: old.requestId, ...event })
  await picture(page, info, 'K09-recovered')
  mark(info, 'K09', 'connection aborted after commit, restarted, verified original receipt, 32/33')
})
