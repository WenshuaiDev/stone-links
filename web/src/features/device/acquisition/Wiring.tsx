import { useState } from 'react'
import { api } from '@/app/session'
import { FormGrid } from '@/components/layout'
import { DataList, Empty } from '@/components/list'
import { AccordionItem, Button } from '@/components/ui'
import type { AcquisitionChannel, ConnectionChoice, ConnectionFact, DeviceConnection } from '@/gen/device/v1/acquisition_pb'
import { deviceRoutes as routes } from '../api'
import { Choices, optionId, optionText } from '../Choices'
import { target as deviceTarget, useWorkspace } from '../model'
import { firstPage, Pager, Result, Status, useRead } from '../shared'
import { Enabled, Entry, Moment, Pick, Search, Toggle, useEffective } from './Controls'
import type { SharedEditor } from './Editor'
import { channelTarget, instant, interval, parseWires, removeAt, replaceAt, time, wireErrors, type WireLine } from './helpers'
import { MetricLine, Review } from './Review'

export type Intent = 'CONNECT' | 'REPLACE' | 'DISCONNECT'
function PeerPicker({ channel, choose }: { channel: AcquisitionChannel; choose(c: ConnectionChoice): void }) {
  const [keyword, search] = useState(''), [filters, toggle] = useState(false)
  const [type, select] = useState<{ id: string; label: string }>()
  const [paging, page] = useState(firstPage)
  const query = useRead(routes.listConnectionChoices, {
    deviceId: channel.deviceId, channel: channelTarget(channel), intent: channel.connection ? 'REPLACE' : 'CONNECT',
    connectionId: channel.connection?.connectionId, keyword: keyword || undefined, typeId: type?.id, ...paging,
  })
  return <>
    <Search title="查找传感器" placeholder="输入对端编码或名称" find={v => { search(v); page(firstPage) }} />
    <Button variant="outline" aria-expanded={filters} onClick={() => toggle(!filters)}>按可见设备类型筛选</Button>
    {filters && <Choices purpose="filter" selected={type} choose={v => { select(v && { id: optionId(v), label: optionText(v) }); page(firstPage) }} />}
    <Result query={query}>{data => <>
      {!data.items.length && <p>没有符合条件的可用设备，核对编码或联系授权管理员。</p>}
      <ul className="device-scroll list-group">{data.items.map(c => <li key={c.device?.deviceId} className="list-group-item">
        <Button variant="link" onClick={() => choose(c)} aria-label={'选择 ' + c.device!.deviceCode}>{c.device!.deviceCode} · {c.device!.name}</Button>
        {c.model?.name || '无型号'} <Status value={c.status} />
        {!!c.usages.length && <p>已有可见用途　{c.usages.join('、')}</p>}
      </li>)}</ul>
      <Pager {...paging} total={data.total} change={p => page({ ...paging, ...p })} />
    </>}</Result>
  </>
}

export function Wiring({ target, close, row, action, owner }: SharedEditor & { row: AcquisitionChannel; action: Intent; owner: string }) {
  const effective = useEffective()
  const [peer, choose] = useState<ConnectionChoice>()
  const old = row.connection
  const [purpose, use] = useState(old?.purpose ?? '')
  const ending = action === 'DISCONNECT'
  const overview = <strong>{owner} · {row.configuration!.code} · {row.configuration!.name} · {row.configuration!.mode}</strong>
  return <Review reason={effective.reason} method="saveConnectionChange" targetId={row.deviceId} close={close}
    overview={overview}
    disabled={!effective.valid || !ending && (!peer || !purpose.trim())}
    preview={signal => api(routes.previewConnectionChange, {
      target, action, reason: effective.reason,
      rows: [{ rowNumber: 1, channel: channelTarget(row), connectionId: old?.connectionId, expectedVersion: old?.version,
        peer: peer?.device && deviceTarget(peer.device), purpose: ending ? undefined : purpose.trim(), validFrom: effective.validFrom }],
    }, signal)}>
    {overview}
    {old && <>
      <p>原连接　{old.start!.peer!.deviceCode} · {old.start!.peer!.name} · {old.purpose} · {time(old.validFrom)}（北京）起</p>
      <p className="text-secondary">连接 ID　{old.connectionId}</p>
    </>}
    {action === 'REPLACE' && <p>旧段与新段在同一现场时刻交接。若输出含义或接法变化，请先解除并另行调整配置。</p>}
    {!ending && <>
      {peer ? <p>新对端　{peer.device!.deviceCode} · {peer.device!.name} · {peer.model?.name || '无型号'} <Status value={peer.status} />
        <Button variant="link" onClick={() => choose(undefined)}>重新选择</Button></p> : <PeerPicker channel={row} choose={choose} />}
      <Entry label="用途" value={purpose} set={use} max={64} required />
    </>}
    {effective.fields}
  </Review>
}

function focusLine(number: number) {
  document.querySelector<HTMLElement>('[data-wire-line="' + number + '"] input')?.focus()
}
export function WireBatch({ target, close, channels, owner }: SharedEditor & { channels: AcquisitionChannel[]; owner: string }) {
  const effective = useEffective()
  const [purpose, setPurpose] = useState(''), [text, setText] = useState('')
  const [rows, setRows] = useState<WireLine[]>(() => channels.map((c, i) => ({
    rowNumber: i + 1, channelCode: c.configuration!.code!, peerCode: '',
  })))
  const [paging, page] = useState(firstPage)
  const [selecting, select] = useState<number>()
  const offset = (paging.page - 1) * paging.pageSize
  const errors = wireErrors(rows)
  const jump = (n: number) => {
    page({ ...paging, page: Math.floor(rows.findIndex(r => r.rowNumber === n) / paging.pageSize) + 1 })
    requestAnimationFrame(() => focusLine(n))
  }
  return <Review reason={effective.reason} method="saveConnectionChange" targetId={target.device!.deviceId} close={close} title="预览接线清单" jump={jump}
    overview={<strong>{owner}</strong>}
    disabled={!effective.valid || !rows.length || !!errors.size || !rows.every(l => !!(l.purpose || purpose).trim())}
    preview={signal => api(routes.previewConnectionChange, {
      target, action: 'CONNECT', reason: effective.reason, rows: rows.map(l => ({
        rowNumber: l.rowNumber, channelCode: l.channelCode.trim(), peerCode: l.peerCode.trim(),
        purpose: (l.purpose || purpose).trim(), validFrom: l.start ? instant(l.start) : effective.validFrom,
      })),
    }, signal)}>
    <strong>{owner}</strong>
    <label className="d-block">
      <span className="form-label">粘贴接线表</span>
      <textarea className="form-control font-monospace" rows={4} value={text} autoComplete="off"
        placeholder="通道编号和传感器编码，使用制表符分隔" onChange={e => { setText(e.target.value); setRows([]); page(firstPage); select(undefined) }} />
      <span className="form-hint">可含首行“通道编号”和“传感器编码”。最多 100 行，保留原表行号和编码前导零。</span>
    </label>
    <Button variant="outline" disabled={!text.trim()} onClick={() => {
      const lines = parseWires(text)
      setRows(lines)
      page(firstPage)
      const first = wireErrors(lines).keys().next().value
      if (first) {
        page({ ...firstPage, page: Math.floor(lines.findIndex(l => l.rowNumber === first) / firstPage.pageSize) + 1 })
        requestAnimationFrame(() => focusLine(first))
      }
    }}>解析并核对</Button>
    <Entry label="统一用途" value={purpose} set={setPurpose} max={64} />
    {effective.fields}
    {rows.length > 0 && <p role="status">共 {rows.length} 行，{errors.size} 行需修正。逐行设置的用途和时间优先。</p>}
    {errors.size > 0 && <div role="alert" className="alert alert-danger">
      <div className="device-scroll">{Array.from(errors).map(([n, error]) =>
        <Button key={n} variant="link" onClick={() => jump(n)}>第 {n} 行　{error}</Button>)}</div>
    </div>}
    {rows.slice(offset, offset + paging.pageSize).map((r, i) => {
      const channel = channels.find(c => c.configuration?.code === r.channelCode)
      const update = (p: Partial<WireLine>) => setRows(replaceAt(rows, i + offset, { ...p, malformed: false }))
      return <fieldset key={r.rowNumber} data-wire-line={r.rowNumber} className="form-fieldset acq-stack">
        <legend className="form-label">第 {r.rowNumber} 行</legend>
        <FormGrid>
          <Entry label="通道编号" value={r.channelCode} set={channelCode => update({ channelCode })} invalid={errors.has(r.rowNumber)} />
          <Entry label="传感器编码" value={r.peerCode} set={peerCode => update({ peerCode })} />
          <Entry label="本行用途" value={r.purpose} set={purpose => update({ purpose })} placeholder={purpose || '沿用统一用途'} />
          <Moment label="本行生效时间" value={r.start} set={start => update({ start })} />
        </FormGrid>
        {channel && <Button variant="outline" onClick={() => select(selecting === r.rowNumber ? undefined : r.rowNumber)}>选择本行对端</Button>}
        {channel && selecting === r.rowNumber && <PeerPicker channel={channel} choose={p => { update({ peerCode: p.device!.deviceCode }); select(undefined) }} />}
        <Button variant="link" onClick={() => setRows(removeAt(rows, i + offset))}>移除第 {r.rowNumber} 行</Button>
      </fieldset>
    })}
    {!!rows.length && <Pager {...paging} total={BigInt(rows.length)} change={p => page({ ...paging, ...p })} />}
  </Review>
}

function Fact({ value, title }: { value?: ConnectionFact; title: string }) {
  if (!value) return null
  return <div>
    <strong>{title} · {time(value.recordedAt)} 登记</strong>
    <p>{value.actor?.displayName ?? '操作者受限'} {value.reason}</p>
    <div className="text-secondary">操作号　{value.operationId}<br />请求号　{value.requestId}</div>
  </div>
}
function Segments({ row }: { row: DeviceConnection }) {
  return <AccordionItem title={'按时段查看指标 · ' + row.segments.length + ' 段'}>
    <div className="acq-stack">
      <Fact value={row.start} title="开始" /><Fact value={row.end} title="结束" />
      {row.segments.map((s, i) => <section className="form-fieldset" key={i}>
        <strong>{interval(s.validFrom, s.validTo)} · {s.channelName} · {s.mode}</strong> <Enabled enabled={s.enabled} />
        {s.metrics.map(m => <MetricLine item={m} key={m.metricId} historical={!!s.validTo} />)}
        {!s.metrics.length && <p>本段没有指标</p>}
      </section>)}
    </div>
  </AccordionItem>
}
export function Connections({ deviceId, reverse, history, channelId }: {
  deviceId: string; reverse?: boolean; history: boolean; channelId?: string
}) {
  const { open } = useWorkspace()
  const [direction, choose] = useState(reverse ? 'IN' : 'OUT')
  const [past, show] = useState(false)
  const [paging, page] = useState(firstPage)
  const [purpose, set] = useState(''), [peerId, select] = useState('')
  const [from, start] = useState(''), [until, end] = useState('')
  const incoming = direction === 'IN'
  const query = useRead(routes.listDeviceConnections, {
    deviceId, direction, history: past || undefined, ...paging, purpose: purpose.trim() || undefined,
    channelId: incoming ? undefined : channelId, peerId: peerId || undefined, from: past ? instant(from) : undefined, until: past ? instant(until) : undefined,
  })
  return <section className="card device-list">
    <div className="card-body acq-stack">
      <FormGrid>
        <Pick label="查看方向" options={{ OUT: '作为采集仪', IN: '作为传感器反查' }} value={direction}
          set={v => { choose(v); select(''); page(firstPage) }} />
        <Entry label="按用途筛选" value={purpose} set={v => { set(v); page(firstPage) }} />
        {history && <Toggle title="包含历史接线" value={past} set={v => { show(v); page(firstPage) }} />}
        {past && <>
          <Moment label="现场起点" value={from} set={v => { start(v); page(firstPage) }} />
          <Moment label="现场终点" value={until} set={v => { end(v); page(firstPage) }} />
        </>}
      </FormGrid>
      {peerId && <Button variant="outline" onClick={() => { select(''); page(firstPage) }}>取消限定实物 {peerId}</Button>}
      <p className="text-secondary">仅列可见的{past ? '当前及历史' : '当前'}连接。起止时刻均为北京时间。</p>
    </div>
    <Result query={query}>{data => <>
      <DataList label="设备连接列表" records={data.items} recordKey={r => r.connectionId}
        empty={<Empty total={data.total} noun="可见接线" filtered={!!(purpose || peerId || from || until)} />}
        fields={[
          { key: 'channel', label: '通道', kind: 'identity', render: r => <strong>{r.start!.channelCode}</strong> },
          { key: 'owner', label: '采集仪', kind: 'subtitle', render: r => r.start!.device!.deviceCode + ' · ' + r.start!.device!.name },
          { key: 'peer', label: '传感器', render: r => r.start!.peer!.deviceCode + ' · ' + r.start!.peer!.name },
          { key: 'purpose', label: '用途', render: r => r.purpose },
          { key: 'state', label: '对端状态', kind: 'status', render: r => r.peerStatus ? <Status value={r.peerStatus} /> : r.validTo ? '已结束' : '持续' },
          { key: 'interval', label: '现场有效段', render: r => interval(r.validFrom, r.validTo) },
          { key: 'id', label: '连接 ID', kind: 'secondary', render: r => r.connectionId },
          { key: 'segments', label: '指标与登记记录', width: 240, render: r => <Segments row={r} /> },
        ]}
        actions={r => <div className="btn-list">
          <Button variant="link" onClick={() => open({ kind: 'acquisition', id: incoming ? r.deviceId : r.peerId, reverse: !incoming })}>
            {incoming ? '打开采集仪' : '反查传感器'}</Button>
          <Button variant="link" onClick={() => { select(incoming ? r.deviceId : r.peerId); page(firstPage) }}>仅看此实物</Button>
        </div>} />
      <Pager {...paging} total={data.total} change={p => page({ ...paging, ...p })} />
    </>}</Result>
  </section>
}
