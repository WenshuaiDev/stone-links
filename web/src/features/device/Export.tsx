import { useEffect, useState } from 'react'
import { useQuery } from '@tanstack/react-query'
import type { ExportJob } from '@/gen/device/v1/shared_pb'
import type { PreviewExportResponse } from '@/gen/device/v1/device_pb'
import { api, useIdentityKey } from '@/app/session'
import { Button, ProgressBar } from '@/components/ui'
import { FormActions } from '@/components/layout'
import { Problem } from '@/components/Feedback'
import { ApiFailure } from '@/lib/client'
import { deviceRoutes as routes, reasons } from './api'
import { Sheet, Details, time, useExpiry, useTask } from './shared'
import { type Filter, type Picked, useWorkspace } from './model'
import { download } from './workbook'

const states: Record<string, string> = {
  QUEUED: '排队中', GENERATING: '生成中', READY: '可下载', CANCELLED: '已取消', FAILED: '生成失败', EXPIRED: '已过期',
}
const waiting = (job: ExportJob) => ['QUEUED', 'GENERATING'].includes(job.status)

export function Job({ initial }: { initial: ExportJob }) {
  const [parts, progress] = useState(0)
  const [complete, finish] = useState(false)
  const [cancelled, cancel] = useState(false)
  const { open } = useWorkspace()
  const task = useTask()
  const exportId = initial.exportId
  const query = useQuery({
    queryKey: ['export', ...useIdentityKey(), exportId],
    queryFn: async ({ signal }) => (await api(routes.getExportStatus, { exportId }, signal, true)).job!,
    initialData: initial, gcTime: 0,
    refetchInterval: q => {
      const job = q.state.data
      if (!job || q.state.error || cancelled) return false
      if (waiting(job)) return 500
      return job.status === 'READY' ? 4000 : false
    },
  })
  const job = query.data ?? initial
  const expired = useExpiry(job.expiresAt)
  useEffect(() => {
    if (expired && !cancelled) void query.refetch()
  }, [expired, cancelled, query.refetch])
  const save = () => task.run(async signal => {
    progress(0); finish(false)
    try {
      await download(exportId, job.parts, signal, progress)
      finish(true)
    } catch (err) {
      void query.refetch()
      throw err
    }
  })
  function stop() {
    const operationId = crypto.randomUUID()
    void task.run(async signal => {
      await api(routes.cancelExport, { operationId, exportId }, signal)
      cancel(true)
      void query.refetch()
    }, { type: 'export', id: job.operationId })
  }
  if (query.isError) return <Problem error={query.error} onRetry={() => query.refetch()} />
  const state = cancelled ? 'CANCELLED' : expired ? 'EXPIRED' : job.status
  return <>
    <h2 aria-live="polite">导出任务 · {states[state] || '状态待核对'}</h2>
    <ProgressBar value={job.progress} max={100} label="生成进度" />
    <Details rows={[['设备数', String(job.rowCount)], ['生成进度', job.progress + '%'], ['文件分段', String(job.parts)],
      ['有效至（北京）', time(job.expiresAt)], ['任务编号', exportId], ['业务操作编号', job.operationId]]} />
    {job.reasonCode && <p className="alert alert-warning">{reasons[job.reasonCode] || '无法继续交付，请核对权限和设备资料后重新发起。'}</p>}
    {task.feedback}
    {complete && <p role="status">全部分段校验通过，文件已交给浏览器保存。</p>}
    {task.pending && parts > 0 && <p role="status">正在接收第 {parts} / {job.parts} 段</p>}
    <FormActions>
      {(waiting(job) || state === 'READY') && !cancelled && !expired &&
        <Button variant="outline" disabled={task.pending || !!task.unknown} onClick={stop}>取消导出</Button>}
      {task.unknown && <Button onClick={() => open({ kind: 'check', check: { type: 'export', id: job.operationId } })}>检查任务状态</Button>}
      {state === 'READY' && <Button disabled={task.pending || !!task.unknown} onClick={save}>下载文件</Button>}
      {!expired && !cancelled && <Button variant="outline" disabled={task.pending || query.isFetching} onClick={() => query.refetch()}>刷新状态</Button>}
    </FormActions>
  </>
}

export function Export({ items, filter }: { items?: Picked[]; filter?: Filter }) {
  const ids = items?.map(d => d.deviceId)
  const task = useTask()
  const [data, set] = useState<PreviewExportResponse>()
  const [job, show] = useState<ExportJob>()
  const { close } = useWorkspace()
  const preview = data?.preview
  const expired = useExpiry(preview?.expiresAt)
  const selected = preview?.items.filter(i => i.result === 'READY').map(i => i.deviceId!) ?? []
  const inspect = () => task.run(async signal => {
    const result = await api(routes.previewExport, { source: ids ? { case: 'selection', value: { deviceIds: ids } }
      : { case: 'filter', value: filter! } }, signal)
    if (ids && (result.preview!.items.length !== ids.length || result.preview!.items.some((item, i) =>
      item.position !== i + 1 || item.result === 'READY' && item.deviceId !== ids[i]))) throw new Error()
    set(result)
  })
  function start() {
    if (!data || !preview || !data.eligibleCount || expired || (ids && selected.length !== data.eligibleCount)) return
    const operationId = crypto.randomUUID()
    void task.run(async signal => {
      const result = await api(routes.startExport, { operationId, previewToken: preview.previewToken,
        confirmedDeviceIds: ids ? selected : [] }, signal)
      show(result.job)
    }, { type: 'export', id: operationId })
  }
  return <Sheet title={ids ? '导出已选' : '按筛选导出'} busy={task.pending}
    hint="最多 10,000 台，文件不超过 16 MiB。导出结果仅本次登录可用，可下载后保留 15 分钟。">
    {task.feedback}
    {task.error instanceof ApiFailure && task.error.issue?.violations.some(v => v.field === 'filter.rowLimit') &&
      <p className="alert alert-danger" role="alert">可导出的设备超过 10,000 台，请缩小筛选范围后重新预检。</p>}
    {job ? <Job initial={job} /> : <>
      <p>{ids ? '当前勾选 ' + ids.length + ' 台，请核对逐台导出资格。' :
        '将按已提交的筛选和排序导出全部可读且可导出的设备，不受当前页限制。'}</p>
      {data && preview && <>
        <h2>{preview.summary}</h2>
        <p className="text-secondary">导出字段　{data.fields.join('、')}</p>
        {preview.warnings.map(w => <p className="alert alert-warning" key={w}>{w}</p>)}
        {!!items && <ul className="list-group list-group-flush device-rows">{preview.items.map((item, i) => <li key={item.itemId} data-failed={item.result !== 'READY'}
          className={item.result !== 'READY' ? 'list-group-item list-group-item-danger' : 'list-group-item'}>
          第 {item.position} 项　{items[i]!.deviceCode} · {items[i]!.name}
          <p>{item.result === 'READY' ? '可导出' : item.message || '不可导出'}</p>
        </li>)}</ul>}
        <p className={expired ? 'alert alert-warning' : 'text-secondary'}>{expired ? '预览已失效，请重新预检。' : '请于北京时间 ' + time(preview.expiresAt) + ' 前确认。'}</p>
      </>}
      {!task.unknown && <FormActions>
        <Button variant="outline" disabled={task.pending} onClick={close}>返回修改</Button>
        {!data || expired || task.error ? <Button disabled={task.pending} onClick={inspect}>预检导出</Button>
          : <Button disabled={task.pending || !data.eligibleCount} onClick={start}>
            {ids && selected.length !== ids.length ? '仅提交可导出的 ' + selected.length + ' 台' : '确认导出 ' + data.eligibleCount + ' 台'}
          </Button>}
      </FormActions>}
    </>}
  </Sheet>
}
