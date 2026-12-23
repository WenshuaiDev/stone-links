import { useState } from 'react'
import { api } from '@/app/session'
import { FormActions } from '@/components/layout'
import { Button } from '@/components/ui'
import { deviceRoutes as routes } from '@/features/device/api'
import { outcomes, Progress, Results, useProgress } from '@/features/device/Results'
import { firstPage, Pager, time, useExpiry, useTask } from '@/features/device/shared'
import type { BatchPreview } from '@/gen/device/v1/shared_pb'
import type { DeviceModel, DeviceType } from '@/gen/device/v1/catalog_pb'
import { CatalogSheet, Changes, modelRef, path, statuses, typeRef, TypeSelect } from './Shared'

export const batchLabels = { enable: '启用', disable: '停用', classify: '调类' }
export type BatchAction = keyof typeof batchLabels
export const batchActions = Object.keys(batchLabels) as BatchAction[]

export function ModelBatch({ rows, action, close, saved }: {
  rows: DeviceModel[]; action: BatchAction; close(): void; saved(): void
}) {
  const task = useTask()
  const run = useProgress()
  const [type, select] = useState<DeviceType>()
  const [reason, explain] = useState('')
  const [restore, confirm] = useState(false)
  const [preview, show] = useState<BatchPreview>()
  const expired = useExpiry(preview?.expiresAt)
  const [paging, page] = useState(firstPage)
  const [failed, filter] = useState(false)
  const items = preview?.items.filter(r => !failed || r.result === 'FAILED') ?? []
  const offset = (paging.page - 1) * paging.pageSize
  const check = () => {
    const targets = rows.map(modelRef)
    void task.run(async signal => {
      const response = action === 'enable' ? await api(routes.previewModelEnable, { targets }, signal)
        : action === 'disable' ? await api(routes.previewModelDisable, { targets, reason }, signal)
          : await api(routes.previewModelClassification, { targets, reason, type: typeRef(type!) }, signal)
      show(response.preview)
      confirm(false)
      page(firstPage)
      filter(false)
    })
  }
  const restoration = preview?.items.some(i => i.differenceRequired)
  const submit = () => run.execute('device.model.' + action, {
    operationId: crypto.randomUUID(), batchId: preview!.batchId, previewToken: preview!.previewToken,
    ...(action === 'classify' && { confirmRestore: restore }),
  })
  const blocked = !!run.unknown || run.pending || task.pending
  const done = run.batch || run.unknown ? saved : close
  return <CatalogSheet title={(rows.length > 1 ? '批量' : '') + batchLabels[action] + '型号'} close={done}
    busy={run.pending || task.pending} dirty={!run.batch && !run.unknown && (!!reason || !!type)}>
    {task.feedback}{run.feedback}
    {run.pending ? <Progress task={run} /> : run.batch && !run.error ? <>
      <Results initial={run.batch} />
      <FormActions><Button onClick={saved}>完成</Button></FormActions>
    </> : run.batch || run.unknown ? <p className="note">请求中断，请先核对办理结果。</p> : preview ? <>
      <h3>{preview.summary}，失败 {preview.counts!.failed}，跳过 {preview.counts!.skipped}</h3>
      {preview.warnings.map(w => <p className="note" key={w}>{w}</p>)}
      {reason && <p>事由　{reason}</p>}
      {!!preview.counts!.failed && <label className="choice"><input type="checkbox" checked={failed}
        onChange={e => { filter(e.target.checked); page(firstPage) }} />只看失败项</label>}
      <ul className="device-rows catalog-scroll">{items.slice(offset, offset + paging.pageSize).map(r => {
        const row = rows.find(x => x.modelId === r.modelId)!
        return <li key={r.itemId} data-failed={r.result === 'FAILED'}>
          <strong>第 {r.position} 项 · {outcomes[r.result]} · {statuses[row.status]}</strong>
          <p>{row.code} · {row.name}</p>
          {r.message && <p>{r.message}</p>}
          {r.differenceRequired && <p>本项将恢复可用</p>}
          <Changes items={r.changes} />
        </li>
      })}</ul>
      <Pager {...paging} total={BigInt(items.length)} change={patch => page({ ...paging, ...patch })} />
      {restoration && <label className="choice"><input type="checkbox" checked={restore} onChange={e => confirm(e.target.checked)} />确认调类后恢复可用</label>}
      <p role="status">{expired ? '预览已过期，请返回重新预览。' : '确认有效至 ' + time(preview.expiresAt)}</p>
      <FormActions>
        <Button disabled={blocked} variant="outline" onClick={() => show(undefined)}>返回修改</Button>
        <Button disabled={blocked || expired || restoration && !restore || !preview.counts!.ready} onClick={submit}>确认提交</Button>
      </FormActions>
    </> : <form className="space-y-4" onSubmit={e => { e.preventDefault(); check() }}>
      <p>已选 {rows.length} 个型号</p>
      <ul className="device-rows catalog-scroll">{rows.map(x => <li key={x.modelId}>
        <strong>{x.code} · {x.name} · {statuses[x.status]}</strong><p>{path(x.effectiveType!.pathNames)}</p>
      </li>)}</ul>
      {action === 'classify' && <TypeSelect title="调整到可用末级类型" value={type} change={select} />}
      {action !== 'enable' && <label>事由<input required data-limit={256} value={reason} onChange={e => explain(e.target.value)} /></label>}
      <FormActions><Button type="submit" disabled={blocked || action === 'classify' && !type}>预览变更</Button></FormActions>
    </form>}
  </CatalogSheet>
}
