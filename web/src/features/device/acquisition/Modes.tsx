import { useState } from 'react'
import { create } from '@bufbuild/protobuf'
import { FormGrid } from '@/components/layout'
import { AccordionItem, Button } from '@/components/ui'
import {
  AcquisitionModeSchema, CapabilityMetricSchema, ParameterDefinitionSchema, ParameterSettingSchema,
  type AcquisitionMode, type CapabilityMetric, type MetricStandard, type ParameterDefinition, type ParameterSetting,
} from '@/gen/device/v1/acquisition_pb'
import { deviceRoutes as routes } from '../api'
import { firstPage, Pager, Result, useRead } from '../shared'
import { Entry, Pick, Search, Toggle } from './Controls'
import { describe, natures, removeAt, replaceAt } from './helpers'

export type ChoiceSource = { modelId: string } | { deviceId: string; channelId?: string }
export function StandardPicker({ source, choose }: { source: ChoiceSource; choose(item: MetricStandard): void }) {
  const [paging, page] = useState(firstPage), [keyword, search] = useState('')
  const fromModel = 'modelId' in source
  const fields = { ...paging, keyword: keyword || undefined }
  const model = useRead(routes.listCapabilityStandards, { ...fields, modelId: fromModel ? source.modelId : '' }, fromModel)
  const device = useRead(routes.listMetricChoices, { ...fields, ...(!fromModel && source) }, !fromModel)
  const query = fromModel ? model : device
  return <div className="acq-stack">
    <Search title="查找标准" placeholder="输入名称、编码、物理量或单位" find={v => { search(v); page(firstPage) }} />
    {!fromModel && device.data?.warnings.map(w => <p key={w} className="text-warning">{w}</p>)}
    <Result<{ items: MetricStandard[]; total: bigint }> query={query}>{data => <>
      {data.items.length ? <div className="device-scroll list-group">
        {data.items.map(s => <button className="list-group-item list-group-item-action btn text-start justify-content-start"
          type="button" key={s.standardId} onClick={() => choose(s)}>{describe(s)}</button>)}
      </div> : <p className="alert alert-info">未找到可用标准。可保留当前草案，联系标准库维护员补建后再查。</p>}
      <Pager {...paging} total={data.total} change={p => page({ ...paging, ...p })} />
      <Button variant="link" onClick={() => query.refetch()}>刷新候选</Button>
    </>}</Result>
  </div>
}

export function Outputs({ source, choices, remember, items, change, local }: {
  source: ChoiceSource; choices: MetricStandard[]; remember(s: MetricStandard): void
  items: CapabilityMetric[]; change(rows: CapabilityMetric[]): void; local?: boolean
}) {
  const [choosing, show] = useState(false)
  return <div className="acq-stack">
    {items.map((row, i) => {
      const selected = choices.find(s => s.standardId === row.standardId)
      const edit = (p: Partial<CapabilityMetric>) => change(replaceAt(items, i, p))
      return <div className="form-fieldset acq-stack" key={i}>
        <strong>{selected ? describe(selected) : row.metricKey ?? row.standardId} {selected && !selected.enabled && '（已停用，仅可保留原引用）'}</strong>
        <FormGrid>
          <Entry label="局部键" value={row.metricKey} set={v => edit({ metricKey: v || undefined })} />
          <Entry label="建议名称" value={row.name} set={v => edit({ name: v || undefined })} />
          <Entry label="用途" value={row.purpose} set={v => edit({ purpose: v || undefined })} />
          <Pick label="性质" value={row.nature} set={nature => edit({ nature })}
            options={Object.fromEntries((selected?.natures ?? [row.nature]).map(n => [n, natures[n] ?? n]))} />
        </FormGrid>
        <Toggle title="生成时默认勾选" value={row.selected} set={selected => edit({ selected })} />
        <Button variant="link" onClick={() => change(removeAt(items, i))}>移除输出</Button>
      </div>
    })}
    <Button variant="outline" disabled={items.length >= (local ? 64 : 32)} onClick={() => show(!choosing)}>
      {choosing ? '收起标准选择' : local ? '添加本机候选' : '添加模式输出'}
    </Button>
    {choosing && <StandardPicker source={source} choose={s => {
      remember(s)
      change([...items, create(CapabilityMetricSchema, { standardId: s.standardId, metricKey: s.code, nature: s.natures[0] })])
      show(false)
    }} />}
  </div>
}

function ParameterValue({ label, definition: p, value, set }: {
  label: string; definition: ParameterDefinition; value?: string; set(value?: string): void
}) {
  return p.kind === 'NUMBER' ? <Entry label={label} value={value} decimal set={v => set(v || undefined)}
    hint={[p.unit, p.lower !== undefined ? '下限 ' + p.lower : '', p.upper !== undefined ? '上限 ' + p.upper : ''].filter(Boolean).join(' · ')} />
    : <Pick label={label} value={value} set={v => set(v || undefined)} empty="未设置"
      options={p.kind === 'BOOLEAN' ? { true: '是', false: '否' } : Object.fromEntries(p.options.map(v => [v, v]))} />
}
export function defaults(mode?: AcquisitionMode) {
  return mode?.parameters.filter(p => p.defaultValue !== undefined).map(p =>
    create(ParameterSettingSchema, { key: p.key, value: p.defaultValue })) ?? []
}
export function modeSettings(before: AcquisitionMode | undefined, next: AcquisitionMode | undefined, values: ParameterSetting[]) {
  if (!before || before.key !== next?.key) return defaults(next)
  return next.parameters.flatMap(p => {
    const old = before.parameters.find(v => v.key === p.key)
    const actual = values.find(v => v.key === p.key)
    if (old && old.kind === p.kind && old.unit === p.unit && old.lower === p.lower && old.upper === p.upper &&
      (p.kind !== 'ENUM' || !actual || p.options.includes(actual.value)) && old.defaultValue === p.defaultValue) return actual ?? []
    return p.defaultValue === undefined ? [] : create(ParameterSettingSchema, { key: p.key, value: p.defaultValue })
  })
}
export function Settings({ mode, values, set }: { mode?: AcquisitionMode; values: ParameterSetting[]; set(values: ParameterSetting[]): void }) {
  if (!mode?.parameters.length) return null
  return <FormGrid>{mode.parameters.map((p, i) => {
    const value = values.find(v => v.key === p.key)
    return <ParameterValue key={i} label={p.name + ' · ' + p.key + (p.required ? '（必填）' : '')} definition={p}
      value={value?.value} set={next => {
        const rest = values.filter(v => v.key !== p.key)
        set(next === undefined ? rest : [...rest, create(ParameterSettingSchema, { key: p.key, value: next })])
      }} />
  })}</FormGrid>
}
function Parameters({ defs, change }: { defs: ParameterDefinition[]; change(next: ParameterDefinition[]): void }) {
  return <>
    {defs.map((p, i) => {
      const update = (patch: Partial<ParameterDefinition>) => change(replaceAt(defs, i, patch))
      return <fieldset className="form-fieldset acq-stack" key={i}>
        <legend className="form-label">参数 {i + 1}</legend>
        <FormGrid>
          <Entry label="参数键" value={p.key} max={64} set={key => update({ key })} required />
          <Entry label="参数名称" value={p.name} max={80} set={name => update({ name })} required />
          <Pick label="参数类型" options={{ NUMBER: '数值', ENUM: '枚举', BOOLEAN: '布尔' }} value={p.kind} set={kind =>
            update({ kind, lower: undefined, upper: undefined, options: [], defaultValue: undefined, unit: undefined })} />
          {p.kind === 'NUMBER' && <>
            <Entry label="参数单位" value={p.unit} max={24} set={v => update({ unit: v || undefined })} />
            <Entry label="下限" decimal value={p.lower} set={v => update({ lower: v || undefined })} />
            <Entry label="上限" decimal value={p.upper} set={v => update({ upper: v || undefined })} />
          </>}
          {p.kind === 'ENUM' && <Entry label="枚举选项" value={p.options.join(',')} hint="用逗号分隔，最多 32 项"
            set={v => { const options = v.split(/[,，]/); update({ options, defaultValue: options.includes(p.defaultValue ?? '') ? p.defaultValue : undefined }) }} />}
          <ParameterValue label="默认值" definition={p} value={p.defaultValue} set={defaultValue => update({ defaultValue })} />
        </FormGrid>
        <Toggle title="必填参数" value={p.required} set={required => update({ required })} />
        <Button variant="link" onClick={() => change(removeAt(defs, i))}>移除参数</Button>
      </fieldset>
    })}
    <Button variant="outline" disabled={defs.length >= 16}
      onClick={() => change([...defs, create(ParameterDefinitionSchema, { kind: 'NUMBER' })])}>添加模式参数</Button>
  </>
}

export const emptyMode = () => create(AcquisitionModeSchema)
export function Modes({ modes, current, set, source, choices, remember, manual }: {
  modes: AcquisitionMode[]; current: string; set(modes: AcquisitionMode[], current: string): void
  source?: ChoiceSource; choices: MetricStandard[]; remember(s: MetricStandard): void; manual?: boolean
}) {
  return <div className="acq-stack">
    {modes.map((m, i) => {
      const update = (patch: Partial<AcquisitionMode>) => {
        const next = replaceAt(modes, i, patch)
        set(next, (current === m.key || modes.length === 1) && patch.key !== undefined ? patch.key : current)
      }
      return <AccordionItem key={i} title={'模式 ' + (m.name || i + 1) + ' · ' + m.metrics.length + ' 项输出'} defaultOpen={i === modes.length - 1}>
        <div className="acq-stack">
          <FormGrid>
            <Entry label="模式键" value={m.key} required placeholder="如 VW" set={key => update({ key, ...(m.name === m.key && { name: key }) })} />
            <Entry label="模式名称" value={m.name} required set={name => update({ name })} />
            <Entry label="输入信号" value={m.signal} set={v => update({ signal: v || undefined })} />
          </FormGrid>
          {source && <>
            <Toggle title="输出清单完整，未列项明确不支持" value={m.complete} set={complete => update({ complete })} />
            <Outputs source={source} choices={choices} remember={remember} items={m.metrics} change={metrics => update({ metrics })} />
          </>}
          <Parameters defs={m.parameters} change={parameters => update({ parameters })} />
          {modes.length > 1 && <Button variant="link" onClick={() => {
            const left = removeAt(modes, i)
            set(left, current === m.key ? left[0]!.key : current)
          }}>移除模式</Button>}
        </div>
      </AccordionItem>
    })}
    <Button variant="outline" disabled={modes.length >= 16} onClick={() => set([...modes, emptyMode()], current)}>添加支持模式</Button>
    <Pick label={manual ? '实际模式' : '默认模式'} value={current} options={Object.fromEntries(modes.filter(m => !!m.key).map(m => [m.key, m.name || m.key]))}
      set={key => set(modes, key)} />
  </div>
}
