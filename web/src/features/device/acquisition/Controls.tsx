import { useState, type ReactNode } from 'react'
import { Button, StateTag } from '@/components/ui'
import { FormGrid } from '@/components/layout'
import type { AcquisitionSource, MetricDraft, MetricStandard } from '@/gen/device/v1/acquisition_pb'
import { instant, now, natures, numeric, valueTypes } from './helpers'

type EntryProps = { label: string; value?: string; set(value: string): void; hint?: string; required?: boolean; disabled?: boolean }
export function Entry({ label, value, set, hint, required, disabled, placeholder, max, invalid, decimal }: EntryProps & {
  placeholder?: string; max?: number; invalid?: boolean; decimal?: boolean
}) {
  const text = value ?? ''
  const tooLong = !!max && [...text.trim()].length > max
  return <label className="d-block"><span className="form-label">{label}</span>
    <input className={invalid || tooLong ? 'form-control is-invalid' : 'form-control'} autoComplete="off"
      inputMode={decimal ? 'decimal' : 'text'} required={required} disabled={disabled} value={text}
      onChange={e => set(e.target.value)} placeholder={placeholder} aria-invalid={invalid || tooLong} />
    {tooLong && <span className="invalid-feedback d-block">请缩短至 {max} 字以内</span>}
    {hint && <span className="form-hint">{hint}</span>}
  </label>
}
export function Pick({ label, value, set, options, empty, disabled, required }: EntryProps & { options: Record<string, string>; empty?: string }) {
  return <label className="d-block"><span className="form-label">{label}</span>
    <select className="form-select" value={value ?? ''} disabled={disabled} required={required} onChange={e => set(e.target.value)}>
      {(empty || !value) && <option value="">{empty ?? '请选择'}</option>}
      {Object.entries(options).map(([key, text]) => <option value={key} key={key}>{text}</option>)}
    </select>
  </label>
}
export function Toggle({ title, value, set, disabled }: { title: string; value?: boolean; set(v: boolean): void; disabled?: boolean }) {
  return <label className="form-check mb-0"><input className="form-check-input" type="checkbox" aria-label={title}
    checked={!!value} disabled={disabled} onChange={e => set(e.target.checked)} />
    <span className="form-check-label">{title}</span></label>
}
export function Moment({ label, value = '', set, required, hint }: EntryProps) {
  const [local, part] = value.split('.')
  return <div className="acq-moment">
    <label className="d-block"><span className="form-label">{label}（北京）</span>
      <input className="form-control" value={local} type="datetime-local" step="1" required={required}
        onChange={e => set(e.target.value ? e.target.value + (part ? '.' + part : '') : '')} /></label>
    <label className="d-block"><span className="form-label">微秒</span>
      <input className="form-control" aria-label={label + '微秒'} inputMode="numeric" maxLength={6} pattern="[0-9]{0,6}" placeholder="000000"
        disabled={!local} value={part ?? ''} onChange={e => {
          if (/^\d{0,6}$/.test(e.target.value)) set(local + (e.target.value ? '.' + e.target.value : ''))
        }} /></label>
    {hint && <span className="form-hint">{hint}</span>}
  </div>
}
export function useEffective() {
  const [start, when] = useState(now)
  const [reason, explain] = useState('')
  const validFrom = instant(start)
  return {
    validFrom, start, reason: reason.trim(), valid: !!validFrom && !!reason.trim() && [...reason.trim()].length <= 256,
    fields: <FormGrid>
      <Moment label="现场生效时间" value={start} set={when} required hint="按现场记录补登，不能排到未来。" />
      <Entry label="事由" value={reason} set={explain} max={256} required placeholder="说明变更或补登依据" />
    </FormGrid>,
  }
}
export function Card({ title, children, actions }: { title: string; children: ReactNode; actions?: ReactNode }) {
  return <section className="card">
    <div className="card-header flex-wrap gap-2"><h2 className="card-title">{title}</h2>
      {actions && <div className="ms-auto btn-list">{actions}</div>}</div>
    <div className="card-body acq-stack">{children}</div>
  </section>
}
export function Enabled({ enabled, ended }: { enabled?: boolean; ended?: boolean }) {
  return <StateTag tone={ended ? 'gray' : enabled ? 'green' : 'amber'}>{ended ? '已结束' : enabled ? '已启用' : '已停用'}</StateTag>
}
export function Source({ source }: { source?: AcquisitionSource }) {
  if (!source) return <>未记录</>
  return <>{source.manual ? '手工登记' : '按型号生成'} {source.modelId} {source.revision && '修订 ' + source.revision}
    {' '}{[source.schemeKey, source.groupKey, source.modeKey].filter(Boolean).join(' / ')}</>
}
export function MetricFields({ item, standard, update, editing = false }: {
  item: MetricDraft; standard?: MetricStandard; update(p: Partial<MetricDraft>): void; editing?: boolean
}) {
  return <>
    <FormGrid>
      <Entry label="显示名" value={item.name} set={name => update({ name })} max={100} required />
      {!editing && <>
        <Entry label="局部键" value={item.metricKey} set={metricKey => update({ metricKey })} max={64} />
        <Pick label="输出性质" value={item.nature} set={nature => update({ nature })}
          options={Object.fromEntries((standard?.natures ?? Object.keys(natures)).map(n => [n, natures[n] ?? n]))} />
        <Entry label="指标用途" value={item.purpose} set={purpose => update({ purpose: purpose || undefined })} />
      </>}
      {numeric(standard?.valueType) && <>
        <Entry decimal label="参考下限" value={item.lower} set={lower => update({ lower: lower || undefined })} />
        <Entry decimal label="参考上限" value={item.upper} set={upper => update({ upper: upper || undefined })} />
      </>}
      <Entry label="指标备注" value={item.remark} set={remark => update({ remark: remark || undefined })} max={500} />
    </FormGrid>
    {!editing && <Toggle title="启用指标" value={item.enabled} set={enabled => update({ enabled })} />}
    {standard && <small className="text-secondary">{valueTypes[standard.valueType]} {standard.quantity} {standard.unit} · 标准版本 {String(standard.version)}</small>}
  </>
}
export function Search({ title, find, placeholder }: { title: string; find(text: string): void; placeholder?: string }) {
  const [input, set] = useState('')
  return <div className="input-group">
    <input type="search" className="form-control" aria-label={title} placeholder={placeholder ?? title} value={input}
      onChange={e => set(e.target.value)} onKeyDown={e => { if (e.key === 'Enter') { e.preventDefault(); find(input.trim()) } }} />
    <Button variant="outline" onClick={() => find(input.trim())}>{title}</Button>
  </div>
}
