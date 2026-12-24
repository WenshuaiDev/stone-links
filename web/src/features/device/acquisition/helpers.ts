import { timestampFromDate, type Timestamp } from '@bufbuild/protobuf/wkt'
import { dateTime } from '@/lib/utils'
import type { Receipt } from '@/gen/device/v1/shared_pb'
import type { AcquisitionChannel, AcquisitionPreview, AcquisitionRow, ChannelGroup, DeviceMetric, MetricStandard } from '@/gen/device/v1/acquisition_pb'

export const valueTypes: Record<string, string> = { INTEGER: '整数', DECIMAL: '小数', BOOLEAN: '布尔', TEXT: '文本' }
export const natures: Record<string, string> = { RAW: '原始测量', CONVERTED: '仪器换算', SELF: '设备自身', DIAGNOSTIC: '诊断' }
export const purposes: Record<string, string> = {
  EXTERNAL: '直接外接', INTERNAL: '内部采集 · 本机元件', BUILTIN: '内部采集 · 独立内置设备', SHARED: '共享接口',
}
export const kinds: Record<string, string> = { PHYSICAL: '物理位置', LOGICAL: '逻辑位置' }
export const decisions: Record<string, string> = {
  'device.item.manage_connection': '接线变更', 'device.item.manage_channel': '通道变更', 'device.item.manage_metric': '实际指标变更',
  CAPABILITY: '型号能力变更', INVALID_ARGUMENT: '参数不符合要求', STATE_CONFLICT: '状态冲突',
  CREATE: '新增', UPDATE: '编辑', DELETE: '删除', DISABLE: '停用', ENABLE: '启用', END: '结束使用',
  CONNECT: '关联', REPLACE: '更换', DISCONNECT: '解除', SWITCH: '切换模式', CLEAR: '清空', GENERATE: '生成',
  READY: '可提交', BLOCKED: '需修正', SKIPPED: '相同跳过', SUCCESS: '已完成',
  ENABLED: '已启用', DISABLED: '已停用', PENDING: '待启用', RETIRED: '已退役', UNKNOWN: '管理状态未知',
  RESTRICTED: '关联详情受限', UNVERIFIED: '接线未核验', CONNECTED: '已接线', DISCONNECTED: '未接线',
  UNRECORDED: '无记载', NOT_APPLICABLE: '不适用', MATCHED: '已匹配', NO_MATCH: '无匹配指标',
  NOT_CONFIGURED: '未配置', PARTIAL: '部分配置', REVIEW: '需要核对', COMPLETE: '配置完整', INACTIVE: '暂无启用项',
}
export const label = (v: string) => decisions[v] ?? v
export const channelTarget = (c: AcquisitionChannel) => ({ channelId: c.channelId, expectedVersion: c.version })
export const metricTarget = (m: DeviceMetric) => ({ metricId: m.metricId, expectedVersion: m.version })
export const numeric = (kind?: string) => kind === 'DECIMAL' || kind === 'INTEGER'
export const describe = (s: MetricStandard) => [s.name, s.code, valueTypes[s.valueType], s.quantity, s.unit].filter(Boolean).join(' · ')
export const codeAt = (group: Pick<ChannelGroup, 'prefix' | 'start' | 'width'>, index: number) =>
  group.prefix.trim().toUpperCase() + String(group.start + index).padStart(group.width, '0')
export const replaceAt = <T,>(list: T[], index: number, patch: Partial<T>): T[] =>
  list.map((item, i) => i === index ? { ...item, ...patch } : item)
export const removeAt = <T,>(list: T[], index: number) => list.filter((_, i) => i !== index)
export const contains = (array: string[], value: string) =>
  array.includes(value) ? array.filter(x => x !== value) : [...array, value]

// Browser datetime-local controls only retain milliseconds. Keep the subsecond
// part in a decimal string until the conversion to a protobuf Timestamp.
export function instant(text: string) {
  const m = /^(\d{4}-\d\d-\d\d)[T ]([01]\d|2[0-3]):([0-5]\d)(?::([0-5]\d)(?:\.(\d{1,6}))?)?$/.exec(text.trim())
  if (!m || m[1]!.startsWith('0000')) return
  const date = new Date(m[1]!)
  if (Number.isNaN(date.getTime()) || date.toISOString().slice(0, 10) !== m[1]) return
  const result = timestampFromDate(new Date(m[1] + 'T' + m[2] + ':' + m[3] + ':' + (m[4] ?? '00') + '+08:00'))
  result.nanos = Number((m[5] ?? '').padEnd(6, '0')) * 1000
  return result
}

export const time = (v?: Timestamp) => v ? dateTime(v) + (v.nanos ? '.' + String(v.nanos).padStart(9, '0').slice(0, 6) : '') : '未记录'
export const interval = (from?: Timestamp, to?: Timestamp) => time(from) + ' 至 ' + (to ? time(to) + '（不含）' : '持续')
export const now = () => dateTime(timestampFromDate(new Date())).replace(' ', 'T')

export type WireLine = { rowNumber: number; channelCode: string; peerCode: string; purpose?: string; start?: string; malformed?: boolean }
export function parseWires(text: string): WireLine[] {
  const rows: WireLine[] = []
  for (const [index, raw] of text.split(/\r\n?|\n/).entries()) {
    if (!raw.trim()) continue
    const cells = raw.split('\t').map(v => v.trim())
    if (!rows.length && cells.length === 2 && cells[0] === '通道编号' && cells[1] === '传感器编码') continue
    rows.push({ rowNumber: index + 1, channelCode: cells[0] ?? '', peerCode: cells[1] ?? '', malformed: cells.length !== 2 })
  }
  return rows
}
export function wireErrors(rows: WireLine[]) {
  const seen = new Map<string, number>()
  const errors = new Map<number, string>()
  const valid = /^[A-Za-z\d][A-Za-z\d._-]{0,63}$/
  for (const [i, line] of rows.entries()) {
    const key = line.channelCode.trim().toUpperCase()
    if (i >= 100) errors.set(line.rowNumber, '一次最多 100 行，请分单')
    else if (line.malformed) errors.set(line.rowNumber, '每行需要两列，请核对并编辑原行')
    else if (!valid.test(key)) errors.set(line.rowNumber, '通道编号格式不正确')
    else if (!valid.test(line.peerCode.trim())) errors.set(line.rowNumber, '传感器编码格式不正确')
    else if (seen.has(key)) errors.set(line.rowNumber, '与第 ' + seen.get(key) + ' 行通道重复')
    else if (line.start && !instant(line.start)) errors.set(line.rowNumber, '现场时间格式不正确')
    else seen.set(key, line.rowNumber)
  }
  return errors
}

// A first submission must belong to this exchange and the whole frozen
// preview. An explicit lookup or idempotent replay returns the original IDs.
export function verifySubmission(
  preview: AcquisitionPreview,
  reply: { receipt?: Receipt; rows: AcquisitionRow[]; total: bigint },
  expected: { requestId: string; clientRequestId?: string; operationId: string; targetId?: string },
) {
  const { receipt, rows, total } = reply
  if (!receipt || !receipt.targetId || !receipt.version || receipt.outcome !== 'SUCCESS' ||
    receipt.requestId !== expected.requestId || !receipt.clientRequestId || receipt.clientRequestId !== expected.clientRequestId ||
    receipt.operationId !== expected.operationId || expected.targetId && receipt.targetId !== expected.targetId ||
    rows.length !== preview.rows.length || total !== BigInt(rows.length) || !rows.length) throw new Error()
  for (const [index, frozen] of preview.rows.entries()) {
    const row = rows[index]!
    if (row.rowNumber !== frozen.rowNumber || row.action !== frozen.action ||
      row.result !== (frozen.result === 'SKIPPED' ? 'SKIPPED' : 'SUCCESS') ||
      frozen.channelCode && row.channelCode !== frozen.channelCode ||
      frozen.channel?.channelId && row.channel?.channelId !== frozen.channel.channelId ||
      frozen.peer && row.connection?.peerId !== frozen.peer.deviceId ||
      frozen.previousConnection && row.previousConnection?.connectionId !== frozen.previousConnection.connectionId ||
      frozen.validFrom && (frozen.validFrom.seconds !== row.validFrom?.seconds || frozen.validFrom.nanos !== row.validFrom.nanos)) throw new Error()
  }
}
