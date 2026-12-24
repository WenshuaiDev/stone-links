import { useState } from 'react'
import { api } from '@/app/session'
import { FormGrid } from '@/components/layout'
import { Button } from '@/components/ui'
import type { AcquisitionIssue, MetricResolution } from '@/gen/device/v1/acquisition_pb'
import type { DeviceRow } from '@/gen/device/v1/shared_pb'
import { deviceRoutes as routes } from '../api'
import { useWorkspace } from '../model'
import { Details, firstPage, Pager, Result, useRead, useTask } from '../shared'
import type { Screen } from './Acquisition'
import { Card, Entry, Moment, Pick, Toggle } from './Controls'
import { ChoosePosition } from './Editor'
import { describe, instant, interval, label, time } from './helpers'
import { Events, MetricLine } from './Review'

const severityLabels: Record<string, string> = { INFO: '提示', MISSING: '缺项', REVIEW: '需要核对' }
export function Checks({ deviceId, go, position, writable }: Screen) {
  const [paging, page] = useState(firstPage)
  const [severity, set] = useState('')
  const query = useRead(routes.checkAcquisition, { deviceId, ...paging, severity: severity || undefined, channelId: position.channelId })
  const fix = (item: AcquisitionIssue) => {
    const point = { channelId: item.channelId, metricId: item.metricId }
    if (!writable || !item.action) return <p>请联系对应设备管理岗位核对。</p>
    return item.metricId ? <Button variant="outline" onClick={() => go('实际指标', point)}>修正指标</Button> :
      <Button variant="outline" onClick={() => go('通道', point)}>打开通道修正</Button>
  }
  return <Card title={position.channelId ? '检查 ' + (position.channelCode || position.channelId) : '检查全部配置'}>
    <FormGrid>
      <Pick label="严重程度" value={severity} empty="全部" options={severityLabels} set={v => { set(v); page(firstPage) }} />
      {position.channelId && <Button variant="outline" onClick={() => go('配置检查')}>查看全机</Button>}
    </FormGrid>
    <Result query={query}>{result => <>
      <strong>{label(result.state)} {result.restricted && ' · 接线未核验'}</strong>
      {!result.items.length && <p>当前条件下未列出问题。</p>}
      <ul className="list-group list-group-flush">{result.items.map((item, i) => <li key={i} className="list-group-item">
        <strong>{severityLabels[item.severity]} · {item.message}</strong>
        <p>{item.code} · {item.channelId || '本机'} {item.metricId}</p>
        {fix(item)}
      </li>)}</ul>
      <Pager {...paging} total={result.total} change={p => page({ ...paging, ...p })} />
    </>}</Result>
  </Card>
}

const empty = { validFrom: '', validUntil: '', recordedFrom: '', recordedUntil: '', action: '', operationId: '', metricId: '', channelId: '' }
const actions = Object.fromEntries(['CREATE', 'UPDATE', 'ENABLE', 'DISABLE', 'DELETE', 'END', 'REPLACE', 'SWITCH', 'GENERATE', 'CONNECT', 'DISCONNECT'].map(v => [v, label(v)]))
export function History({ deviceId, position, go }: Screen) {
  const { open } = useWorkspace()
  const [paging, page] = useState(firstPage)
  const [draft, change] = useState({ ...empty, channelId: position.channelId ?? '', metricId: position.metricId ?? '' })
  const [filter, set] = useState(draft)
  const query = useRead(routes.listAcquisitionHistory, {
    deviceId, ...paging, channelId: filter.channelId.trim() || undefined, metricId: filter.metricId.trim() || undefined,
    operationId: filter.operationId.trim() || undefined, action: filter.action || undefined,
    validFrom: instant(filter.validFrom), validUntil: instant(filter.validUntil),
    recordedFrom: instant(filter.recordedFrom), recordedUntil: instant(filter.recordedUntil),
  })
  return <Card title="配置历史">
    <FormGrid>
      <Entry label="通道 ID" value={draft.channelId} set={channelId => change({ ...draft, channelId })} />
      <Entry label="指标 ID" value={draft.metricId} set={metricId => change({ ...draft, metricId })} />
      <Entry label="业务操作编号" value={draft.operationId} set={operationId => change({ ...draft, operationId })} />
      <Pick label="变更类型" options={actions} empty="全部" value={draft.action} set={action => change({ ...draft, action })} />
      <Moment label="生效自" value={draft.validFrom} set={validFrom => change({ ...draft, validFrom })} />
      <Moment label="生效至" value={draft.validUntil} set={validUntil => change({ ...draft, validUntil })} />
      <Moment label="登记自" value={draft.recordedFrom} set={recordedFrom => change({ ...draft, recordedFrom })} />
      <Moment label="登记至" value={draft.recordedUntil} set={recordedUntil => change({ ...draft, recordedUntil })} />
    </FormGrid>
    <div className="btn-list">
      <Button variant="outline" onClick={() => { set(draft); page(firstPage) }}>筛选历史</Button>
      <Button variant="link" onClick={() => { change(empty); set(empty); page(firstPage) }}>重置筛选</Button>
    </div>
    <Result query={query}>{result => <>
      <Events items={result.items} inspect={row => {
        const channel = row.channel ?? row.previousChannel
        const link = row.connection ?? row.previousConnection
        const metric = row.metrics[0] ?? row.previousMetrics[0]
        const channelId = channel?.channelId ?? link?.channelId ?? metric?.channelId
        const asOf = { channelId, local: !channelId && !!metric, channelCode: channel?.configuration?.code ?? link?.start?.channelCode,
          at: time(row.validFrom).replace(' ', 'T') }
        if (link && link.deviceId !== deviceId) open({ kind: 'acquisition', id: link.deviceId, asOf })
        else go('实际指标', asOf)
      }} />
      <Pager {...paging} total={result.total} change={p => page({ ...paging, ...p })} />
    </>}</Result>
  </Card>
}
function Resolution({ data: r, owner }: { data: MetricResolution; owner: DeviceRow }) {
  const channel = r.channel?.configuration, connection = r.connection
  const peer = connection?.start?.peer
  return <section className="acq-stack" aria-live="polite" aria-label="试查结果">
    <h3>{time(r.at)}（北京）</h3>
    <Details rows={[
      ['归属设备', owner.deviceCode + ' · ' + owner.name], ['设备 ID', r.deviceId], ['管理状态', label(r.deviceState)],
      ['位置', channel ? channel.code + ' · ' + channel.name + ' · ' + channel.mode : '本机'],
      ['指标匹配', label(r.metricState)], ['接线匹配', label(r.connectionState)],
    ]} />
    {r.metric && <>
      <MetricLine item={r.metric} historical={!!r.metric.validTo} />
      <p>{describe(r.metric.standard!)}</p>
    </>}
    {connection && <Details rows={[
      ['传感器', peer?.deviceCode + ' · ' + peer?.name], ['对端状态', label(r.peerState)],
      ['连接 ID', connection.connectionId], ['用途', connection.purpose],
      ['现场有效段', interval(connection.validFrom, connection.validTo)],
    ]} />}
    {r.ready !== undefined && <strong>{r.ready ? '已就绪' : '尚未就绪'}</strong>}
    {!!r.reasons.length && <ul>{r.reasons.map((v, i) => <li key={i}>{label(v)}</li>)}</ul>}
  </section>
}
export function Resolve({ deviceId, position, history, device }: Screen & { history: boolean; device: DeviceRow }) {
  const task = useTask()
  const [result, show] = useState<MetricResolution>()
  const [value, update] = useState({
    channelId: position.channelId, channelCode: position.channelCode, local: !position.channelId,
    key: position.metricKey ?? '', at: position.at ?? '', past: !!position.at,
  })
  const set = (patch: Partial<typeof value>) => { update({ ...value, ...patch }); show(undefined) }
  const at = instant(value.at)
  const find = () => task.run(async signal => {
    show(undefined)
    const body = { deviceId, local: value.local || undefined, channelId: value.channelId, metricKey: value.key.trim() }
    const data = value.past ? await api(routes.resolveHistoricalMetric, { ...body, at }, signal)
      : await api(routes.resolveCurrentMetric, body, signal)
    show(data.resolution)
  })
  return <Card title="归属试查">
    <p className="text-secondary">按服务器当前时间或指定的历史时刻核对配置。试查不读取或写入测量值。</p>
    <fieldset className="acq-stack" disabled={task.pending}>
      <Toggle title="本机指标" value={value.local} set={local => set({ local, channelId: undefined, channelCode: undefined })} />
      {!value.local && (value.channelId ? <div>
        <strong>通道　{value.channelCode ?? value.channelId}</strong>
        <Button variant="link" onClick={() => set({ channelId: undefined, channelCode: undefined })}>重新选择通道</Button>
      </div> : <ChoosePosition deviceId={deviceId} choose={v => set({ channelId: v.channelId, channelCode: v.configuration?.code })} />)}
      <FormGrid>
        <Entry label="局部键" value={value.key} set={key => set({ key })} max={64} required />
        {history && <Toggle title="指定历史时刻" value={value.past} set={past => set({ past, at: '' })} />}
        {history && value.past && <Moment label="采集时刻" value={value.at} set={at => set({ at })} required />}
      </FormGrid>
      <div className="btn-list">
        <Button disabled={!value.key.trim() || !value.local && !value.channelId || value.past && !at} onClick={find}>
          {value.past ? '试查历史归属' : '试查当前归属'}</Button>
      </div>
    </fieldset>
    {task.feedback}
    {result && <Resolution data={result} owner={device} />}
  </Card>
}
