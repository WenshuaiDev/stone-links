import { useState } from 'react'
import { create } from '@bufbuild/protobuf'
import { api } from '@/app/session'
import { FormGrid } from '@/components/layout'
import { AccordionItem, Button } from '@/components/ui'
import {
  ChannelDraftSchema, MetricDraftSchema, type AcquisitionMode, type CapabilityMetric, type ChannelDraft,
  type ChannelGroup, type MetricDraft, type MetricStandard, type ModelCapability, type ParameterSetting,
} from '@/gen/device/v1/acquisition_pb'
import { deviceRoutes as routes } from '../api'
import { firstPage, Pager } from '../shared'
import { Entry, MetricFields, Pick, Toggle, useEffective } from './Controls'
import { AddOutputs, type Addition, type SharedEditor } from './Editor'
import { codeAt, describe, purposes, replaceAt } from './helpers'
import { defaults, emptyMode, modeSettings, Modes, Settings } from './Modes'
import { Review } from './Review'
import { groupRange } from './CapabilitySummary'

type Output = { draft: MetricDraft; standard: MetricStandard; selected: boolean }
type Line = {
  rowNumber: number; channel: ChannelDraft; group?: ChannelGroup; selected: boolean; choices: Output[]
}
const outputs = (items: CapabilityMetric[], cap: ModelCapability, enabled: boolean): Output[] => items.flatMap(x => {
  const standard = cap.standards.find(v => v.standardId === x.standardId)
  return !standard ? [] : [{ standard, selected: !!x.selected && standard.enabled, draft: create(MetricDraftSchema, {
    standardId: x.standardId, metricKey: x.metricKey ?? standard.code, nature: x.nature,
    name: x.name ?? standard.name, purpose: x.purpose, enabled,
  }) }]
})
function choices(list: Output[]) { return list.filter(x => x.selected).map(x => x.draft) }

function SelectOutputs({ items, change, code }: { items: Output[]; change(items: Output[]): void; code: string }) {
  return <div className="acq-stack">{items.map((item, i) => <div className="form-fieldset" key={i}>
    <Toggle title={code + ' · ' + item.draft.metricKey + ' · ' + describe(item.standard) + (item.standard.enabled ? '' : '（已停用）')}
      value={item.selected} set={selected => change(replaceAt(items, i, { selected }))} disabled={!item.standard.enabled} />
    {item.selected && <AccordionItem title="调整实际指标">
      <MetricFields item={item.draft} standard={item.standard} update={patch => change(replaceAt(items, i, { draft: { ...item.draft, ...patch } }))} />
    </AccordionItem>}
  </div>)}</div>
}

function GroupSettings({ group, lines, apply, mode }: {
  group: ChannelGroup; lines: Line[]; apply(update: (line: Line) => Line): void
  mode(key: string): Partial<Line>
}) {
  const [key, select] = useState(group.defaultMode)
  const [from, start] = useState(group.start), [to, end] = useState(group.start + group.count - 1)
  const all = lines.every(l => l.selected)
  const current = group.modes.find(m => m.key === key)
  const first = lines.find(l => l.channel.mode === key)
  return <fieldset className="form-fieldset acq-stack">
    <legend className="form-label">{group.name} · {groupRange(group)}</legend>
    <Toggle title={'选择整组 ' + group.key} value={all} set={selected => apply(l => ({ ...l, selected }))} />
    <FormGrid>
      <Entry label="起号（含）" value={String(from || '')} set={v => start(Number(v))} />
      <Entry label="末号（含）" value={String(to || '')} set={v => end(Number(v))} />
      <Button variant="outline" onClick={() => apply(l => {
        const n = Number(l.channel.code?.slice(group.prefix.length))
        return { ...l, selected: n >= from && n <= to }
      })}>仅选上述区间</Button>
      <Pick label="整组模式" value={key} options={Object.fromEntries(group.modes.map(m => [m.key, m.name]))} set={k => {
        select(k)
        apply(l => {
          const p = mode(k)
          return { ...l, ...p, channel: { ...l.channel, ...p.channel } }
        })
      }} />
    </FormGrid>
    {current && first && <>
      <Settings mode={current} values={first.channel.parameters} set={parameters => apply(l => l.channel.mode === key ?
        { ...l, channel: { ...l.channel, parameters } } : l)} />
      {first.choices.map((x, i) => <Toggle key={i}
        title={'整组选用 ' + x.draft.metricKey + ' · ' + x.standard.unit + (x.standard.enabled ? '' : '（已停用）')}
        value={lines.filter(l => l.channel.mode === key).every(l => l.choices[i]?.selected)} disabled={!x.standard.enabled}
        set={selected => apply(l => l.channel.mode === key ? { ...l, choices: replaceAt(l.choices, i, { selected }) } : l)} />)}
    </>}
  </fieldset>
}

export function Generation({ target, close, capability, metrics }: SharedEditor & { capability?: ModelCapability; metrics: boolean }) {
  const id = target.device!.deviceId
  const scheme = capability?.draft?.schemes[0]
  const [key, select] = useState(scheme?.key)
  const active = capability?.draft?.schemes.find(s => s.key === key)
  const [prefix, identify] = useState('CH'), [start, begin] = useState('1'), [width, digits] = useState('2'), [count, size] = useState('1')
  const [purpose, use] = useState('EXTERNAL')
  const [modes, setModes] = useState<AcquisitionMode[]>([emptyMode()])
  const [mode, setMode] = useState('')
  const [settings, parameters] = useState<ParameterSetting[]>([])
  const [enabled, enable] = useState(false)
  const [manual, accept] = useState(false)
  const [standards, add] = useState<MetricStandard[]>([])
  const [items, replace] = useState<Addition[]>([])
  const effective = useEffective()
  const [paging, page] = useState(firstPage)
  const [local, setLocal] = useState<Output[]>(() => capability && metrics ? outputs(capability.draft!.localMetrics, capability, false) : [])
  function groupMode(group: ChannelGroup, key: string) {
    const m = group.modes.find(v => v.key === key)
    return {
      channel: create(ChannelDraftSchema, { mode: key, parameters: defaults(m) }),
      choices: metrics && capability && m ? outputs(m.metrics, capability, enabled) : [],
    }
  }
  function fromModel(groups: ChannelGroup[]) {
    let index = 0
    return groups.flatMap(group => Array.from({ length: group.count }, (_, i): Line => {
      const base = groupMode(group, group.defaultMode)
      const code = codeAt(group, i)
      return { rowNumber: ++index, selected: true, group, choices: base.choices, channel: { ...base.channel, code, name: code, enabled } }
    }))
  }
  const [lines, set] = useState<Line[]>(() => fromModel(scheme?.groups ?? []))
  const selected = lines.filter(l => l.selected)
  const rows = selected.map(l => ({ rowNumber: l.rowNumber, groupKey: l.group?.key, channel: l.channel, metrics: choices(l.choices) }))
  const countMetrics = rows.reduce((n, l) => n + l.metrics.length, 0)
  const localMetrics = choices(local)
  const over = rows.length > 100 || countMetrics + localMetrics.length > 400
  const offset = (paging.page - 1) * paging.pageSize
  function expand() {
    const size = Number(count)
    if (!Number.isInteger(size) || size < 1 || size > 100 || !Number.isInteger(+start) || +start < 1 ||
      !Number.isInteger(+width) || +width < 1 || +width > 6 || String(+start + size - 1).length > +width || !mode) return
    set(Array.from({ length: size }, (_, i) => {
      const code = codeAt({ prefix, start: Number(start), width: Number(width) }, i)
      return { rowNumber: i + 1, selected: true, choices: items.map(a => ({ ...a, selected: true })), channel: create(ChannelDraftSchema, {
        code, name: code, kind: 'PHYSICAL', purpose, mode, modes, parameters: settings, enabled,
      }) }
    }))
    page(firstPage)
  }
  const jump = (n: number) => {
    page({ ...paging, page: Math.ceil(n / paging.pageSize) })
    requestAnimationFrame(() => document.querySelector<HTMLElement>('[data-generation-line="' + n + '"] summary')?.focus())
  }
  const allowed = !!capability && metrics
  const groups = active ? active.groups.map(group => ({ name: group.name, lines: selected.filter(l => l.group === group) }))
    : [{ name: '手工生成', lines: selected }]
  return <Review reason={effective.reason} method="generateChannels" targetId={id} close={close} title="预览生成清单" jump={jump}
    overview={<>
      {active && <strong>{active.name} · 修订 {String(capability?.revision)}</strong>}
      {groups.map((g, i) => g.lines.length > 0 && <p key={i}>{g.name} · 已选 {g.lines.length} 路 ·
        首号 {g.lines[0]!.channel.code} · 末号 {g.lines.at(-1)!.channel.code}</p>)}
    </>}
    disabled={!effective.valid || over || !rows.length && !localMetrics.length}
    preview={signal => api(routes.previewChannelGeneration, {
      target, model: capability?.target, expectedRevision: capability?.revision, schemeKey: key, rows, localMetrics,
      validFrom: effective.validFrom, reason: effective.reason, manualDifference: manual || undefined,
    }, signal)}>
    <p>仅追加选中的缺项。已匹配项跳过，冲突时请单独变更已用位置。</p>
    <Toggle title="启用所选通道和指标" value={enabled} set={v => {
      enable(v)
      const update = (a: Addition) => ({ ...a, draft: { ...a.draft, enabled: v } })
      const patch = (a: Output) => ({ ...a, ...update(a) })
      replace(items.map(update))
      setLocal(local.map(patch))
      set(lines.map(l => ({ ...l, channel: { ...l.channel, enabled: v }, choices: l.choices.map(patch) })))
    }} />
    {capability ? <>
      <strong>按型号修订 {String(capability.revision)} 生成</strong>
      {!!scheme && <Pick label="接法" value={key}
        options={Object.fromEntries(capability.draft!.schemes.map(s => [s.key, s.name + ' · ' + s.key]))}
        set={k => { select(k); set(fromModel(capability.draft!.schemes.find(s => s.key === k)!.groups)); page(firstPage) }} />}
      {active?.groups.map(g => <GroupSettings key={active.key + '/' + g.key} group={g} lines={lines.filter(l => l.group === g)}
        mode={key => groupMode(g, key)} apply={fn => set(lines.map(l => l.group === g ? fn(l) : l))} />)}
      {allowed && local.length > 0 && <>
        <h4>另选本机指标</h4><SelectOutputs items={local} change={setLocal} code="本机" />
      </>}
    </> : <>
      <div className="acq-stack" onChangeCapture={() => set([])}>
        <FormGrid>
          <Entry label="编号前缀" value={prefix} set={identify} />
          <Entry label="起号" value={start} set={begin} />
          <Entry label="位数" value={width} set={digits} />
          <Entry label="数量" value={count} set={size} hint="每单最多 100 个位置" />
          <Pick label="接线用途" value={purpose} options={purposes} set={v => { use(v); replace([]) }} />
        </FormGrid>
        <Modes modes={modes} current={mode} choices={standards} manual remember={s => add([...standards, s])}
          set={(list, key) => {
            if (mode !== key) replace([])
            parameters(modeSettings(modes.find(m => m.key === mode), list.find(m => m.key === key), settings))
            setModes(list); setMode(key); set([])
          }} />
        <Settings mode={modes.find(m => m.key === mode)} values={settings} set={parameters} />
        {metrics && purpose !== 'SHARED' && <AddOutputs key={mode} source={{ deviceId: id }} items={items}
          set={values => { replace(values.map((a, i) => items[i] ? a : { ...a, draft: { ...a.draft, enabled } })); set([]) }} />}
      </div>
      <Toggle title="手工登记现场差异" value={manual} set={accept} />
      <Button variant="outline" onClick={expand} disabled={!mode || !Number.isInteger(+count) || +count < 1 ||
        +count > 100 || +width > 6 || +width < String(+start + +count - 1).length}>按编号展开清单</Button>
    </>}
    {!!lines.length && <>
      <h3>逐行调整</h3>
      {lines.slice(offset, offset + paging.pageSize).map((l, i) => {
        const edit = (v: Partial<Line>) => set(replaceAt(lines, i + offset, v))
        const patch = (v: Partial<ChannelDraft>) => edit({ channel: { ...l.channel, ...v } })
        const modes = l.group?.modes ?? l.channel.modes
        return <div key={l.rowNumber} data-generation-line={l.rowNumber}>
          <AccordionItem title={'第 ' + l.rowNumber + ' 行 · ' + l.channel.code + ' · ' + (l.selected ? choices(l.choices).length + ' 项' : '不生成')}>
            <div className="acq-stack">
              <Toggle title={'生成 ' + l.channel.code} value={l.selected} set={selected => edit({ selected })} />
              <Entry label="通道名称" value={l.channel.name} set={name => patch({ name })} />
              <Toggle title="启用通道" value={l.channel.enabled} set={enabled => patch({ enabled })} />
              <Pick label="实际模式" value={l.channel.mode} options={Object.fromEntries(modes.map(m => [m.key, m.name]))}
                set={mode => {
                  const m = modes.find(m => m.key === mode)
                  edit({ channel: { ...l.channel, mode, parameters: defaults(m) }, choices: capability && metrics && m
                    ? outputs(m.metrics, capability, enabled) : l.choices.map(a => ({ ...a, selected: false })) })
                }} />
              <Settings mode={modes.find(m => m.key === l.channel.mode)} values={l.channel.parameters} set={parameters => patch({ parameters })} />
              <SelectOutputs items={l.choices} change={choices => edit({ choices })} code={l.channel.code!} />
            </div>
          </AccordionItem>
        </div>
      })}
      <Pager {...paging} total={BigInt(lines.length)} change={p => page({ ...paging, ...p })} />
    </>}
    <p role="status">已选 {rows.length} 路 · 通道指标 {countMetrics} · 本机指标 {localMetrics.length} · 合计 {countMetrics + localMetrics.length}</p>
    {over && <p role="alert">每单最多 100 个位置、400 项指标变动。请减少选择，分单办理。</p>}
    {effective.fields}
  </Review>
}
