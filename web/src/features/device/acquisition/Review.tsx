import { useEffect, useRef, useState, type ReactNode } from 'react'
import { api } from '@/app/session'
import { FormActions } from '@/components/layout'
import { AccordionItem, Button, StateTag } from '@/components/ui'
import { DraftGuard } from '@/features/access/Shared'
import type { Receipt } from '@/gen/device/v1/shared_pb'
import type {
  AcquisitionEvent, AcquisitionPreview, AcquisitionRow, DeviceMetric, StandardReferences,
} from '@/gen/device/v1/acquisition_pb'
import { deviceRoutes as routes, reasons } from '../api'
import { Changes, Codes, firstPage, Pager, refreshRecords, useExpiry, useTask } from '../shared'
import { contains, describe, interval, label, natures, time, valueTypes, verifySubmission } from './helpers'
import { CapabilitySummary } from './CapabilitySummary'
import { Toggle } from './Controls'

type Write = 'saveMetricStandard' | 'deleteMetricStandard' | 'saveModelCapability' | 'saveChannelChange'
  | 'saveMetricChange' | 'generateChannels' | 'saveConnectionChange'
type Result = { receipt?: Receipt; rows: AcquisitionRow[]; total: bigint }

function save(method: Write, data: { operationId: string; previewToken: string; confirmations: string[] }, signal: AbortSignal,
  verify: (reply: Result, exchange: { requestId: string; clientRequestId?: string }) => void): Promise<Result> {
  switch (method) {
    case 'saveMetricStandard': return api(routes.saveMetricStandard, data, signal, false, verify)
    case 'deleteMetricStandard': return api(routes.deleteMetricStandard, data, signal, false, verify)
    case 'saveModelCapability': return api(routes.saveModelCapability, data, signal, false, verify)
    case 'saveChannelChange': return api(routes.saveChannelChange, data, signal, false, verify)
    case 'saveMetricChange': return api(routes.saveMetricChange, data, signal, false, verify)
    case 'generateChannels': return api(routes.generateChannels, data, signal, false, verify)
    case 'saveConnectionChange': return api(routes.saveConnectionChange, data, signal, false, verify)
  }
}

export function ReferenceRows({ references: refs }: { references: StandardReferences }) {
  return <section className="acq-stack">
    {refs.modelCount !== undefined && <>
      <h4>可见型号 {String(refs.modelCount)}</h4>
      <ul className="list-group list-group-flush">
        {refs.items.map(r => r.model && <li className="list-group-item" key={r.model.modelId}>
          <strong>{r.model.code} · {r.model.name} · 修订 {String(r.revision)}</strong>
        </li>)}
      </ul>
    </>}
    {refs.deviceCount !== undefined && refs.metricCount !== undefined && <>
      <h4>可见设备 {String(refs.deviceCount)} · 可见实际指标 {String(refs.metricCount)}</h4>
      <ul className="list-group list-group-flush">
        {refs.items.map(r => r.metric && r.device && <li className="list-group-item" key={r.metric.metricId}>
          <strong>{r.device.deviceCode} · {r.device.name}</strong> · {r.metric.channelId ? '通道 ' + r.metric.channelId : '本机'}
          <MetricLine item={r.metric} />
        </li>)}
      </ul>
    </>}
    <p className="text-secondary">只列有权查看的资料。删除资格由服务端核对全部引用。</p>
  </section>
}
export function MetricLine({ item, historical }: { item: DeviceMetric; historical?: boolean }) {
  const d = item.definition!
  return <div className="text-break">
    <strong>{d.name}</strong> · {d.metricKey} · {item.standard?.quantity} {item.standard?.unit} · {natures[d.nature ?? '']}
    {' · '}{historical && '当时'}{item.validTo && !historical ? '已结束' : d.enabled ? '已启用' : '已停用'}
    <div className="text-secondary">{interval(item.validFrom, item.validTo)} · {item.metricId}</div>
  </div>
}
function StandardLine({ standard }: { standard: NonNullable<AcquisitionRow['standard']> }) {
  return <>{describe(standard)} · {standard.natures.map(n => natures[n]).join('、')} · {standard.enabled ? '启用' : '停用'}
    <p className="text-secondary">版本 {String(standard.version)}　{standard.description || '未填说明'}</p></>
}
function Snapshot({ row: r }: { row: AcquisitionRow }) {
  const old = r.previousChannel?.configuration, current = r.channel?.configuration ?? r.channelDraft
  return <div className="acq-stack">
    {r.previousStandard && <div>原标准　<StandardLine standard={r.previousStandard} /></div>}
    {r.standard && <div>标准　<StandardLine standard={r.standard} /></div>}
    {r.standardDraft && !r.standard && <div>标准草案　{[r.standardDraft.code, r.standardDraft.name, valueTypes[r.standardDraft.valueType ?? ''],
      r.standardDraft.quantity, r.standardDraft.unit, r.standardDraft.natures.map(n => natures[n]).join('、'), r.standardDraft.description].filter(Boolean).join(' · ')}</div>}
    {r.capability && <div>
      能力修订 {String(r.capability.revision)} · 接法 {r.capability.draft?.schemes.length ?? 0} · 本机 {r.capability.draft?.localMetrics.length ?? 0}
      {r.capability.affectedDevices !== undefined && ' · 影响可见设备 ' + String(r.capability.affectedDevices)}
      <ul>{r.capability.differences.map((item, i) => <li key={i}>
        {item.before && item.after ? '修改' : item.before ? '移除' : '新增'}　{item.field}
      </li>)}</ul>
      {r.previousCapability && <AccordionItem title="原能力定义"><CapabilitySummary cap={r.previousCapability} /></AccordionItem>}
      <AccordionItem title="新能力定义"><CapabilitySummary cap={r.capability} /></AccordionItem>
    </div>}
    {old && <div>原位置　{old.name} · {old.mode} · {old.position} · {old.remark} · {old.enabled ? '启用' : '停用'} · {old.parameters.map(p => p.key + '=' + p.value).join('、')}</div>}
    {current && <div>位置　{current.code} · {current.name} · {current.mode} · {current.position} · {current.remark} · {current.enabled ? '启用' : '停用'}
      {' '}{current.parameters.map(p => p.key + '=' + p.value).join('、')}</div>}
    {r.previousConnection && <p>原接线　{r.previousConnection.start?.device?.deviceCode} · {r.previousConnection.start?.channelCode}
      {' → '}{r.previousConnection.start?.peer?.deviceCode} · {r.previousConnection.purpose} · {r.previousConnection.connectionId}
      {' '}{interval(r.previousConnection.validFrom, r.previousConnection.validTo)}</p>}
    {r.connection && <p>接线　{r.connection.start?.device?.deviceCode} · {r.connection.start?.channelCode}
      {' → '}{r.connection.start?.peer?.deviceCode} · {r.connection.purpose} · {r.connection.connectionId}
      {' '}{interval(r.connection.validFrom, r.connection.validTo)}</p>}
    {r.peer && <p>对端　{r.peer.deviceCode} · {r.peer.name} · {r.purpose}</p>}
    {r.previousMetrics.map(m => <div key={m.metricId}>原指标<MetricLine item={m} /></div>)}
    {r.metrics.map(m => <MetricLine key={m.metricId} item={m} />)}
    {r.metricDrafts.map((m, i) => <p key={i}>{m.name} · {m.metricKey} · {natures[m.nature ?? '']} · {m.enabled ? '启用' : '停用'}</p>)}
    {!r.capability && <Changes items={r.changes} />}
  </div>
}

export function ChangeRows({ rows, correct, inspect }: {
  rows: AcquisitionRow[]; correct?(line: number): void; inspect?(row: AcquisitionRow): void
}) {
  const [paging, set] = useState(firstPage)
  const offset = (paging.page - 1) * paging.pageSize
  if (!rows.length) return null
  return <>
    <ul className="list-group device-rows">{rows.slice(offset, offset + paging.pageSize).map((r, i) => {
      const code = r.channelCode ?? r.channel?.configuration?.code ?? r.channelDraft?.code ?? r.standardDraft?.code ?? r.standard?.code
      const peer = r.peer?.deviceCode ?? r.connection?.start?.peer?.deviceCode
      return <li key={i} className="list-group-item" data-batch-row={r.rowNumber}>
        <div className="d-flex flex-wrap gap-2 align-items-center">
          <strong>第 {r.rowNumber} 行　{code} {peer && ' → ' + peer}</strong>
          <StateTag tone={r.result === 'BLOCKED' ? 'red' : r.result === 'SKIPPED' ? 'gray' : 'green'}>{label(r.result)}</StateTag>
          {label(r.action)} {r.validFrom && time(r.validFrom) + ' 生效'}
        </div>
        {r.message && <p role={r.result === 'BLOCKED' ? 'alert' : undefined}>{r.field} {reasons[r.message] ?? label(r.message)}</p>}
        {r.warnings.map((w, j) => <p className="text-warning" key={j}>{w}</p>)}
        <AccordionItem title="查看内容与差异" defaultOpen={rows.length < 3}><Snapshot row={r} /></AccordionItem>
        {correct && r.result === 'BLOCKED' && <Button variant="outline" onClick={() => correct(r.rowNumber)}>修正第 {r.rowNumber} 行</Button>}
        {inspect && r.validFrom && <Button variant="link" onClick={() => inspect(r)}>查看该时刻配置</Button>}
      </li>
    })}</ul>
    {rows.length > 20 && <Pager {...paging} total={BigInt(rows.length)} change={p => set({ ...paging, ...p })} />}
  </>
}

export function Events({ items, inspect }: { items: AcquisitionEvent[]; inspect?(row: AcquisitionRow): void }) {
  return items.length ? <ul className="list-group list-group-flush device-rows">{items.map(e =>
    <li key={e.eventId} className="list-group-item">
      <strong>{label(e.action)} · 版本 {String(e.version)}</strong>
      <p>登记于 {time(e.recordedAt)}（北京） · {e.actor?.displayName || '操作者受限'}</p>
      {e.reason && <p>事由　{e.reason}</p>}
      <p className="text-secondary user-select-text">操作号　{e.operationId}<br />请求号　{e.requestId}</p>
      <ChangeRows rows={e.rows} inspect={inspect} />
    </li>)}</ul> : <p className="text-secondary">没有符合条件的变更记录。</p>
}

export function Review({ method, preview, targetId, reason, overview, children, close, disabled, jump, title = '预览变更', dirty = true }: {
  method: Write; preview(signal: AbortSignal): Promise<{ preview?: AcquisitionPreview }>; targetId?: string
  reason?: string; overview?: ReactNode; children: ReactNode; close(): void; disabled?: boolean; jump?(line: number): void; title?: string; dirty?: boolean
}) {
  const task = useTask()
  const [review, setReview] = useState<AcquisitionPreview>()
  const [confirmed, set] = useState<string[]>([])
  const [checked, check] = useState(false)
  const [answer, show] = useState<Result>()
  const expired = useExpiry(review?.expiresAt)
  const header = useRef<HTMLHeadingElement>(null)
  useEffect(() => { if (answer || review) header.current?.focus() }, [answer, review])
  const reset = () => { setReview(undefined); set([]); check(false) }
  const back = (line?: number) => {
    reset()
    if (line && jump) requestAnimationFrame(() => jump(line))
  }
  const type = method === 'saveMetricStandard' || method === 'deleteMetricStandard' ? 'standard'
    : method === 'saveModelCapability' ? 'capability' : 'acquisition'
  const submit = () => {
    if (!review?.previewToken || task.pending || expired || task.unknown || !checked ||
      !review.confirmations.every(v => confirmed.includes(v))) return
    const operationId = crypto.randomUUID()
    const data = { previewToken: review.previewToken, operationId, confirmations: review.confirmations }
    void task.run(async signal => {
      const result = await save(method, data, signal, (reply, exchange) =>
        verifySubmission(review, reply, { ...exchange, targetId, operationId }))
      show(result)
      refreshRecords()
    }, { type, id: operationId })
  }
  if (answer?.receipt) return <div className="acq acq-stack">
    <h3 ref={header} tabIndex={-1} className="text-success">办理完成</h3>
    <Codes receipt={answer.receipt} />
    <p>本次共 {String(answer.total)} 行。请保留业务操作编号供核对。</p>
    <ChangeRows rows={answer.rows} />
    <FormActions><Button onClick={close}>完成并返回</Button></FormActions>
  </div>
  return <div className="acq acq-stack">
    <DraftGuard dirty={dirty && !task.unknown} />
    <fieldset className="acq-stack" hidden={!!review} disabled={task.pending || !!review}>
      {children}
      <FormActions>
        <Button variant="outline" onClick={close}>取消</Button>
        <Button disabled={disabled} onClick={() => {
          reset()
          void task.run(async signal => setReview((await preview(signal)).preview!))
        }}>{title}</Button>
      </FormActions>
    </fieldset>
    {review && <>
      <h3 tabIndex={-1} ref={header}>核对变更清单 · {review.rows.length} 行</h3>
      {overview}
      {reason && <p>事由　{reason}</p>}
      {(review.channels > 0 || review.channelMetrics > 0 || review.localMetrics > 0) && <p>
        通道 {review.channels} · 通道指标 {review.channelMetrics} · 本机指标 {review.localMetrics} · 总指标 {review.channelMetrics + review.localMetrics} · 跳过 {review.skipped}
      </p>}
      {review.references && <ReferenceRows references={review.references} />}
      {review.similar.map(s => <p className="alert alert-warning" key={s.standardId}>请核对近似标准　{describe(s)}</p>)}
      <ChangeRows rows={review.rows} correct={jump && back} />
      {!review.previewToken && <p className="alert alert-warning">{review.rows.some(r => r.result === 'BLOCKED') ? '整单未提交，请先修正阻断项。' : '没有需要提交的变化。'}</p>}
      {expired && <p className="alert alert-warning">本次预览已失效，请返回修改并重新预览。</p>}
      {task.unknown && <p className="alert alert-warning">结果待核对，请保留编号，勿重复提交。</p>}
      {review.previewToken && !task.unknown && !expired && <fieldset className="acq-stack" disabled={task.pending}>
        {review.confirmations.map(c => <Toggle key={c} title={c} value={confirmed.includes(c)} set={() => set(contains(confirmed, c))} />)}
        <Toggle title="已核对全部目标、生效时间与影响" value={checked} set={check} />
      </fieldset>}
      <FormActions>
        {!task.unknown && <Button variant="outline" disabled={task.pending} onClick={() => back()}>返回修改</Button>}
        <Button variant="outline" disabled={task.pending} onClick={close}>关闭清单</Button>
        {review.previewToken && !task.unknown && !expired && <Button disabled={task.pending || !checked || !!task.error ||
          !review.confirmations.every(c => confirmed.includes(c))} onClick={submit}>确认提交</Button>}
      </FormActions>
    </>}
    {task.feedback}
  </div>
}
