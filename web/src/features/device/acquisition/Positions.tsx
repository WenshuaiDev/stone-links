import { useState } from 'react'
import { FormGrid } from '@/components/layout'
import { DataList, Empty, RecordActions } from '@/components/list'
import { AccordionItem, Button } from '@/components/ui'
import type { AcquisitionChannel, DeviceMetric, ModelCapability } from '@/gen/device/v1/acquisition_pb'
import { deviceRoutes as routes } from '../api'
import { grants } from '../model'
import { Details, firstPage, Pager, Result, useRead } from '../shared'
import type { Screen } from './Acquisition'
import { Enabled, Entry, Moment, Pick, Source, Toggle } from './Controls'
import { ChannelEditor, MetricEditor, type ChannelAction, type MetricAction } from './Editor'
import { Generation } from './Generation'
import { describe, instant, interval, kinds, label, natures, purposes } from './helpers'
import { MetricLine } from './Review'
import { WireBatch, Wiring, type Intent } from './Wiring'

const states = { true: '已启用', false: '已停用' }
const condition = (value: string) => value === '' ? undefined : value === 'true'
const statesFor = (connection: boolean) => {
  const names = ['部分配置', '需要核对', '配置完整', '暂无启用项', '接线未核验']
  if (connection) names.push('已接线', '未接线', '未记录', '不适用')
  return Object.fromEntries(names.map(name => [name, name]))
}
const canAdd = (row: AcquisitionChannel) => row.allowedActions.includes('METRIC_STATE') && row.configuration?.purpose !== 'SHARED'
const canWire = (row: AcquisitionChannel) => row.allowedActions.includes(grants.wiring) && !row.connection
const peer = (row: AcquisitionChannel) => row.connection?.start?.peer
const location = (row: AcquisitionChannel) => ({ channelId: row.channelId, channelCode: row.configuration!.code })
function ChannelInfo({ row, screen }: { row: AcquisitionChannel; screen: Screen }) {
  const d = row.configuration!
  return <>
    <Details rows={[
      ['通道', d.code + ' · ' + d.name], ['当前开关', <Enabled enabled={d.enabled} />], ['用途', purposes[d.purpose!]],
      ['位置', d.position || kinds[d.kind!]], ['共享父位置', d.parentId], ['区分键', d.discriminator], ['当前模式', d.mode],
      ['支持模式', d.modes.map(m => m.key + ' · ' + m.name).join('、')],
      ['当前参数', d.parameters.map(p => p.key + '=' + p.value).join('、') || '无'],
      ['接线', [label(row.connectionState), peer(row)?.deviceCode, peer(row)?.name, row.connection?.purpose].filter(Boolean).join(' · ')],
      ['来源', <Source source={row.source} />], ['现场有效段', interval(row.validFrom, row.validTo)],
      ['备注', d.remark], ['通道 ID', row.channelId], ['配置版本', String(row.version)],
    ]} />
    {row.difference && <p className="alert alert-warning">{row.difference}</p>}
    {row.metrics.map(m => <MetricLine item={m} key={m.metricId} />)}
    <div className="btn-list">
      {row.configuration?.purpose !== 'SHARED' && <Button variant="outline" onClick={() => screen.go('实际指标', location(row))}>管理指标</Button>}
      {row.allowedActions.includes(grants.timeline) &&
        <Button variant="outline" onClick={() => screen.go('配置历史', location(row))}>通道历史</Button>}
      {screen.summary.allowedActions.includes(grants.connections) &&
        <Button variant="outline" onClick={() => screen.go('设备连接', location(row))}>按通道查接线</Button>}
    </div>
  </>
}
function Actions({ row, screen }: { row: AcquisitionChannel; screen: Screen }) {
  const { show, go, summary, close, writable } = screen
  const d = row.configuration!, allow = row.allowedActions
  const edit = (action: ChannelAction) => show(label(action) + '通道',
    <ChannelEditor row={row} action={action} target={summary.target!} close={close} metrics={canAdd(row)} />)
  const wire = (action: Intent) => show(label(action) + '传感器',
    <Wiring row={row} action={action} target={summary.target!} owner={screen.deviceLabel} close={close} />)
  const able = d.purpose !== 'SHARED'
  const adding = writable && canAdd(row)
  return <RecordActions label={d.code!} detail={<Button variant="link"
    onClick={() => show('通道详情', <ChannelInfo row={row} screen={screen} />)}>详情</Button>}
    primary={adding ? <Button variant="link" onClick={() => show('追加通道指标',
      <MetricEditor target={summary.target!} close={close} channels={[row]} action="CREATE" />)}>追加指标</Button> :
      able && <Button variant="link" onClick={() => go('实际指标', location(row))}>实际指标</Button>}
    more={<>
      {writable && allow.includes(grants.wiring) && (row.connection ? <>
        <Button variant="link" onClick={() => wire('REPLACE')}>更换传感器</Button>
        <Button variant="link" onClick={() => wire('DISCONNECT')}>解除接线</Button>
      </> : <Button variant="link" onClick={() => wire('CONNECT')}>关联传感器</Button>)}
      {writable && allow.includes(grants.channel) && <>
        <Button variant="link" onClick={() => edit('UPDATE')}>编辑通道</Button>
        {allow.includes('CHANNEL_STATE') && <>
          {d.modes.length > 1 && <Button variant="link" onClick={() => edit('SWITCH')}>切换模式</Button>}
          <Button variant="link" onClick={() => edit(d.enabled ? 'DISABLE' : 'ENABLE')}>{d.enabled ? '停用通道' : '启用通道'}</Button>
          {!d.enabled && !row.metrics.length && !row.connection && <Button variant="link" onClick={() => edit('DELETE')}>删除通道</Button>}
        </>}
      </>}
      {adding && <Button variant="link" onClick={() => go('实际指标', location(row))}>实际指标</Button>}
      {able && <Button variant="link" onClick={() => go('归属试查', location(row))}>核对归属</Button>}
      {peer(row) && <Button variant="link" onClick={() => go('通道', { peerId: row.connection?.peerId })}>仅看此传感器</Button>}
      <Button variant="link" onClick={() => go('配置检查', location(row))}>检查此通道</Button>
    </>} />
}
const empty = { keyword: '', mode: '', enabled: '', state: '', metricKey: '', peerId: '', channelId: '' }
export function Channels(screen: Screen & { capability?: ModelCapability }) {
  const { deviceId, close, show, position, summary, capability, writable } = screen
  const allow = summary.allowedActions
  const channel = writable && allow.includes(grants.channel), metrics = writable && allow.includes(grants.metric)
  const wire = writable && allow.includes(grants.wiring), connections = allow.includes(grants.connections)
  const props = { target: summary.target!, close }
  const [draft, edit] = useState({ ...empty, peerId: position.peerId ?? '', channelId: position.channelId ?? '' })
  const [filter, set] = useState(draft)
  const [next, ask] = useState<typeof draft>()
  const [paging, page] = useState(firstPage)
  const [selected, select] = useState<AcquisitionChannel[]>([])
  const query = useRead(routes.listAcquisitionChannels, {
    deviceId, ...paging, keyword: filter.keyword.trim() || undefined, mode: filter.mode.trim() || undefined,
    enabled: condition(filter.enabled), state: filter.state || undefined, metricKey: filter.metricKey.trim() || undefined,
    peerId: filter.peerId.trim() || undefined, channelId: filter.channelId || undefined,
  })
  const apply = (value: typeof draft, keep?: boolean) => {
    if (selected.length && keep === undefined) return ask(value)
    if (!keep) select([])
    edit(value); set(value); page({ ...paging, page: 1 }); ask(undefined)
  }
  const selectedId = (c: AcquisitionChannel) => selected.some(v => v.channelId === c.channelId)
  const toggle = (rows: AcquisitionChannel[], checked: boolean) => {
    const remaining = selected.filter(v => !rows.some(c => v.channelId === c.channelId))
    select(checked ? [...remaining, ...rows] : remaining)
  }
  const onPage = (query.data?.items ?? []).filter(c => canAdd(c) || canWire(c))
  const unchecked = onPage.filter(c => !selectedId(c))
  const batch = (items: AcquisitionChannel[]) => show('批量接线', <WireBatch {...props} owner={screen.deviceLabel} channels={items} />)
  return <>
    <div className="btn-list">
      {channel && <>
        <Button onClick={() => show('新建通道', <ChannelEditor {...props} action="CREATE" metrics={metrics} />)}>新建通道</Button>
        <Button variant="outline" onClick={() => show('手工批量生成', <Generation {...props} metrics={metrics} />)}>手工批量生成</Button>
        {capability?.usable && <Button variant="outline" onClick={() => show('按型号生成', <Generation {...props} capability={capability} metrics={metrics} />)}>按型号生成</Button>}
      </>}
      {metrics && <Button variant="outline" onClick={() => show('新建本机指标', <MetricEditor {...props} action="CREATE" channels={[]} />)}>新建本机指标</Button>}
      {wire && <Button variant="outline" onClick={() => batch([])}>批量接线</Button>}
    </div>
    <section className="card device-list">
      <div className="card-body acq-stack">
        <FormGrid>
          <Entry label="编号或名称" value={draft.keyword} set={keyword => edit({ ...draft, keyword })} />
          <Entry label="实际模式" value={draft.mode} set={mode => edit({ ...draft, mode })} />
          <Pick label="通道开关" empty="全部" options={states} value={draft.enabled} set={enabled => edit({ ...draft, enabled })} />
          <Pick label="配置状态" empty="全部" options={statesFor(connections)} value={draft.state} set={state => edit({ ...draft, state })} />
          <Entry label="指标局部键" value={draft.metricKey} set={metricKey => edit({ ...draft, metricKey })} />
          {connections && <Entry label="可见传感器 ID" value={draft.peerId} set={peerId => edit({ ...draft, peerId })} />}
        </FormGrid>
        {filter.channelId && <p>当前限定通道 {filter.channelId}</p>}
        <div className="btn-list">
          <Button variant="outline" onClick={() => apply(draft)}>筛选通道</Button>
          <Button variant="link" onClick={() => apply(empty)}>重置筛选</Button>
        </div>
        {next && <div className="alert alert-warning d-block" role="alert">
          <p>筛选变化将影响可见通道。当前已选 {selected.length} 项，含其他页面。</p>
          <div className="btn-list">
            <Button onClick={() => apply(next, true)}>保留选择并筛选</Button>
            <Button variant="outline" onClick={() => apply(next, false)}>清空选择并筛选</Button>
            <Button variant="link" onClick={() => ask(undefined)}>取消筛选</Button>
          </div>
        </div>}
        {(metrics || wire) && <div className="d-flex align-items-center flex-wrap gap-3">
          <Toggle title="全选本页可操作通道" value={onPage.length > 0 && !unchecked.length}
            disabled={!onPage.length || selected.length + unchecked.length > 100 || !!next} set={checked => toggle(onPage, checked)} />
          <span>已选 {selected.length} / 100</span>
          {!!selected.length && <>
            {metrics && <Button variant="outline" disabled={!selected.every(canAdd) || !!next} onClick={() => show('批量追加指标',
              <MetricEditor {...props} channels={selected} action="CREATE" />)}>批量追加指标</Button>}
            {wire && <Button variant="outline" disabled={!selected.every(canWire) || !!next} onClick={() => batch(selected)}>为所选接线</Button>}
            <Button variant="link" onClick={() => { select([]); ask(undefined) }}>清空选择</Button>
          </>}
        </div>}
      </div>
      <Result query={query}>{data => <>
        <DataList label="通道列表" records={data.items} recordKey={r => r.channelId}
          empty={<Empty total={data.total} noun="通道" filtered={Object.values(filter).some(Boolean)} />}
          selection={metrics || wire ? r => <label className="form-check-single">
            <input className="form-check-input" type="checkbox" checked={selectedId(r)} aria-label={'选择通道 ' + r.configuration!.code}
              disabled={!!next || !selectedId(r) && (selected.length >= 100 || !canAdd(r) && !canWire(r))}
              onChange={e => toggle([r], e.target.checked)} />
          </label> : undefined}
          fields={[
            { key: 'code', label: '通道编号', kind: 'identity', group: '通道', render: r => <strong>{r.configuration!.code}</strong> },
            { key: 'name', label: '名称', kind: 'subtitle', group: '通道', render: r => r.configuration!.name },
            { key: 'enabled', label: '开关', kind: 'status', render: r => <Enabled enabled={r.configuration!.enabled} /> },
            { key: 'where', label: '位置', render: r => [kinds[r.configuration!.kind!], r.configuration!.position, r.configuration!.discriminator].filter(Boolean).join(' · ') },
            { key: 'mode', label: '实际模式', render: r => r.configuration!.mode ?? '无' },
            { key: 'items', label: '指标', width: 165, render: r => <>{r.metrics.length ? r.metrics.map(m => m.definition?.metricKey).join('、') : '无指标'}
              <div className="text-secondary">启用 {r.metrics.filter(m => m.definition?.enabled).length} / {r.metrics.length}</div></> },
            { key: 'wire', label: '接线', render: r => <>{label(r.connectionState)}<div>{peer(r)?.deviceCode}</div></> },
            { key: 'issues', label: '检查', kind: 'secondary', render: r => r.issues.join('、') || r.difference || '无本机缺项' },
          ]} actions={r => <Actions row={r} screen={screen} />} />
        <Pager {...paging} total={data.total} change={p => page({ ...paging, ...p })} />
      </>}</Result>
    </section>
  </>
}

function MetricInfo({ item: m, historical }: { item: DeviceMetric; historical?: boolean }) {
  const d = m.definition!
  return <>
    <MetricLine item={m} historical={historical} />
    <Details rows={[
      ['标准', describe(m.standard!)], ['性质', natures[d.nature!]], ['用途', d.purpose],
      ['参考范围', (d.lower || '未设') + ' 至 ' + (d.upper || '未设')], ['备注', d.remark],
      ['归属', m.channelId ?? '本机'], ['来源', <Source source={m.source} />], ['配置版本', String(m.version)],
    ]} />
    {m.difference && <p className="alert alert-warning">{m.difference}</p>}
  </>
}
const metricFilters = { keyword: '', enabled: '', channelId: '', local: false, includeEnded: false, metricId: '', standardId: '', at: '' }
export function Metrics({ deviceId, position, summary: s, show, go, close, writable }: Screen) {
  const [draft, edit] = useState({ ...metricFilters, channelId: position.channelId ?? '', local: !!position.local,
    at: position.at ?? '', metricId: position.metricId ?? '' })
  const [filter, set] = useState(draft)
  const [paging, page] = useState(firstPage)
  const history = s.allowedActions.includes(grants.timeline)
  const apply = (next: typeof draft) => { set(next); edit(next); page(firstPage) }
  const query = useRead(routes.listDeviceMetrics, {
    deviceId, ...paging, channelId: filter.channelId.trim() || undefined, local: filter.local || undefined,
    enabled: condition(filter.enabled), includeEnded: filter.includeEnded || undefined, metricId: filter.metricId || undefined,
    at: instant(filter.at), keyword: filter.keyword.trim() || undefined, standardId: filter.standardId.trim() || undefined,
  })
  const update = (action: MetricAction, row?: DeviceMetric) => show(action === 'CREATE' ? '新建本机指标' : label(action) + '指标',
    <MetricEditor target={s.target!} close={close} channels={[]} action={action} row={row} />)
  return <>
    {filter.at && <p role="status">历史配置 · {filter.at.replace('T', ' ')}（北京） ·
      {filter.local ? ' 本机' : filter.channelId ? ' 通道 ' + (position.channelId === filter.channelId && position.channelCode || filter.channelId) : ' 全部位置'}
      <Button variant="link" onClick={() => apply({ ...filter, at: '' })}>返回当前配置</Button></p>}
    {!filter.at && writable && s.allowedActions.includes(grants.metric) && <div className="btn-list">
      <Button onClick={() => update('CREATE')}>新建本机指标</Button>
      <Button variant="outline" onClick={() => go('通道')}>从通道追加指标</Button>
    </div>}
    <section className="card device-list">
      <div className="card-body acq-stack">
        <FormGrid>
          <Entry label="指标键或名称" value={draft.keyword} set={keyword => edit({ ...draft, keyword })} />
          <Pick label="指标开关" empty="全部" value={draft.enabled} options={states} set={enabled => edit({ ...draft, enabled })} />
          <Toggle title="仅本机指标" value={draft.local} set={local => edit({ ...draft, local, channelId: '' })} />
        </FormGrid>
        <AccordionItem title="按位置、标准和时刻筛选" defaultOpen={!!(draft.at || draft.metricId || draft.channelId)}>
          <FormGrid>
            <Entry label="通道 ID" disabled={draft.local} value={draft.channelId} set={channelId => edit({ ...draft, channelId })} />
            <Entry label="标准 ID" value={draft.standardId} set={standardId => edit({ ...draft, standardId })} />
            <Entry label="指标 ID" value={draft.metricId} set={metricId => edit({ ...draft, metricId })} />
            {history && <>
              <Toggle title="含已结束指标" disabled={!!draft.at} value={draft.includeEnded} set={includeEnded => edit({ ...draft, includeEnded })} />
              <Moment label="指定时刻" value={draft.at} set={at => edit({ ...draft, at, includeEnded: false })} />
            </>}
          </FormGrid>
        </AccordionItem>
        <div className="btn-list">
          <Button variant="outline" onClick={() => apply(draft)}>筛选指标</Button>
          <Button variant="link" onClick={() => apply(metricFilters)}>重置筛选</Button>
        </div>
      </div>
      <Result query={query}>{data => <>
        <DataList label="实际指标列表" records={data.items} recordKey={m => m.metricId}
          empty={<Empty total={data.total} noun="实际指标" filtered={Object.values(filter).some(Boolean)} />}
          fields={[
            { key: 'key', label: '局部键', kind: 'identity', render: m => <strong>{m.definition!.metricKey}</strong> },
            { key: 'name', label: '显示名', kind: 'subtitle', render: m => m.definition!.name },
            { key: 'state', label: '开关', kind: 'status', render: m => <Enabled enabled={m.definition!.enabled} ended={!!m.validTo && !filter.at} /> },
            { key: 'source', label: '位置', render: m => m.channelId ? <Button variant="link" title={m.channelId}
              onClick={() => go('通道', { channelId: m.channelId })}>{m.channelId === position.channelId && position.channelCode || '通道 ' + m.channelId.slice(0, 8)}</Button> : '本机' },
            { key: 'standard', label: '标准与单位', render: m => describe(m.standard!) },
            { key: 'nature', label: '输出性质', render: m => natures[m.definition!.nature!] },
            { key: 'validity', label: '现场有效段', kind: 'secondary', render: m => interval(m.validFrom, m.validTo) },
          ]} actions={m => {
            const allowed = writable && !filter.at && !m.validTo && m.allowedActions.includes(grants.metric)
            const location = { metricId: m.metricId, channelId: m.channelId, metricKey: m.definition!.metricKey, at: filter.at }
            return <RecordActions label={m.definition!.metricKey!}
              detail={<Button variant="link" onClick={() => show('指标详情', <MetricInfo item={m} historical={!!filter.at} />)}>详情</Button>}
              primary={<Button variant="link" onClick={() => go('归属试查', location)}>核对归属</Button>}
              more={(allowed || history) && <>
                {allowed && <Button variant="link" onClick={() => update('UPDATE', m)}>编辑指标</Button>}
                {allowed && m.allowedActions.includes('METRIC_STATE') && <>
                  <Button variant="link" onClick={() => update(m.definition!.enabled ? 'DISABLE' : 'ENABLE', m)}>{m.definition!.enabled ? '停用指标' : '启用指标'}</Button>
                  <Button variant="link" onClick={() => update('REPLACE', m)}>语义替换</Button>
                  <Button variant="link" onClick={() => update('END', m)}>结束使用</Button>
                </>}
                {history && <Button variant="link" onClick={() => go('配置历史', location)}>指标历史</Button>}
              </>} />
          }} />
        <Pager {...paging} total={data.total} change={p => page({ ...paging, ...p })} />
      </>}</Result>
    </section>
  </>
}
