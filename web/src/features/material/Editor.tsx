import { useEffect, useRef, useState } from 'react'
import { api } from '@/app/session'
import { FormActions } from '@/components/layout'
import { AccordionItem, Button, Panel, ProgressBar } from '@/components/ui'
import { Problem } from '@/components/Feedback'
import { deviceRoutes as routes, reasons } from '@/features/device/api'
import { Codes, refreshRecords, time, useExpiry, useTask } from '@/features/device/shared'
import { MaterialCategory as C, type MaterialRow, type MaterialUpload, type PreviewMaterialChangeRequest } from '@/gen/device/v1/material_pb'
import type { Preview, Receipt } from '@/gen/device/v1/shared_pb'
import { ApiFailure, idPattern } from '@/lib/client'
import { bytes, checkFile, materialTarget, type Model, upload } from './files'

export const categories: Record<number, string> = {
  [C.IMAGE]: '型号图片', [C.MANUAL]: '产品说明书', [C.SPECIFICATION]: '技术规格书',
  [C.INSTALLATION]: '安装手册', [C.WIRING]: '接线说明', [C.PROTOCOL]: '通信协议',
  [C.SOFTWARE]: '配套软件', [C.OTHER]: '其他资料',
}
export const changeLabels: Record<string, string> = {
  title: '标题', versionLabel: '版本标签', note: '说明', category: '类别', content: '资料内容',
  revisions: '版本记录', cover: '封面',
}
function difference(field: string, value: string) {
  return field === 'category' ? categories[C[value as keyof typeof C]] ?? value : value
}
const statuses: Record<string, string> = {
  RECEIVING: '接收中', CHECKING: '校验与转换中', READY: '可发布', PUBLISHED: '已发布',
  FAILED: '校验失败', CANCELLED: '已取消', EXPIRED: '已过期',
}
type UploadProps = {
  model: Model; row?: MaterialRow; picture: boolean; ready(uploadId: string): void
}
function Attachment({ model, row, picture, ready }: UploadProps) {
  const [file, choose] = useState<File>()
  const [taskId, setId] = useState('')
  const [task, setTask] = useState<MaterialUpload>()
  const [received, progress] = useState(0)
  const [running, busy] = useState(false)
  const [error, fail] = useState<unknown>()
  const operation = useRef<AbortController | undefined>(undefined)
  const fileIssue = file && checkFile(file, picture)
  const expired = useExpiry(task?.expiresAt)
  const active = !!task && ['RECEIVING', 'CHECKING', 'READY'].includes(task.state) && !expired
  useEffect(() => () => operation.current?.abort(), [])
  useEffect(() => {
    ready(task?.state === 'READY' && !expired ? task.uploadId : '')
  }, [task, expired, ready])
  function status(next: MaterialUpload) {
    if (next.modelId !== model.modelId || next.replacement?.revisionId !== row?.revisionId) throw new Error('TARGET_CHANGED')
    setTask(next); setId(next.uploadId); progress(Number(next.receivedBytes))
  }
  async function work(fn: (signal: AbortSignal) => Promise<void>) {
    if (operation.current) return
    const controller = new AbortController()
    operation.current = controller
    busy(true); fail(undefined)
    try { await fn(controller.signal) }
    catch (e) { if (!controller.signal.aborted) fail(e) }
    finally { if (operation.current === controller) { busy(false); operation.current = undefined } }
  }
  function inspect() {
    void work(async signal => {
      const next = await api(routes.getMaterialUpload, { uploadId: taskId.trim() }, signal, true)
      status(next.upload!)
    })
  }
  function recover(operationId: string) {
    void work(async signal => {
      const { receipt } = await api(routes.getMaterialOperation, { operationId }, signal, true)
      if (receipt?.outcome !== 'SUCCESS' || !receipt.targetId) throw new Error()
      const result = await api(routes.getMaterialUpload, { uploadId: receipt.targetId }, signal, true)
      status(result.upload!)
    })
  }
  useEffect(() => {
    if (running || task?.state !== 'CHECKING' || error || expired) return
    const timer = setTimeout(inspect, 900)
    return () => clearTimeout(timer)
  })
  function cancel() {
    operation.current?.abort()
    operation.current = undefined
    if (!task) { busy(false); return }
    void work(async signal => {
      const result = await api(routes.cancelMaterialUpload, { operationId: crypto.randomUUID(), uploadId: task.uploadId }, signal)
      if (result.receipt?.targetId !== task.uploadId) throw new Error()
      setTask({ ...task, state: 'CANCELLED' }); choose(undefined)
    })
  }
  const problem = error instanceof Error && error.message
  const uncertain = error instanceof ApiFailure && error.uncertain && error.operationId
  return <div className="card card-body gap-3">
    <p className="text-secondary">JPEG、PNG、WebP 最多 8 MiB。{!picture && 'PDF、DOCX、XLSX 最多 20 MiB。Office 文件仅支持下载。'}</p>
    {(!task || task.state === 'RECEIVING') && <label className="d-block">
      <span className="form-label">选择文件</span>
      <input className={fileIssue ? 'form-control is-invalid' : 'form-control'} type="file" disabled={running} aria-invalid={!!fileIssue}
        accept={picture ? '.jpg,.jpeg,.png,.webp' : '.jpg,.jpeg,.png,.webp,.pdf,.docx,.xlsx'}
        onChange={e => choose(e.target.files?.[0])} />
    </label>}
    {fileIssue && <p role="alert" className="invalid-feedback d-block">{fileIssue}</p>}
    {task && <>
      <p role="status">{expired && ['RECEIVING', 'CHECKING', 'READY'].includes(task.state) ? '已过期' : statuses[task.state]} · {task.fileName} · {bytes(task.size)}</p>
      <ProgressBar label="资料上传进度" value={received} max={Number(task.size)} />
      <p>上传任务号　<code>{task.uploadId}</code></p>
      <p className="text-secondary">暂存至北京时间 {time(task.expiresAt)}，本次登录可凭任务号继续上传。</p>
      {task.reasonCode && <p role="alert" className="alert alert-danger">{reasons[task.reasonCode] ?? '请重新准备文件。'}</p>}
    </>}
    {problem === 'FILE_CHANGED' || problem === 'TARGET_CHANGED'
      ? <p className="alert alert-danger" role="alert">文件、目标修订或上传状态不符，请核对任务后重新选择。</p>
      : <Problem error={error}>{uncertain && !task &&
        <Button variant="link" disabled={running} onClick={() => recover(uncertain)}>核对上传申请结果</Button>}
      </Problem>}
    <div className="btn-list align-items-center">
      {(!task || task.state === 'RECEIVING') && <Button variant="outline" disabled={!file || !!fileIssue || running || !!taskId && !task}
        onClick={() => file && work(signal => upload(model, row, file, taskId, signal, status, progress))}>
        {task ? '核对并继续上传' : '上传并校验'}
      </Button>}
      {active && <Button variant="ghost" onClick={cancel}>取消上传</Button>}
      {!!task && !running && <Button variant="ghost" onClick={inspect}>核对任务</Button>}
      {!!task && !active && <Button variant="outline" onClick={() => { setTask(undefined); setId(''); choose(undefined) }}>选择新文件</Button>}
    </div>
    {!task && <AccordionItem title="恢复本次登录的上传">
      <label className="d-block">
        <span className="form-label">上传任务号</span>
        <input className="form-control" value={taskId} autoComplete="off" onChange={e => setId(e.target.value)} disabled={running} />
      </label>
      <Button variant="outline" disabled={running || !idPattern.test(taskId.trim())} onClick={inspect}>核对已上传内容</Button>
    </AccordionItem>}
  </div>
}

type EditorProps = { model: Model; row?: MaterialRow; remove?: boolean; close(): void }
export function Editor({ model, row, remove, close }: EditorProps) {
  const [metadata, set] = useState({
    title: row?.metadata?.title ?? '', category: row?.metadata?.category ?? C.MANUAL,
    versionLabel: row?.metadata?.versionLabel ?? '', note: row?.metadata?.note ?? '',
  })
  const [description, explain] = useState('')
  const [mode, choose] = useState(row ? 'keepContent' : 'uploadId')
  const [external, address] = useState('')
  const [uploadId, ready] = useState('')
  const [preview, show] = useState<Preview>()
  const [receipt, finish] = useState<Receipt>()
  const task = useTask()
  const expired = useExpiry(preview?.expiresAt)
  const file = mode === 'uploadId'
  const blocked = !remove && (metadata.category === C.IMAGE && (mode === 'externalUrl'
    || mode === 'keepContent' && !row?.mediaType.startsWith('image/'))
    || metadata.category === C.SOFTWARE && (file || mode === 'keepContent' && !row?.external))
  function inspect() {
    void task.run(async signal => {
      if (remove && row) {
        const result = await api(routes.previewMaterialDeletion, { modelId: model.modelId, target: materialTarget(row), reason: description.trim() }, signal)
        show(result.preview)
        return
      }
      const content: PreviewMaterialChangeRequest['content'] = file ? { case: 'uploadId', value: uploadId }
        : mode === 'externalUrl' ? { case: 'externalUrl', value: external.trim() } : { case: 'keepContent', value: true }
      const result = await api(routes.previewMaterialChange, { model, replacement: row && materialTarget(row), metadata, content,
        changeNote: description.trim() || undefined }, signal)
      show(result.preview)
    })
  }
  function commit() {
    if (!preview || expired) return
    const operationId = crypto.randomUUID()
    const request = { operationId, previewToken: preview.previewToken, summary: preview.summary }
    void task.run(async signal => {
      const { receipt } = remove ? await api(routes.deleteModelMaterial, request, signal)
        : await api(routes.saveModelMaterial, request, signal)
      if (!receipt || receipt.outcome !== 'SUCCESS' || row && receipt.targetId !== row.assetId) throw new Error()
      finish(receipt); refreshRecords()
    }, { type: 'material', id: operationId })
  }
  const disabled = task.pending || !!task.unknown
  const title = remove ? '删除整份资料' : row ? '编辑与替换资料' : '新增技术资料'
  return <Panel title={title} drawer description={row ? row.metadata!.title + ' · 当前修订 ' + row.revisionNo : '同标题的新上传会创建独立条目。'} busy={task.pending} onClose={close}>
    <div className="device-sheet d-flex flex-column gap-3">
      {task.feedback}
      {receipt ? <>
        <p role="status" className="alert alert-success">{remove ? '资料已删除。旧版也已停止交付。' : '新修订已发布。'}</p>
        <Codes receipt={receipt} /><Button onClick={close}>返回资料列表</Button>
      </> : <>
        <form className={preview ? 'd-none' : 'd-flex flex-column gap-3'} hidden={!!preview} autoComplete="off" onSubmit={e => { e.preventDefault(); inspect() }}>
          {!remove && <>
            <label className="d-block">
              <span className="form-label">类别</span>
              <select className="form-select" value={metadata.category} onChange={e => set({ ...metadata, category: Number(e.target.value) as C })}>
                {Object.entries(categories).map(([id, label]) => <option key={id} value={id}>{label}</option>)}
              </select>
            </label>
            <label className="d-block">
              <span className="form-label required">资料标题</span>
              <input className="form-control" required value={metadata.title} maxLength={150} onChange={e => set({ ...metadata, title: e.target.value })} />
            </label>
            <label className="d-block">
              <span className="form-label">版本标签</span>
              <input className="form-control" value={metadata.versionLabel} maxLength={64} onChange={e => set({ ...metadata, versionLabel: e.target.value })} />
            </label>
            <label className="d-block">
              <span className="form-label">说明</span>
              <input className="form-control" value={metadata.note} maxLength={500} onChange={e => set({ ...metadata, note: e.target.value })} />
            </label>
            <label className="d-block">
              <span className="form-label">资料来源</span>
              <select className="form-select" value={mode} onChange={e => { choose(e.target.value); ready('') }}>
                {row && <option value="keepContent">保留原内容{row.maskedHost && ' · ' + row.maskedHost}</option>}
                <option value="uploadId">本地文件</option><option value="externalUrl">外部链接</option>
              </select>
            </label>
            {blocked && <p role="alert" className="alert alert-danger">型号图片须上传本地图片，配套软件只可登记外部链接。</p>}
            {file && !blocked && <Attachment model={model} row={row} picture={metadata.category === C.IMAGE} ready={ready} />}
            {mode === 'externalUrl' && !blocked && <label className="d-block">
              <span className="form-label required">公开 HTTPS 地址</span>
              <input className="form-control" type="url" required pattern="https://.+" maxLength={2048} value={external} onChange={e => address(e.target.value)} />
              <span className="form-hint">使用长期公开地址，不可包含账号、临时签名或令牌。</span>
            </label>}
          </>}
          {row && <label className="d-block">
            <span className="form-label required">{remove ? '删除事由' : '变更说明'}</span>
            <input className="form-control" required value={description}
              maxLength={remove ? 256 : 500} onChange={e => explain(e.target.value)} />
          </label>}
          <FormActions><Button variant="outline" onClick={close}>取消</Button>
            <Button type="submit" disabled={disabled || blocked || !remove && file && !uploadId}>{remove ? '核对删除影响' : '预览变更'}</Button>
          </FormActions>
        </form>
        {preview && <>
          <h3>确认变更</h3>
          <ul className="list-group list-group-flush device-rows">{preview.changes.map(change => <li className="list-group-item" key={change.field}>
            <strong>{changeLabels[change.field] ?? change.field}</strong>
            {change.before && difference(change.field, change.before) + ' → '}{difference(change.field, change.after) || '清空'}
          </li>)}</ul>
          {preview.warnings.map(w => <p key={w} className="alert alert-warning">{w}</p>)}
          {expired && <p role="alert" className="alert alert-danger">预览已过期，请返回重新核对。</p>}
          <FormActions>
            <Button variant="outline" disabled={disabled} onClick={() => show(undefined)}>返回修改</Button>
            <Button variant={remove ? 'destructive' : 'default'} disabled={disabled || expired} onClick={commit}>
              {remove ? '确认删除整份资料' : '确认发布'}
            </Button>
          </FormActions>
        </>}
      </>}
    </div>
  </Panel>
}
