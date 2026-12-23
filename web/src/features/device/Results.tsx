import { useRef, useState, type ReactNode } from 'react'
import { api, useCan } from '@/app/session'
import { AccordionItem, Button, ProgressBar } from '@/components/ui'
import { FormActions } from '@/components/layout'
import type { BatchResult, Counts, ItemResult } from '@/gen/device/v1/shared_pb'
import { deviceRoutes as routes } from './api'
import { actions, grants, labels, stateActions, useWorkspace, type BatchAction, type Check, type Field, type Picked } from './model'
import { modelText } from './Choices'
import { Changes, Details, Pager, refreshRecords, Status, useTask } from './shared'
import { saveWorkbook } from './workbook'

export const outcomes: Record<string, string> = {
  READY: '可办理', DUPLICATE: '需确认', FAILED: '失败', SUCCESS: '成功', SKIPPED: '跳过', PENDING: '未执行', UNKNOWN: '待核对', PROCESSING: '处理中',
}

function selected(item: ItemResult): Picked | undefined {
  if (item.result === 'SUCCESS') return item.current
  const { deviceId, deviceCode, name, version, membershipVersion, catalogStamp } = item
  if (deviceId && deviceCode && name && version && membershipVersion) return { deviceId, deviceCode, name, version, membershipVersion, catalogStamp }
}

function Versions({ item }: { item: ItemResult }) {
  const { version, membershipVersion, current } = item
  if (!version) return null
  return <>
    <p className="text-secondary">{item.result === 'SUCCESS' && '办理时 · '}资料版本 {String(version)} · 成员版本 {String(membershipVersion ?? '未记录')}</p>
    {current && !item.catalogStamp && <p className="text-secondary">实物或目录已变化，仅显示办理时的原始回执。</p>}
    {current && (current.version !== version || current.membershipVersion !== membershipVersion) &&
      <p>当前 · {current.deviceCode} · {current.name} · 资料版本 {String(current.version)} · 成员版本 {String(current.membershipVersion)}</p>}
  </>
}

export function Items({ rows, control }: { rows: ItemResult[]; control?(row: ItemResult): ReactNode }) {
  return <ul className="list-group list-group-flush device-rows">{rows.map(r => <li key={r.itemId} data-failed={r.result === 'FAILED'}
    className={r.result === 'FAILED' ? 'list-group-item list-group-item-danger' : 'list-group-item'}>
    <div className="d-flex align-items-center justify-content-between gap-2 flex-wrap">
      <strong>{r.rowNumber ? '第 ' + r.rowNumber + ' 行' : '第 ' + r.position + ' 项'} · {outcomes[r.result] ?? '待核对'}</strong>
      {r.status && <span>{r.result === 'SUCCESS' && '办理时　'}<Status value={r.status} /></span>}
    </div>
    <p>{[r.deviceCode ?? r.input?.deviceCode, r.name ?? r.input?.name].filter(Boolean).join(' · ')}</p>
    <Versions item={r} />
    {r.field && <p>字段　{labels[r.field as Field] || r.field}</p>}
    {r.message && <p>{r.message}</p>}
    {!!r.affectedActions.length && <p>可能影响　{r.affectedActions.join('、')}</p>}
    {!!r.matchingRows.length && <p>文件中匹配的行　{r.matchingRows.join('、')}</p>}
    {r.matches.map(d => <p key={d.deviceId}>匹配档案　{d.deviceCode} · {d.name}</p>)}
    {r.effectiveType && <p>类型　{r.effectiveType.pathNames.join(' / ')} · {modelText(r.modelSummary)}</p>}
    {r.matchedBy && <p>匹配方式　{({ TYPE_PATH: '类型路径', MODEL_CODE: '型号编码', MANUFACTURER_MODEL: '厂商与厂商型号', VENDOR_MODEL: '厂商与厂商型号' } as Record<string, string>)[r.matchedBy] ?? r.matchedBy}</p>}
    {!!r.changes.length && <Changes items={r.changes} />}
    {!!r.originalCells.length && <AccordionItem title="查看原行"><Details rows={['设备编码', '设备名称', '设备类型路径', '型号编码', '设备厂商', '厂商型号', '出厂序列号', '备注'].map((key, i) => [key, r.originalCells[i]])} /></AccordionItem>}
    {r.requestId && <AccordionItem title="核对编号"><p>请求编号　{r.requestId}</p><p>批次项编号　{r.itemId}</p></AccordionItem>}
    {control?.(r)}
  </li>)}</ul>
}

type Command = { operationId: string; batchId: string; previewToken?: string; continuation?: string; confirmedRowNumbers?: number[]; confirmRestore?: boolean; confirmations?: { itemId: string; confirmDifference: boolean; confirmDuplicate: boolean }[] }
function submit(code: string, req: Command, signal: AbortSignal) {
  switch (code) {
    case grants.batchBind: return api(routes.batchBindDeviceModel, req, signal)
    case 'device.model.enable': return api(routes.enableDeviceModels, req, signal)
    case 'device.model.disable': return api(routes.disableDeviceModels, req, signal)
    case 'device.model.classify': return api(routes.classifyDeviceModels, req, signal)
    case grants.import: return api(routes.importDevices, req, signal)
    case grants.enable: return api(routes.enableDevices, req, signal)
    case grants.disable: return api(routes.disableDevices, req, signal)
    case grants.retire: return api(routes.retireDevices, req, signal)
    case grants.delete: return api(routes.deleteDevices, req, signal)
    case grants.member: return api(routes.changeMembership, req, signal)
    default: throw new Error()
  }
}
export function useProgress() {
  const task = useTask()
  const paused = useRef(false)
  const [batch, update] = useState<BatchResult>()
  function execute(code: string, input: Command) {
    const { operationId, batchId } = input
    const type: Check['type'] = code === grants.import ? 'import' : code === grants.member ? 'member' : code === grants.batchBind ? 'binding' : code.startsWith('device.model.') ? 'model' : 'item'
    paused.current = false
    void task.run(async signal => {
      let command = input
      const used = new Set<string>()
      for (;;) {
        signal.throwIfAborted()
        const { batch: current } = await submit(code, command, signal)
        if (!current || current.action !== code) throw new Error()
        update(current)
        if (!current.continuation || current.status !== 'PROCESSING' || paused.current || signal.aborted || document.hidden) break
        if (used.has(current.continuation)) break
        used.add(current.continuation)
        command = { operationId, batchId, continuation: current.continuation }
      }
      refreshRecords()
    }, { id: operationId, type, batchId })
  }
  return { ...task, batch, execute, pause: () => { paused.current = true } }
}

export function CountSummary({ counts }: { counts: Counts }) {
  return <div className="card card-body gap-2" role="status">
    <p>共 {counts.total} 项 · 成功 {counts.success} · 失败 {counts.failed} · 跳过 {counts.skipped}</p>
    <p>待核对 {counts.unknown} · 未执行 {counts.pending} · 处理中 {counts.processing}</p>
    <ProgressBar label="办理进度" value={counts.total - counts.pending - counts.processing} max={counts.total} />
  </div>
}

export function Progress({ task }: { task: ReturnType<typeof useProgress> }) {
  const { batch } = task
  const [paused, pause] = useState(false)
  return <>
    <h2>正在分段办理</h2>
    {batch && <>
      <CountSummary counts={batch.counts!} />
      <p>业务操作编号　{batch.operationId}</p><p>批次编号　{batch.batchId}</p>
    </>}
    <p className="text-secondary">每段最多 20 项。暂停后可在“操作核对”中继续。</p>
    <Button variant="outline" disabled={paused} onClick={() => { task.pause(); pause(true) }}>
      {paused ? '正在完成当前段…' : '本段完成后暂停'}
    </Button>
  </>
}

async function readBatch(b: BatchResult, page: number, pageSize: number, result: string, signal: AbortSignal) {
  const paging = { page, pageSize, result: result || undefined }
  if (b.action === grants.batchBind) return (await api(routes.getBindingResult, { ...paging, operationId: b.operationId, batchId: b.batchId }, signal)).batch!
  if (b.action.startsWith('device.model.')) return (await api(routes.getModelOperation, { page, pageSize, operationId: b.operationId, batchId: b.batchId }, signal)).batch!
  if (b.action === grants.import) return (await api(routes.getImportResult, { ...paging, batchId: b.batchId }, signal)).batch!
  if (b.action === grants.member) return (await api(routes.getMembershipResult, { ...paging, batchId: b.batchId }, signal)).batch!
  return (await api(routes.getDeviceOperation, { ...paging, operationId: b.operationId }, signal)).batch!
}

export function Results({ initial, action }: { initial: BatchResult; action?: BatchAction }) {
  const [view, set] = useState(initial)
  const [filter, change] = useState('')
  const [selection, select] = useState<Picked[]>([])
  const { open } = useWorkspace()
  const allowed = useCan(grants.member)
  const resume = useProgress()
  const task = useTask()
  const [updated, mark] = useState(false)
  const batch = !updated && resume.batch ? resume.batch : view
  const { action: code, counts, operationId, batchId, status, continuation } = batch
  const canContinue = useCan(code)
  const bind = useCan(grants.batchBind)
  const canAdd = code === grants.import && allowed
  const type = code === grants.import ? 'import' : code === grants.member ? 'member' : code === grants.batchBind ? 'binding' : code.startsWith('device.model.') ? 'model' : 'item'
  const retryAction = action || stateActions.find(a => grants[a] === code)
  const count: Record<string, number> = { SUCCESS: counts!.success, FAILED: counts!.failed, SKIPPED: counts!.skipped, UNKNOWN: counts!.unknown, PENDING: counts!.pending }
  const total = count[filter] ?? counts!.total
  const read = (page: number, pageSize: number, next: string) => task.run(async signal => {
    const result = await readBatch(batch, page, pageSize, next, signal)
    mark(true); set(result); change(next)
  })
  const start = () => {
    if (!continuation) return
    change(''); mark(false)
    resume.execute(code, { operationId, batchId, continuation })
  }
  const chosenForRetry = retryAction && code !== grants.import && canContinue && filter === 'FAILED'
  const selectedForJoin = (canAdd || (bind && code === grants.import)) && filter === 'SUCCESS'
  const downloadable = code === grants.import && counts!.failed > 0
  if (resume.pending) return <Progress task={resume} />
  const uncertain = !!resume.error
  return <>
    <h2>{status === 'COMPLETED' ? '办理完成' : status === 'STOPPED' ? '已停止办理' : '办理尚未完成'}</h2>
    <CountSummary counts={counts!} />
    <p>业务操作编号　{operationId}</p><p>批次编号　{batchId}</p>
    {!!batch.message && <p className="alert alert-warning">{batch.message}</p>}
    {resume.feedback}{task.feedback}
    {uncertain ? <Button onClick={() => open({ kind: 'check', check: { id: operationId, type, batchId } })}>重新核对进度</Button> : <>
      {continuation && canContinue && <Button onClick={start} disabled={task.pending}>继续未执行的项目</Button>}
      {downloadable && <>
        <p className="text-secondary">24 小时内可下载失败行。请只重新上传修正后的失败行。</p>
        <Button variant="outline" disabled={task.pending} onClick={() => task.run(async signal => {
          saveWorkbook((await api(routes.getImportFailures, { batchId }, signal)).workbook!)
        })}>下载失败清单</Button>
      </>}
      {!code.startsWith('device.model.') && <div className="d-flex align-items-end gap-2 flex-wrap">
        <label className="flex-fill">
          <span className="form-label">按结果筛选</span>
          <select className="form-select" aria-label="按结果筛选" disabled={task.pending} value={filter} onChange={e => {
            select([]); void read(1, batch.pageSize, e.target.value)
          }}>
            <option value="">全部</option>{Object.keys(count).map(key => <option key={key} value={key}>{outcomes[key]}（{count[key]}）</option>)}
          </select>
        </label>
        <Button variant="outline" disabled={task.pending} onClick={() => read(batch.page, batch.pageSize, filter)}>刷新结果</Button>
      </div>}
      {canAdd && !selectedForJoin && <p className="text-secondary">筛选“成功”后可加入分组。</p>}
      {!!retryAction && code !== grants.import && !!counts!.failed && !chosenForRetry && <p className="text-secondary">筛选“失败”后可重新预览。</p>}
      <Items rows={batch.items} control={r => {
        const row = selected(r)
        if (!row) return null
        const picked = selection.some(x => x.deviceId === row.deviceId)
        return <div className="btn-list align-items-center">
          {(selectedForJoin || chosenForRetry) && <label className="form-check mb-0">
            <input className="form-check-input" type="checkbox" disabled={!picked && selection.length >= 200} checked={picked}
              onChange={() => select(picked ? selection.filter(x => x.deviceId !== row.deviceId) : [...selection, row])} />
            <span className="form-check-label">选择 {row.deviceCode}</span>
          </label>}
          <Button variant="link" onClick={() => open({ kind: 'view', id: row.deviceId })}>设备详情</Button>
        </div>
      }} />
      <Pager page={batch.page} pageSize={batch.pageSize} total={BigInt(total)}
        change={p => read(p.page ?? batch.page, p.pageSize ?? batch.pageSize, filter)} />
      {(selectedForJoin || chosenForRetry) && <FormActions>
        {selectedForJoin && bind && <Button disabled={!selection.length || task.pending} onClick={() => open({ kind: 'link', mode: 'batch', items: selection })}>批量补关联（{selection.length} / 200）</Button>}
        {(!selectedForJoin || canAdd) && <Button disabled={!selection.length || task.pending} onClick={() => open({ kind: 'batch',
          items: selection, action: selectedForJoin ? 'join' : retryAction! })}>
          {selectedForJoin ? '加入分组' : '重新预览' + actions[retryAction!]}（{selection.length} / 200）
        </Button>}
      </FormActions>}
    </>}
  </>
}

