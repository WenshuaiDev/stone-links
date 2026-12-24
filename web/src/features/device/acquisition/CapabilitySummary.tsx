import { useState } from 'react'
import { AccordionItem } from '@/components/ui'
import type { ChannelGroup, ModelCapability, WiringScheme } from '@/gen/device/v1/acquisition_pb'
import { Pick } from './Controls'
import { codeAt, describe, kinds, natures, purposes } from './helpers'

export function total(s: WiringScheme) {
  const count = (kind: string) => s.groups.reduce((n, g) => n + (g.kind === kind ? g.count : 0), 0)
  return '物理 ' + count('PHYSICAL') + ' 路 · 逻辑 ' + count('LOGICAL') + ' 路'
}
export function groupRange(g: ChannelGroup) {
  return codeAt(g, 0) + ' ～ ' + codeAt(g, g.count - 1) + ' · ' + g.count + ' 路'
}
export function CapabilitySummary({ cap }: { cap: ModelCapability }) {
  const d = cap.draft!
  const [index, select] = useState(0)
  const scheme = d.schemes[index] ?? d.schemes[0]
  const describeOutput = (item: ChannelGroup['modes'][number]['metrics'][number]) => {
    const standard = cap.standards.find(s => s.standardId === item.standardId)
    return [item.metricKey, item.name, standard ? describe(standard) : item.standardId,
      item.standardVersion && '引用版本 ' + item.standardVersion, item.purpose, natures[item.nature],
      item.selected && '默认', standard && !standard.enabled && '已停用'].filter(Boolean).join(' · ')
  }
  if (!cap.revision || cap.cleared) return <p>未登记能力{cap.cleared && ' · 已清空，修订 ' + cap.revision}</p>
  return <>
    <strong>能力修订 {String(cap.revision)} · {cap.usable ? '可用于生成' : '暂不可生成'}</strong>
    {scheme && <>
      <Pick label="核对接法" value={String(index)} options={Object.fromEntries(d.schemes.map((s, i) => [i, s.key + ' · ' + s.name]))}
        set={v => select(Number(v))} />
      <p>{total(scheme)}</p>
      {scheme.groups.map(g => <AccordionItem key={g.key} title={g.name + ' · ' + groupRange(g)}>
        <p>组键 {g.key} · {kinds[g.kind]} · {purposes[g.purpose]} · 默认模式 {g.defaultMode}</p>
        {g.kind === 'LOGICAL' && <p>共享父编号 {g.parentCode} · 区分键前缀 {g.discriminatorPrefix}</p>}
        {g.modes.map(m => <div key={m.key} className="mb-3">
          <strong>{m.name} · {m.key} · {m.signal}</strong>
          <p>{m.complete ? '已列为支持，未列项明确不支持' : '已列为支持，未列项未知'}</p>
          <ul>{m.metrics.map((v, i) => <li key={i}>{describeOutput(v)}</li>)}</ul>
          {m.parameters.map(p => <p key={p.key}>{p.name} · {p.key} · {p.required ? '必填' : '选填'} ·
            {p.kind === 'NUMBER' ? [p.lower ?? '不限', p.upper ?? '不限'].join(' ～ ') + ' ' + (p.unit ?? '') :
              p.kind === 'ENUM' ? p.options.join(' / ') : '布尔'} · 默认 {p.defaultValue ?? '无'}</p>)}
        </div>)}
      </AccordionItem>)}
    </>}
    {!!d.localMetrics.length && <><h4>本机候选</h4><ul>{d.localMetrics.map((v, i) => <li key={i}>{describeOutput(v)}</li>)}</ul></>}
    {!!d.measurements.length && <><h4>传感器测量能力</h4>{d.measurements.map((m, i) =>
      <p key={i}>{[m.object, m.principle, m.signal, m.auxiliarySignal, m.referenceRange, m.modes.join(' / '),
        cap.standards.find(s => s.standardId === m.standardId)?.name, m.standardVersion && '引用版本 ' + m.standardVersion]
        .filter(Boolean).join(' · ')}</p>)}</>}
  </>
}

