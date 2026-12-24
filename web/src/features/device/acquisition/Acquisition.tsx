import { useEffect, useRef, useState, type ReactNode } from 'react'
import { Button } from '@/components/ui'
import { AccessTabs } from '@/features/access/Shared'
import type { AcquisitionSummary, GetAcquisitionCapabilityResponse } from '@/gen/device/v1/acquisition_pb'
import { DeviceStatus, type DeviceRow } from '@/gen/device/v1/shared_pb'
import { deviceRoutes as routes } from '../api'
import { modelText } from '../Choices'
import { grants, useWorkspace, type HistoricalPosition } from '../model'
import { Changes, Result, Sheet, Status, useRead, refreshRecords } from '../shared'
import { CapabilitySummary } from './CapabilitySummary'
import { Card, Source } from './Controls'
import { Channels, Metrics } from './Positions'
import { Checks, History, Resolve } from './Trace'
import { Connections } from './Wiring'
import { Generation } from './Generation'
import { label, time } from './helpers'
import './acquisition.css'

type Destination = '通道' | '实际指标' | '设备连接' | '型号对比' | '配置检查' | '配置历史' | '归属试查'
export type Position = Partial<HistoricalPosition> & { metricId?: string; metricKey?: string; peerId?: string }
export type Screen = {
  deviceId: string; deviceLabel: string; summary: AcquisitionSummary; position: Position
  go(tab: Destination, position?: Position): void
  show(title: string, content: ReactNode): void
  close(): void
  writable: boolean
}
function Overview({ summary: s, go }: Screen) {
  return <div className="acq-stack">
    <div className="acq-overview">
      {[
        ['物理位置', s.physicalCount], ['逻辑位置', s.logicalCount], ['启用位置', s.enabledCount],
        ['通道指标', s.channelMetrics], ['本机指标', s.localMetrics], ['总指标', s.totalMetrics], ['可见接线', s.visibleConnections],
      ].map(([name, count]) => count !== undefined && <div key={name} data-count={name}>
        <span className="text-secondary">{name}</span><strong>{count}</strong>
      </div>)}
    </div>
    <div className="d-flex flex-wrap align-items-center gap-2">
      <strong>当前检查 · {label(s.state)}</strong>
      {s.restricted && <span className="text-secondary">接线未核验，仅列本机可核实资料。</span>}
      <Button variant="link" onClick={() => go('配置检查')}>查看检查依据</Button>
    </div>
  </div>
}
function Compare({ screen, data }: { screen: Screen; data: GetAcquisitionCapabilityResponse }) {
  const { summary: s, close, show, writable } = screen
  const cap = data.capability
  return <div className="acq-stack">
    <Card title="当前型号能力" actions={writable && cap?.usable && s.allowedActions.includes(grants.channel) &&
      <Button onClick={() => show('按型号生成', <Generation target={s.target!} close={close} capability={cap}
        metrics={s.allowedActions.includes(grants.metric)} />)}>按型号生成</Button>}>
      {cap && !cap.cleared ? <CapabilitySummary cap={cap} /> : <p>当前没有可用的型号能力，可直接建立现场配置。</p>}
    </Card>
    <Card title="已应用的来源">
      {data.applied.map((source, i) => <Source key={i} source={source} />)}
      {!data.applied.length && <p>暂无应用记录</p>}
    </Card>
    <Card title="现场配置与当前能力的差异">
      <p>再次应用只能追加缺项，匹配项跳过。已有位置、接线和指标须分别调整。</p>
      {data.differences.length ? <Changes items={data.differences} /> : <p>未列出差异</p>}
    </Card>
  </div>
}
type Editor = { title: string; content: ReactNode }
function Content({ device: d, summary: s, reverse, asOf, edit }: {
  device: DeviceRow; summary: AcquisitionSummary; reverse?: boolean; asOf?: HistoricalPosition; edit(editor?: Editor): void
}) {
  const deviceId = d.deviceId
  const capability = useRead(routes.getAcquisitionCapability, { deviceId })
  const connections = s.allowedActions.includes(grants.connections)
  const history = s.allowedActions.includes(grants.timeline)
  const tabs: Destination[] = ['通道', '实际指标']
  if (connections) tabs.push('设备连接')
  tabs.push('型号对比', '配置检查')
  if (history) tabs.push('配置历史')
  tabs.push('归属试查')
  const [pane, set] = useState<{ tab: Destination; position: Position; index: number }>(
    asOf && history ? { tab: '实际指标', position: asOf, index: 0 } :
      { tab: reverse && connections ? '设备连接' : '通道', position: {}, index: 0 })
  const active = tabs.includes(pane.tab) ? pane.tab : '通道'
  const screen: Screen = {
    summary: s, deviceId, deviceLabel: d.deviceCode + ' · ' + d.name, position: pane.position, writable: d.status !== DeviceStatus.RETIRED,
    show: (title, content) => edit({ title, content }), close: () => edit(),
    go: (tab, position = {}) => {
      edit()
      set({ tab, position, index: pane.index + 1 })
    },
  }
  return <>
    <div className="card">
      <div className="card-body acq-stack">
        <div className="d-flex flex-wrap gap-2 align-items-center">
          <h2 className="mb-0">{d.deviceCode} · {d.name}</h2><Status value={d.status} />
        </div>
        <div>{d.modelSummary ? modelText(d.modelSummary) : d.effectiveType?.pathNames.join(' / ')}
          <p className="mb-0 text-secondary">实物修改 {time(d.updatedAt)} · 配置修改 {time(s.updatedAt)}（北京时间）</p>
        </div>
        <Overview {...screen} />
      </div>
    </div>
    <AccessTabs tabs={tabs} active={active} choose={name => { if (active !== name) screen.go(name as Destination) }} />
    <div className="acq-stack" key={pane.index}>
      {active === '通道' && <Channels {...screen} capability={capability.data?.capability} />}
      {active === '实际指标' && <Metrics {...screen} />}
      {active === '型号对比' && <Result query={capability}>{data => <Compare screen={screen} data={data} />}</Result>}
      {active === '设备连接' && <Connections deviceId={deviceId} channelId={pane.position.channelId} reverse={reverse && !pane.index} history={history} />}
      {active === '配置检查' && <Checks {...screen} />}
      {active === '配置历史' && <History {...screen} />}
      {active === '归属试查' && <Resolve {...screen} device={d} history={history} />}
    </div>
  </>
}
export function Acquisition({ id, reverse, asOf }: { id: string; reverse?: boolean; asOf?: HistoricalPosition }) {
  const { close, open } = useWorkspace()
  const summary = useRead(routes.getAcquisitionSummary, { deviceId: id })
  const device = useRead(routes.getDevice, { deviceId: id })
  const [editor, edit] = useState<Editor>()
  const heading = useRef<HTMLHeadingElement>(null)
  useEffect(() => { heading.current?.focus() }, [id])
  return <div className="acq acq-workspace acq-stack">
    <div className="d-flex flex-wrap align-items-center justify-content-between gap-2">
      <h1 tabIndex={-1} className="page-title" ref={heading}>采集配置</h1>
      <div className="btn-list">
        <Button variant="outline" onClick={close}>返回台账</Button>
        <Button variant="outline" onClick={refreshRecords}>刷新配置</Button>
        <Button variant="outline" onClick={() => open({ kind: 'check', check: { type: 'acquisition', id: '' } })}>操作核对</Button>
      </div>
    </div>
    <Result query={summary}>{data => <Result query={device}>{detail =>
      <Content device={detail.detail!.device!} summary={data.summary!} reverse={reverse} asOf={asOf} edit={edit} />
    }</Result>}</Result>
    {editor && <Sheet title={editor.title} onCancel={() => edit(undefined)}>
      <div className="acq acq-stack">{editor.content}</div>
    </Sheet>}
  </div>
}
