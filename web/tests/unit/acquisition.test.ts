import { randomUUID } from 'node:crypto'
import { create } from '@bufbuild/protobuf'
import { expect, it } from 'vitest'
import { deviceRoutes as routes } from '@/features/device/api'
import { instant, parseWires, verifySubmission, wireErrors } from '@/features/device/acquisition/helpers'
import { AcquisitionPreviewSchema } from '@/gen/device/v1/acquisition_pb'
import { makeClient } from '@/lib/client'

const requestId = randomUUID(), operationId = randomUUID(), deviceId = randomUUID(), other = randomUUID()
const target = { device: { deviceId, expectedVersion: '1', expectedMembershipVersion: '1', catalogStamp: 'a' } }
const headers = { 'Content-Type': 'application/protojson', 'X-Request-ID': requestId }
const client = (body: (clientRequestId: string) => object) => makeClient({
  epoch: () => 1, csrf: () => 'a'.repeat(43), expired() {},
  fetch: async (_, init) => new Response(JSON.stringify(body(new Headers(init?.headers).get('X-Client-Request-ID')!)), { headers }),
})
const line = { rowNumber: 7, channelCode: 'CH07', action: 'CONNECT', warnings: [], changes: [],
  previousMetrics: [], metrics: [], metricDrafts: [] }
const preview = { rows: [{ ...line, result: 'READY' }], previewToken: 'a'.repeat(43), expiresAt: '2030-01-01T00:00:00Z',
  confirmations: [], channels: 0, channelMetrics: 0, localMetrics: 0, skipped: 0, similar: [] }

it('F42 · 粘贴保留原表行号和前导零，识别规范化后重复和超限行', () => {
  const rows = parseWires('通道编号\t传感器编码\r\n 01\t000007 \n\n ch07\t YB-007\nCH07\tYB-033\nCH08\tx\ty\nCH09\t')
  expect(rows.map(x => x.rowNumber)).toEqual([2, 4, 5, 6, 7])
  expect(rows[0]).toMatchObject({ channelCode: '01', peerCode: '000007' })
  const errors = wireErrors(rows)
  expect([...errors.keys()]).toEqual([5, 6, 7])
  expect(errors.get(5)).toContain('第 4 行')
  expect([...wireErrors(parseWires(Array.from({ length: 101 }, (_, i) => 'CH' + i + '\tYB-001').join('\n'))).keys()]).toEqual([101])
})

it('F34 · 北京时间前一微秒严格落在交接前，拒绝歧义时刻', () => {
  const left = instant('2026-12-24T09:59:59.999999')!, right = instant('2026-12-24T10:00')!
  expect(left.seconds + 1n).toBe(right.seconds)
  expect(left.nanos).toBe(999999000)
  expect(Number(right.seconds) * 1000).toBe(Date.parse('2026-12-24T02:00:00Z'))
  for (const bad of ['2026-02-29T10:00', '2026-01-01T24:00', '2026-06-05T00:00:00.0000001', '2026-12-24T02:00Z']) {
    expect(instant(bad)).toBeUndefined()
  }
})

it('V07 X15 X16 X30 · 错设备、汇总不一致、错误操作号不能进入工作区', async () => {
  const summary = { target, physicalCount: 1, logicalCount: 0, enabledCount: 1, channelMetrics: 2,
    localMetrics: 0, totalMetrics: 2, restricted: true, state: '接线未核验', allowedActions: [] }
  const current = client(() => ({ summary }))
  await current(routes.getAcquisitionSummary, { deviceId })
  await expect(current(routes.getAcquisitionSummary, { deviceId: other })).rejects.toMatchObject({ uncertain: false })
  await expect(client(() => ({ summary: { ...summary, totalMetrics: 3 } }))(routes.getAcquisitionSummary, { deviceId }))
    .rejects.toMatchObject({ uncertain: false })
  await expect(client(() => ({ deviceId: other, items: [], total: '0' }))(routes.listAcquisitionChannels, { deviceId }))
    .rejects.toMatchObject({ uncertain: false })
  const history = client(() => ({ deviceId, items: [{ eventId: randomUUID(), operationId, requestId,
    recordedAt: preview.expiresAt, action: 'CONNECT', version: '1', rows: [], targetId: deviceId }], total: '1' }))
  await history(routes.listAcquisitionHistory, { deviceId, operationId })
  await expect(history(routes.listAcquisitionHistory, { deviceId, operationId: other })).rejects.toMatchObject({ uncertain: false })
})

it('V07 X28 · 阻断整单时不得交付确认凭据，拒绝串行和串通道', async () => {
  const call = (patch: object) => client(() => ({ preview: { ...preview, ...patch } }))(routes.previewConnectionChange, {
    action: 'CONNECT', rows: [{ rowNumber: 7, channelCode: 'CH07' }],
  })
  await call({})
  const blocked = { rows: [{ ...line, result: 'BLOCKED' }] }
  await call({ ...blocked, previewToken: undefined, expiresAt: undefined })
  await expect(call(blocked)).rejects.toMatchObject({ uncertain: false })
  for (const patch of [{ rowNumber: 8 }, { channelCode: 'CH08' }, { action: 'REPLACE' }]) {
    await expect(call({ rows: [{ ...line, result: 'READY', ...patch }] })).rejects.toMatchObject({ uncertain: false })
  }
})

it('V07 X29 · 首次提交拒绝错请求、错目标、错回执和部分成功，保留业务号待核对', async () => {
  const frozen = create(AcquisitionPreviewSchema, { rows: preview.rows })
  const call = (patch = {}, result = {}) => client(clientRequestId => ({
    receipt: { requestId, clientRequestId, targetId: deviceId, outcome: 'SUCCESS', operationId, version: '2', ...patch },
    rows: [{ ...line, result: 'SUCCESS' }], total: '1', ...result,
  }))(routes.saveConnectionChange, { operationId, previewToken: preview.previewToken, confirmations: [] }, undefined, false,
    (reply, exchange) => verifySubmission(frozen, reply, { ...exchange, targetId: deviceId, operationId }))
  await call()
  const uncertain = { uncertain: true, operationId }
  for (const patch of [{ operationId: other }, { targetId: other }, { requestId: other }, { clientRequestId: other },
    { version: '0' }, { version: undefined }, { outcome: 'FAILED' }]) {
    await expect(call(patch)).rejects.toMatchObject(uncertain)
  }
  for (const result of [{ rows: [] }, { total: '2' }, { rows: [{ ...line, rowNumber: 8, result: 'SUCCESS' }] },
    { rows: [{ ...line, result: 'SKIPPED' }] }]) {
    await expect(call({}, result)).rejects.toMatchObject(uncertain)
  }
})
