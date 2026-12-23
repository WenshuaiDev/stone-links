import { useId, useState } from 'react'
import { api } from '@/app/session'
import { Button } from '@/components/ui'
import { FormActions } from '@/components/layout'
import { Empty, SelectionBar } from '@/components/list'
import type { BatchPreview, GroupLabel, GroupRow } from '@/gen/device/v1/shared_pb'
import { deviceRoutes as routes } from './api'
import { actions, grants, target, validate, type BatchAction, type Picked } from './model'
import { firstPage, Pager, Result, Sheet, time, useExpiry, useRead, useTask } from './shared'
import { Items, outcomes, Progress, Results, useProgress } from './Results'
import { encode, fileError, saveWorkbook } from './workbook'

function Options({ joining, group, choose, fixed, items, select }: {
  joining: boolean; group?: GroupLabel | GroupRow; choose(group?: GroupLabel): void; fixed: boolean; items: Picked[]; select(rows: Picked[]): void
}) {
  const [keyword, search] = useState('')
  const [paging, set] = useState(firstPage)
  const error = validate(keyword, 64)
  const query = useRead(routes.listMembershipOptions, {
    ...paging, groupId: fixed ? group?.groupId : undefined, joining, keyword: keyword.trim() || undefined,
  }, !error)
  return <>
    <label className="d-block">
      <span className="form-label">{fixed ? '搜索可维护设备' : '搜索可维护分组'}</span>
      <input className={error ? 'form-control is-invalid' : 'form-control'} type="search" autoComplete="off" value={keyword} aria-invalid={!!error}
        onChange={e => { search(e.target.value); set(firstPage) }} />
    </label>
    {group && <p>目标组　<strong>{group.name}</strong></p>}
    {fixed && <SelectionBar count={items.length} pageCount={query.data?.devices.filter(d => items.some(r => r.deviceId === d.deviceId)).length ?? 0}
      limit={200} onClear={() => select([])} selected={items.map(item => item.deviceCode).join('、')} />}
    {error ? <p className="alert alert-warning">{error}</p> : <Result query={query}>{data => <>
      {!data.total && <Empty noun={fixed ? '可维护设备' : '可维护分组'} total={0n} filtered={!!keyword} />}
      <div className="list-group list-group-selectable list-group-sm device-scroll">
        {fixed ? data.devices.map(d => {
          const on = items.some(item => item.deviceId === d.deviceId)
          return <label key={d.deviceId} className="list-group-item list-group-item-action d-flex gap-2">
            <input className="form-check-input list-group-selectable-check flex-shrink-0" type="checkbox" checked={on} disabled={!on && items.length >= 200}
              onChange={() => select(on ? items.filter(x => x.deviceId !== d.deviceId) : [...items, d])} />
            <span className="form-check-label">{d.deviceCode} · {d.name}</span>
          </label>
        }) : data.groups.map(g => <label key={g.groupId} className="list-group-item list-group-item-action d-flex gap-2">
          <input className="form-check-input list-group-selectable-check flex-shrink-0" type="radio" name="membersGroup" checked={g.groupId === group?.groupId} onChange={() => choose(g)} />
          <span className="form-check-label">{g.name}</span>
        </label>)}
      </div>
      <Pager {...paging} total={data.total} change={p => set({ ...paging, ...p })} />
    </>}</Result>}
  </>
}

function Upload({ file, choose }: { file?: File; choose(file?: File): void }) {
  const task = useTask()
  const errorId = useId()
  const error = file && fileError(file)
  return <>
    <Button variant="outline" disabled={task.pending} onClick={() => task.run(async signal => {
      saveWorkbook((await api(routes.getImportTemplate, {}, signal)).workbook!)
    })}>下载导入模板</Button>
    {task.feedback}
    <p>在“设备”工作表填写设备名称和型号编码、厂商组合或完整类型路径，最多 1,000 条。编码和序列号使用文本格式。</p>
    <label className="d-block">
      <span className="form-label">选择工作簿（.xlsx，最多 2 MiB）</span>
      <input className={error ? 'form-control is-invalid' : 'form-control'} type="file" accept=".xlsx" aria-invalid={!!error} aria-describedby={error ? errorId : undefined}
        onChange={e => choose(e.target.files?.[0])} />
    </label>
    {error && <p role="alert" className="invalid-feedback d-block" id={errorId}>{error}</p>}
    <p className="alert alert-warning">未填写编码，且厂商和序列号不完整时，重复上传可能重复建档。</p>
  </>
}

function PreviewRows({ preview, importing, confirmed, select }: {
  preview: BatchPreview; importing: boolean; confirmed: number[]; select(rows: number[]): void
}) {
  const [params, set] = useState({ ...firstPage, problem: '' })
  const { problem, page, pageSize } = params
  const { counts, batchId } = preview
  const task = useTask()
  const local = !importing || (!problem && page === 1 && pageSize === 20)
  const query = useRead(routes.listImportRows, { page, pageSize, batchId, problem: problem || undefined }, !local)
  const filtered = problem ? preview.items.filter(i => i.result === problem) : preview.items
  const items = filtered.slice((page - 1) * pageSize, page * pageSize)
  const all = () => task.run(async signal => {
    const rows: number[] = []
    for (let n = 1; rows.length < counts!.duplicate; n++) {
      const data = await api(routes.listImportRows, { batchId, page: n, pageSize: 100, problem: 'DUPLICATE' }, signal)
      if (!data.items.length || data.items.some(item => item.result !== 'DUPLICATE' || !item.rowNumber)) throw new Error()
      rows.push(...data.items.map(i => i.rowNumber!))
    }
    select(rows)
  })
  return <>
    <label className="d-block">
      <span className="form-label">按预检结果筛选</span>
      <select className="form-select" aria-label="按预检结果筛选" value={problem} onChange={e => set({ ...params, problem: e.target.value, page: 1 })}>
        <option value="">全部</option>
        {(importing ? ['READY', 'DUPLICATE', 'FAILED'] : ['READY', 'SKIPPED', 'FAILED']).map(k => <option key={k} value={k}>{outcomes[k]}</option>)}
      </select>
    </label>
    {importing && !!counts?.duplicate && <>
      <p>疑似重复 {counts.duplicate} 行，已确认 {confirmed.length} 行。未确认的行将跳过。</p>
      <Button variant="outline" onClick={all} disabled={task.pending}>确认全部 {counts.duplicate} 行疑似项</Button>
      <Button variant="link" disabled={task.pending} onClick={() => select([])}>清空确认</Button>
      {task.feedback}
    </>}
    {local ? <>
      <Items rows={items} control={row => row.result === 'DUPLICATE' && <label className="form-check mb-0">
        <input className="form-check-input" type="checkbox" checked={confirmed.includes(row.rowNumber!)} disabled={task.pending}
          onChange={e => select(e.target.checked ? [...confirmed, row.rowNumber!] : confirmed.filter(n => n !== row.rowNumber))} />
        <span className="form-check-label">确认仍登记第 {row.rowNumber} 行</span>
      </label>} />
      <Pager {...params} total={BigInt(importing ? counts!.total : filtered.length)} change={patch => set({ ...params, ...patch })} />
    </> : <Result query={query}>{data => <>
      <Items rows={data.items} control={row => row.result === 'DUPLICATE' && <label className="form-check mb-0">
        <input className="form-check-input" type="checkbox" checked={confirmed.includes(row.rowNumber!)} disabled={task.pending}
          onChange={e => select(e.target.checked ? [...confirmed, row.rowNumber!] : confirmed.filter(n => n !== row.rowNumber))} />
        <span className="form-check-label">确认仍登记第 {row.rowNumber} 行</span>
      </label>} />
      <Pager {...params} total={data.total} change={patch => set({ ...params, ...patch })} />
    </>}</Result>}
  </>
}

export function Batch({ action, items: initial, group: fixed }: { action: BatchAction; items: Picked[]; group?: GroupRow }) {
  const importing = action === 'import'
  const member = action === 'join' || action === 'leave'
  const [items, select] = useState(initial)
  const [group, choose] = useState<GroupLabel | GroupRow | undefined>(fixed)
  const [reason, set] = useState('')
  const [file, upload] = useState<File>()
  const [preview, show] = useState<BatchPreview>()
  const [confirmed, mark] = useState<number[]>([])
  const [accept, consent] = useState(false)
  const [started, begin] = useState(false)
  const task = useTask()
  const progress = useProgress()
  const expired = useExpiry(preview?.expiresAt)
  const reasonId = useId()
  const invalid = validate(reason, 256, action === 'retire')
  const canInspect = importing ? !fileError(file) : !!items.length && !invalid && (!member || !!group)
  const inspect = () => task.run(async signal => {
    if (!canInspect) return
    const input = { items: items.map(target) }
    let response
    switch (action) {
      case 'enable': response = await api(routes.previewEnable, input, signal); break
      case 'disable': response = await api(routes.previewDisable, { ...input, reason: reason.trim() || undefined }, signal); break
      case 'retire': response = await api(routes.previewRetire, { ...input, reason: reason.trim() }, signal); break
      case 'delete': response = await api(routes.previewDelete, input, signal); break
      case 'import': response = await api(routes.previewImport, await encode(file!), signal); break
      default: response = await api(routes.previewMembership, { ...input, groupId: group!.groupId, joining: action === 'join' }, signal)
    }
    consent(false); mark([]); show(response.preview)
    upload(undefined)
  })
  const submit = () => {
    if (!preview || expired || started || !accept) return
    const { previewToken, batchId } = preview
    begin(true)
    const code = member ? grants.member : grants[action]
    progress.execute(code, { operationId: crypto.randomUUID(), batchId, previewToken,
      confirmedRowNumbers: importing ? confirmed : undefined })
  }
  const counts = preview?.counts
  return <Sheet title={actions[action] + (member || importing ? '' : '设备')}
    hint={importing ? '导入后需单独加入分组。' : items.length > 1 ? '单台失败不影响其他设备。' : undefined}
    busy={task.pending || progress.pending}>
    {task.feedback}{progress.feedback}
    {progress.pending ? <Progress task={progress} /> :
      progress.batch && !progress.error ? <Results initial={progress.batch} action={action} /> :
      started ? <>
        <p>批次编号　{preview!.batchId}</p>
        {progress.batch && <p className="alert alert-warning">上段已确认成功 {progress.batch.counts!.success} 项。请先核对最新进度再继续办理。</p>}
      </> :
      preview && counts ? <>
        <h2>核对{actions[action]}清单</h2>
        <p>{preview.summary}</p>
        {action === 'disable' && !!reason && <p>停用说明　{reason}</p>}
        {preview.warnings.map(w => <p className="alert alert-warning" key={w}>{w}</p>)}
        <p>共 {counts.total} 项 · 可办理 {counts.ready} · 需确认 {counts.duplicate} · 跳过 {counts.skipped} · 失败 {counts.failed}</p>
        <p className="text-secondary">批次编号　{preview.batchId}</p>
        <PreviewRows importing={importing} preview={preview} confirmed={confirmed} select={rows => { consent(false); mark(rows) }} />
        <p className={expired ? 'alert alert-warning' : 'text-secondary'}>{expired ? '预览已过期，请重新预检' : '请于北京时间 ' + time(preview.expiresAt) + ' 前确认'}</p>
        <label className="form-check mb-0">
          <input className="form-check-input" type="checkbox" checked={accept} onChange={e => consent(e.target.checked)} />
          <span className="form-check-label">{action === 'retire' ? '确认退役不可恢复且永久占用编码' : '已核对清单及影响'}</span>
        </label>
        <FormActions>
          <Button variant="outline" onClick={() => show(undefined)}>返回修改</Button>
          <Button variant={action === 'retire' || action === 'delete' ? 'destructive' : 'default'}
            disabled={!accept || expired || started} onClick={submit}>确认{actions[action]}</Button>
        </FormActions>
      </> : <>
        {importing ? <Upload file={file} choose={upload} /> : <>
          {!!items.length && <><p>已选择 {items.length} 台</p>
            <ul className="list-group list-group-sm device-scroll">{items.map(d => <li className="list-group-item" key={d.deviceId}>{d.deviceCode} · {d.name}</li>)}</ul></>}
          {member && <Options group={group} joining={action === 'join'} fixed={!!fixed} choose={choose} items={items} select={select} />}
          {(action === 'disable' || action === 'retire') && <>
            <label className="d-block">
              <span className="form-label">{action === 'retire' ? '退役原因（必填）' : '停用说明（选填）'}</span>
              <input className={invalid ? 'form-control is-invalid' : 'form-control'} autoComplete="off" required={action === 'retire'} value={reason} aria-invalid={!!invalid}
                aria-describedby={reasonId} onChange={e => set(e.target.value)} placeholder="最多 256 字" />
            </label>
            <p className={invalid ? 'invalid-feedback d-block' : 'form-hint'} id={reasonId}>{invalid || '请勿填写凭证和联系方式。'}</p>
          </>}
        </>}
        <FormActions><Button disabled={!canInspect || task.pending} onClick={inspect}>{task.pending ? '预检中…' : '预检' + actions[action]}</Button></FormActions>
      </>}
  </Sheet>
}
