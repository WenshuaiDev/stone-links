import { useState } from 'react'
import { create, toJson } from '@bufbuild/protobuf'
import { api } from '@/app/session'
import { FormGrid } from '@/components/layout'
import { AccordionItem, Button } from '@/components/ui'
import {
  ChannelGroupSchema, PreviewCapabilityChangeRequestSchema, SensorMeasurementSchema, WiringSchemeSchema,
  type CapabilityDraft, type ChannelGroup, type ModelCapability, type WiringScheme,
} from '@/gen/device/v1/acquisition_pb'
import type { DeviceModel } from '@/gen/device/v1/catalog_pb'
import { deviceRoutes as routes } from '../api'
import { grants } from '../model'
import { Result, useRead } from '../shared'
import { Entry, Pick, Toggle } from './Controls'
import { emptyMode, Modes, Outputs, StandardPicker } from './Modes'
import { Review } from './Review'
import { kinds, purposes, removeAt, replaceAt } from './helpers'

import { CapabilitySummary, groupRange, total } from './CapabilitySummary'

function Editor({ cap, close }: { cap: ModelCapability; close(): void }) {
  const [draft, save] = useState<CapabilityDraft>(cap.draft!)
  const [choices, update] = useState(cap.standards)
  const [reason, why] = useState('')
  const [clear, toggle] = useState(false)
  const [reference, pick] = useState<number>()
  const remember = (s: ModelCapability['standards'][number]) => update(old => [...old.filter(v => v.standardId !== s.standardId), s])
  const source = { modelId: cap.modelId }
  const change = (p: Partial<CapabilityDraft>) => save({ ...draft, ...p })
  const fields = { target: cap.target, expectedRevision: cap.revision || undefined, draft: clear ? undefined : draft, clear: clear || undefined, reason }
  const wire = toJson(PreviewCapabilityChangeRequestSchema, create(PreviewCapabilityChangeRequestSchema, fields), { alwaysEmitImplicit: true })
  const bytes = new TextEncoder().encode(JSON.stringify(wire)).length
  const tooLarge = bytes > routes.previewCapabilityChange.policy!.maxBytes
  const empty = !draft.localMetrics.length && !draft.measurements.length && !draft.schemes.length
  return <Review method="saveModelCapability" targetId={cap.modelId} reason={reason} close={close} title="预览能力修订"
    disabled={tooLarge || !reason.trim() || empty && !clear} preview={signal => api(routes.previewCapabilityChange, fields, signal)}>
    {cap.revision > 0n && !cap.cleared && <Toggle title="明确清空当前全部能力" value={clear} set={toggle} />}
    {!clear && <>
      <h3>接法和通道组</h3>
      {draft.schemes.map((s, index) => {
        const set = (p: Partial<WiringScheme>) => change({ schemes: replaceAt(draft.schemes, index, p) })
        return <AccordionItem key={index} title={(s.name || '新接法') + ' · ' + total(s)} defaultOpen={index === draft.schemes.length - 1}>
          <div className="acq-stack">
            <FormGrid>
              <Entry label="接法键" value={s.key} required set={key => set({ key })} />
              <Entry label="接法名称" value={s.name} required set={name => set({ name })} />
            </FormGrid>
            {s.groups.map((g, i) => {
              const edit = (patch: Partial<ChannelGroup>) => set({ groups: replaceAt(s.groups, i, patch) })
              return <AccordionItem key={i} title={(g.name || '新通道组') + ' · ' + groupRange(g)} defaultOpen={i === s.groups.length - 1}>
                <div className="acq-stack"><FormGrid>
                  <Entry label="组键" value={g.key} set={key => edit({ key })} />
                  <Entry label="组名" value={g.name} set={name => edit({ name })} />
                  <Pick label="位置类别" value={g.kind} options={kinds} set={kind =>
                    edit({ kind, purpose: 'EXTERNAL', parentCode: undefined, discriminatorPrefix: undefined })} />
                  <Pick label="接线用途" value={g.purpose} options={Object.fromEntries(Object.entries(purposes).filter(([k]) => g.kind === 'PHYSICAL' || k !== 'SHARED'))}
                    set={purpose => edit({ purpose })} />
                  {g.kind === 'LOGICAL' && <>
                    <Entry label="共享父编号" value={g.parentCode} set={parentCode => edit({ parentCode })} />
                    <Entry label="区分键前缀" value={g.discriminatorPrefix} set={discriminatorPrefix => edit({ discriminatorPrefix })} />
                  </>}
                  <Entry label="编号前缀" value={g.prefix} set={prefix => edit({ prefix })} />
                  {(['start', 'width', 'count'] as const).map(key => <label key={key}>
                    <span className="form-label">{{ start: '起号', width: '位数', count: '数量' }[key]}</span>
                    <input className="form-control" type="number" min={1} max={key === 'width' ? 6 : key === 'count' ? 1024 : 999999}
                      value={g[key] || ''} onChange={e => edit({ [key]: Math.max(0, Math.min(key === 'width' ? 6 : 999999, Math.trunc(Number(e.target.value)))) })} />
                  </label>)}
                </FormGrid>
                <Modes modes={g.modes} current={g.defaultMode} choices={choices} source={source} remember={remember}
                  set={(modes, defaultMode) => edit({ modes, defaultMode })} />
                <div className="btn-list">
                  <Button variant="outline" disabled={s.groups.length >= 32} onClick={() =>
                    set({ groups: [...s.groups, { ...g, key: '', name: '', start: g.start + g.count }] })}>复制为下一组</Button>
                  <Button variant="link" onClick={() => set({ groups: removeAt(s.groups, i) })}>移除通道组</Button>
                </div></div>
              </AccordionItem>
            })}
            <Button variant="outline" disabled={s.groups.length >= 32} onClick={() => set({ groups: [...s.groups,
              create(ChannelGroupSchema, { kind: 'PHYSICAL', purpose: 'EXTERNAL', prefix: 'CH', start: 1, width: 2, count: 1, modes: [emptyMode()] })] })}>添加通道组</Button>
            <Button variant="link" onClick={() => change({ schemes: removeAt(draft.schemes, index) })}>移除接法</Button>
          </div>
        </AccordionItem>
      })}
      <Button variant="outline" disabled={draft.schemes.length >= 8} onClick={() => change({ schemes: [...draft.schemes, create(WiringSchemeSchema)] })}>添加接法</Button>
      <h3>本机输出</h3>
      <Outputs source={source} choices={choices} remember={remember} items={draft.localMetrics} change={localMetrics => change({ localMetrics })} local />
      <h3>传感器测量能力</h3>
      <p className="text-secondary">测量对象与信号是接线核对依据，不会自动创建实际指标。</p>
      {draft.measurements.map((m, i) => {
        const patch = (p: Partial<typeof m>) => change({ measurements: replaceAt(draft.measurements, i, p) })
        return <fieldset key={i} className="form-fieldset acq-stack">
          <FormGrid>
            <Entry label="测量对象" value={m.object} set={object => patch({ object })} required />
            <Entry label="测量原理" value={m.principle} set={v => patch({ principle: v || undefined })} />
            <Entry label="输出信号" value={m.signal} set={signal => patch({ signal })} required />
            <Entry label="辅助信号" value={m.auxiliarySignal} set={v => patch({ auxiliarySignal: v || undefined })} />
            <Entry label="参考量程" value={m.referenceRange} set={v => patch({ referenceRange: v || undefined })} />
            <Entry label="适用模式" value={m.modes.join(',')} set={v => patch({ modes: v ? v.split(/[,，]/) : [] })} hint="模式键用逗号分隔" />
          </FormGrid>
          {m.standardId && <p>参考标准　{choices.find(s => s.standardId === m.standardId)?.name}
            <Button variant="link" onClick={() => patch({ standardId: undefined, standardVersion: undefined })}>清除参考</Button></p>}
          <Button variant="outline" onClick={() => pick(reference === i ? undefined : i)}>选择参考标准</Button>
          {reference === i && <StandardPicker source={source} choose={s => { remember(s); patch({ standardId: s.standardId, standardVersion: undefined }); pick(undefined) }} />}
          <Button variant="link" onClick={() => { pick(undefined); change({ measurements: removeAt(draft.measurements, i) }) }}>移除测量能力</Button>
        </fieldset>
      })}
      <Button variant="outline" onClick={() => change({ measurements: [...draft.measurements, create(SensorMeasurementSchema)] })}>添加测量能力</Button>
    </>}
    <Entry label="修订事由" value={reason} set={why} max={256} required />
    <p role="status">完整请求 {bytes} / 262144 字节。{tooLarge && '超过 256 KiB，请精简接法、参数或候选清单。'}</p>
  </Review>
}

export function Capability({ row }: { row: DeviceModel }) {
  const query = useRead(routes.getModelCapability, { modelId: row.modelId })
  const [editing, edit] = useState<ModelCapability>()
  return <section className="acq acq-stack">
    <h3>采集能力 · 硬件 {row.hardwareVersion || '未登记'} · 型号资料版本 {String(row.version)}</h3>
    {editing ? <Editor cap={editing} close={() => edit(undefined)} /> : <Result query={query}>{data => <>
      {data.capability?.affectedDevices !== undefined && <p>影响可见设备 {String(data.capability.affectedDevices)} 台</p>}
      <CapabilitySummary cap={data.capability!} />
      {(data.capability?.allowedActions.includes(grants.capability) || row.allowedActions.includes(grants.capability)) &&
        <Button onClick={() => edit(data.capability)}>维护采集能力</Button>}
    </>}</Result>}
  </section>
}
