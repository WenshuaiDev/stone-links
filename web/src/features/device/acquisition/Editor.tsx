import { useState } from 'react'
import { create } from '@bufbuild/protobuf'
import { api } from '@/app/session'
import { FormGrid } from '@/components/layout'
import { AccordionItem, Button } from '@/components/ui'
import {
  ChannelDraftSchema, ChannelField as C, MetricDraftSchema, MetricField as M,
  type AcquisitionChannel, type AcquisitionTarget, type DeviceMetric, type MetricDraft, type MetricStandard,
} from '@/gen/device/v1/acquisition_pb'
import { deviceRoutes as routes } from '../api'
import { firstPage, Pager, Result, useRead } from '../shared'
import { Entry, MetricFields, Pick, Search, Toggle, useEffective } from './Controls'
import { channelTarget, contains, describe, kinds, label, metricTarget, natures, purposes, removeAt, replaceAt } from './helpers'
import { defaults, emptyMode, modeSettings, Modes, Settings, StandardPicker, type ChoiceSource } from './Modes'
import { MetricLine, Review } from './Review'

export type SharedEditor = { target: AcquisitionTarget; close(): void }
export type ChannelAction = 'CREATE' | 'UPDATE' | 'ENABLE' | 'DISABLE' | 'DELETE' | 'SWITCH'
export type MetricAction = 'CREATE' | 'UPDATE' | 'ENABLE' | 'DISABLE' | 'END' | 'REPLACE'
export type Addition = { draft: MetricDraft; standard: MetricStandard }

export function ChoosePosition({ deviceId, parent, choose }: { deviceId: string; parent?: boolean; choose(row: AcquisitionChannel): void }) {
  const [paging, page] = useState(firstPage)
  const [keyword, search] = useState('')
  const query = useRead(routes.listAcquisitionChannels, { deviceId, ...paging, keyword: keyword || undefined })
  return <>
    <Search title="查找通道" find={v => { search(v); page(firstPage) }} />
    <Result query={query}>{data => <>
      <div className="device-scroll list-group">
        {data.items.map(c => <Button variant="link" key={c.channelId} disabled={(c.configuration?.purpose === 'SHARED') !== !!parent}
          onClick={() => choose(c)}>{c.configuration?.code} · {c.configuration?.name} · {purposes[c.configuration?.purpose ?? '']}</Button>)}
      </div>
      <Pager {...paging} total={data.total} change={p => page({ ...paging, ...p })} />
    </>}</Result>
  </>
}

export function AddOutputs({ source, items, set, replacing }: {
  source: ChoiceSource; items: Addition[]; set(items: Addition[]): void; replacing?: DeviceMetric
}) {
  const [show, open] = useState(!items.length)
  return <>
    {items.map((a, i) => <AccordionItem key={i} defaultOpen title={describe(a.standard)}>
      <div className="acq-stack">
        <MetricFields item={a.draft} standard={a.standard} update={v => set(replaceAt(items, i, { draft: { ...a.draft, ...v } }))} />
        <Button variant="link" onClick={() => { set(removeAt(items, i)); open(true) }}>移除待建项</Button>
      </div>
    </AccordionItem>)}
    {(!replacing || !items.length) && <>
      <Button variant="outline" onClick={() => open(!show)}>{show ? '收起候选' : '继续添加指标'}</Button>
      {show && <StandardPicker source={source} choose={standard => {
        const draft = create(MetricDraftSchema, {
          name: standard.name, metricKey: replacing?.definition?.metricKey ?? standard.code,
          standardId: standard.standardId, nature: standard.natures[0], enabled: replacing?.definition?.enabled ?? false,
        })
        set([...items, { standard, draft }])
        open(false)
      }} />}
    </>}
  </>
}
function Difference({ value, set }: { value: boolean; set(next: boolean): void }) {
  return <>
    <Toggle title="手工登记现场差异" value={value} set={set} />
    {value && <p className="alert alert-warning">请逐项核对现场差异并说明依据。保留待核对标记，直到修正或重新匹配。</p>}
  </>
}

export function ChannelEditor({ target, close, row, action, metrics }: SharedEditor & {
  row?: AcquisitionChannel; action: ChannelAction; metrics: boolean
}) {
  const id = target.device!.deviceId
  const old = row?.configuration
  const [draft, set] = useState(() => old ?? create(ChannelDraftSchema, {
    kind: 'PHYSICAL', purpose: 'EXTERNAL', enabled: false, modes: [emptyMode()],
  }))
  const patch = (v: Partial<typeof draft>) => set({ ...draft, ...v })
  const [choices, save] = useState<MetricStandard[]>([])
  const [parent, select] = useState<AcquisitionChannel>()
  const [manual, accept] = useState(false)
  const [end, endItems] = useState<string[]>([])
  const [add, addItems] = useState<Addition[]>([])
  const effective = useEffective()
  const mode = draft.modes.find(m => m.key === draft.mode)
  const switching = action === 'SWITCH', creating = action === 'CREATE', editing = action === 'UPDATE'
  const fields: C[] = []
  const delta = create(ChannelDraftSchema)
  if (old && editing) {
    if (draft.name !== old.name) { fields.push(C.NAME); delta.name = draft.name }
    if ((draft.position ?? '') !== (old.position ?? '')) {
      fields.push(C.POSITION)
      if (draft.position) delta.position = draft.position
      else delta.clearPosition = true
    }
    if ((draft.remark ?? '') !== (old.remark ?? '')) {
      fields.push(C.REMARK)
      if (draft.remark) delta.remark = draft.remark
      else delta.clearRemark = true
    }
    if (draft.parameters !== old.parameters) { fields.push(C.PARAMETERS); delta.parameters = draft.parameters }
  }
  if (switching) {
    fields.push(C.MODE, C.PARAMETERS)
    delta.mode = draft.mode
    delta.parameters = draft.parameters
  }
  const bareParent = draft.purpose === 'SHARED' && !draft.mode && draft.modes.every(m => !m.key && !m.name)
  const payload = creating ? (bareParent ? { ...draft, mode: undefined, modes: [], parameters: [] } : draft) : editing || switching ? delta : undefined
  const bad = !effective.valid || creating && (!draft.code?.trim() || !draft.mode && !bareParent || draft.kind === 'LOGICAL' && !draft.parentId) ||
    (creating || editing) && !draft.name?.trim() || editing && !fields.length || switching && draft.mode === old?.mode
  return <Review reason={effective.reason} method="saveChannelChange" targetId={id} close={close} disabled={bad} preview={signal =>
    api(routes.previewChannelChange, {
      target, action, channel: row && channelTarget(row), draft: payload, changedFields: fields,
      endMetrics: (row?.metrics ?? []).filter(m => end.includes(m.metricId)).map(metricTarget), addMetrics: add.map(a => a.draft),
      manualDifference: manual || undefined, validFrom: effective.validFrom, reason: effective.reason,
    }, signal)}>
    {old && <p>{old.code} · {old.name} · {old.mode} · {label(action)}</p>}
    {creating && <>
      <FormGrid>
        <Entry label="通道编号" value={draft.code} max={64} set={code => patch({ code })} required />
        <Pick label="位置类别" options={kinds} value={draft.kind}
          set={kind => { select(undefined); patch({ kind, purpose: 'EXTERNAL', parentId: undefined, discriminator: undefined }) }} />
        <Pick label="接线用途" value={draft.purpose}
          options={Object.fromEntries(Object.entries(purposes).filter(([k]) => draft.kind === 'PHYSICAL' || k !== 'SHARED'))}
          set={purpose => patch({ purpose, modes: purpose === 'SHARED'
            ? draft.modes.map(m => ({ ...m, complete: undefined, metrics: [] })) : draft.modes })} />
      </FormGrid>
      {draft.kind === 'LOGICAL' && <>
        <h4>同机共享接口</h4>
        {parent ? <div>{parent.configuration?.code} · {parent.configuration?.name}
          <Button variant="link" onClick={() => { select(undefined); patch({ parentId: undefined }) }}>重新选择</Button></div>
          : <ChoosePosition deviceId={id} parent choose={c => { select(c); patch({ parentId: c.channelId }) }} />}
        <Entry label="逻辑区分键" value={draft.discriminator} set={discriminator => patch({ discriminator })} required />
      </>}
    </>}
    {(creating || editing) && <FormGrid>
      <Entry label="通道名称" value={draft.name} set={name => patch({ name })} max={100} required />
      <Entry label="位置" value={draft.position} set={position => patch({ position })} max={100} />
      <Entry label="备注" value={draft.remark} set={remark => patch({ remark })} max={500} />
    </FormGrid>}
    {creating && <>
      {draft.purpose === 'SHARED' && <p>共享父位置可留空模式。各逻辑位置另行配置指标和接线。</p>}
      <Modes manual modes={draft.modes} current={draft.mode ?? ''} choices={choices} remember={s => save([...choices, s])}
        source={metrics && draft.purpose !== 'SHARED' ? { deviceId: id } : undefined} set={(modes, key) => {
          const parameters = modeSettings(mode, modes.find(m => m.key === key), draft.parameters)
          patch({ modes, mode: key, parameters })
        }} />
      <Toggle title="启用通道" value={draft.enabled} set={enabled => patch({ enabled })} />
    </>}
    {switching && <>
      <Pick label="切换到模式" value={draft.mode} options={Object.fromEntries(draft.modes.map(m => [m.key, m.name]))}
        set={mode => { patch({ mode, parameters: defaults(draft.modes.find(m => m.key === mode)) }); endItems([]); addItems([]) }} />
      {row?.connection && <p>接法变化须先解除原接线，再按新模式重新接入。</p>}
      <p>原参数 {old?.parameters.map(v => v.key + '=' + v.value).join('、') || '无'}。
        {old?.mode !== draft.mode && '已切换参数定义并清除旧模式下未保存的指标选择。'}</p>
      {mode && <section>
        <strong>当前选择 · {mode.name} · {mode.key} {mode.signal}</strong>
        <p>{mode.complete ? '未列出的输出明确不支持。' : '未列出的输出需要核对。'}</p>
        <ul>{mode.metrics.map((v, i) => <li key={i}>{[v.name, v.metricKey, v.purpose, natures[v.nature], v.standardId].filter(Boolean).join(' · ')}</li>)}</ul>
      </section>}
      {row?.metrics.map(item => {
        const compatible = mode?.metrics.some(v => v.standardId === item.standard?.standardId && v.nature === item.definition?.nature)
        return <div key={item.metricId} className="form-fieldset">
          <MetricLine item={item} />
          <p>{compatible ? '可保留原 ID' : mode?.complete ? '新模式不支持，须显式结束' : '未列出，需核对'}</p>
          <Toggle title={'结束 ' + item.definition!.metricKey} value={end.includes(item.metricId)} disabled={!metrics}
            set={() => endItems(contains(end, item.metricId))} />
        </div>
      })}
      {metrics && <AddOutputs key={draft.mode} source={{ deviceId: id }} items={add} set={addItems} />}
    </>}
    {(creating || editing || switching) && <>
      {(!row || row.allowedActions.includes('CHANNEL_STATE')) && <>
        <Settings mode={mode} values={draft.parameters} set={parameters => patch({ parameters })} />
        <Difference value={manual} set={accept} />
      </>}
    </>}
    {action === 'DISABLE' && <p>停用后保留接线和指标。下级逻辑位置暂停使用，各自开关不变。</p>}
    {action === 'DELETE' && <p>只可删除未使用、未曾启用的空位置。删除后保留原编号和操作记录。</p>}
    {effective.fields}
  </Review>
}

export function MetricEditor({ target, close, row, channels, action }: SharedEditor & {
  row?: DeviceMetric; channels: AcquisitionChannel[]; action: MetricAction
}) {
  const id = target.device!.deviceId
  const [manual, accept] = useState(false)
  const [items, set] = useState<Addition[]>([])
  const [positions, select] = useState(channels.map(c => c.channelId))
  const [draft, edit] = useState(row?.definition)
  const effective = useEffective()
  const fields: M[] = []
  const delta = create(MetricDraftSchema)
  if (draft && row && action === 'UPDATE') {
    const old = row.definition!
    if (draft.name !== old.name) { fields.push(M.NAME); delta.name = draft.name }
    if (draft.lower !== old.lower) { fields.push(M.LOWER); if (draft.lower) delta.lower = draft.lower; else delta.clearLower = true }
    if (draft.upper !== old.upper) { fields.push(M.UPPER); if (draft.upper) delta.upper = draft.upper; else delta.clearUpper = true }
    if (draft.remark !== old.remark) { fields.push(M.REMARK); if (draft.remark) delta.remark = draft.remark; else delta.clearRemark = true }
  }
  const creating = action === 'CREATE', replacing = action === 'REPLACE'
  const chosen = channels.length ? channels.filter(c => positions.includes(c.channelId)) : [undefined]
  const rows = creating ? chosen.flatMap(c => items.map((a, i) => ({
    action, rowNumber: channels.length ? channels.indexOf(c!) * items.length + i + 1 : i + 1,
    channel: c && channelTarget(c), draft: a.draft, manualDifference: manual || undefined,
  }))) : [{
    action, rowNumber: 1, metric: row && metricTarget(row), changedFields: fields, manualDifference: manual || undefined,
    draft: replacing ? items[0]?.draft : fields.length ? delta : undefined,
  }]
  return <Review reason={effective.reason} method="saveMetricChange" targetId={id} close={close}
    disabled={!effective.valid || !rows.length || rows.length > 400 || action === 'UPDATE' && !fields.length || replacing && !items.length}
    preview={signal => api(routes.previewMetricChange, { target, rows, validFrom: effective.validFrom, reason: effective.reason }, signal)}>
    {row && <MetricLine item={row} />}
    {replacing && <p className="alert alert-warning">原项在切换时刻结束，同时生成新指标 ID。使用相邻时间段可保留局部键。</p>}
    {action === 'END' && <p className="alert alert-warning">结束后只读，原时段仍可试查。</p>}
    {creating && <>
      <strong>{channels.length ? '选中通道 ' + chosen.length : '设备本机'} · 待追加 {rows.length} 个指标</strong>
      <div className="device-scroll">{channels.map(c => <Toggle key={c.channelId} title={c.configuration!.code!}
        value={positions.includes(c.channelId)} set={() => select(contains(positions, c.channelId))} />)}</div>
    </>}
    {(creating || replacing) && <>
      <AddOutputs source={{ deviceId: id, channelId: row?.channelId ?? (channels.length === 1 ? channels[0]!.channelId : undefined) }}
        items={items} set={set} replacing={row} />
      <Difference value={manual} set={accept} />
    </>}
    {action === 'UPDATE' && draft && <MetricFields item={draft} standard={row?.standard} editing update={p => edit({ ...draft, ...p })} />}
    {effective.fields}
  </Review>
}
