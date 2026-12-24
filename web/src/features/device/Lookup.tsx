import { useState } from 'react'
import { api, usePrivateSession } from '@/app/session'
import { Button } from '@/components/ui'
import { idPattern } from '@/lib/client'
import type { BatchResult, ExportJob, Receipt } from '@/gen/device/v1/shared_pb'
import { deviceRoutes as routes } from './api'
import { grants, operationTypes, useWorkspace, type Check } from './model'
import { ChangeRows } from './acquisition/Review'
import type { AcquisitionRow } from '@/gen/device/v1/acquisition_pb'
import { firstPage, Pager } from './shared'
import { Job } from './Export'
import { Results } from './Results'
import { Codes, Sheet, useTask } from './shared'

type Reply = { rows?: AcquisitionRow[]; total?: bigint; receipt?: Receipt; batch?: BatchResult; job?: ExportJob }
const codes = {
  standard: grants.standards, capability: grants.models, acquisition: grants.acquisition,
  type: grants.types, model: grants.models, material: grants.models, binding: grants.read,
  item: grants.read, creation: grants.addGroup, group: grants.groups,
  member: grants.member, import: grants.import, export: grants.export,
}
const byBatch = (type: Check['type']) => type === 'member' || type === 'import'
function lookup(type: Check['type'], id: string, batchId: string, signal: AbortSignal, paging = firstPage): Promise<Reply> {
  switch (type) {
    case 'standard': return api(routes.getStandardOperation, { operationId: id }, signal)
    case 'capability': return api(routes.getCapabilityOperation, { operationId: id }, signal)
    case 'acquisition': return api(routes.getAcquisitionOperation, { operationId: id, ...paging }, signal)
    case 'type': return api(routes.getTypeOperation, { operationId: id }, signal)
    case 'model': return api(routes.getModelOperation, { operationId: id, batchId: batchId || undefined }, signal)
    case 'material': return api(routes.getMaterialOperation, { operationId: id }, signal)
    case 'binding': return api(routes.getBindingResult, { operationId: id, batchId }, signal)
    case 'item': return api(routes.getDeviceOperation, { operationId: id }, signal)
    case 'creation': return api(routes.getGroupCreation, { operationId: id }, signal)
    case 'group': return api(routes.getGroupOperation, { operationId: id }, signal)
    case 'member': return api(routes.getMembershipResult, { batchId: id }, signal)
    case 'import': return api(routes.getImportResult, { batchId: id }, signal)
    case 'export': return api(routes.getExportStatus, { operationId: id }, signal, true)
  }
}

export function Lookup({ initial }: { initial?: Check }) {
  const { permissions } = usePrivateSession()
  const { recent } = useWorkspace()
  const kinds = (Object.keys(operationTypes) as Check['type'][]).filter(k => permissions.includes(codes[k]))
  const task = useTask()
  const [type, choose] = useState(initial?.type ?? kinds[0]!)
  const [id, set] = useState(initial ? byBatch(initial.type) ? initial.batchId ?? '' : initial.id : '')
  const [batch, setBatch] = useState(initial?.batchId ?? '')
  const [result, update] = useState<Reply>()
  const [paging, page] = useState(firstPage)
  const check = (kind: Check['type'], value: string, batchId = batch, next = firstPage) => {
    if (!idPattern.test(value.trim()) || !kinds.includes(kind)) return
    page(next)
    choose(kind); setBatch(batchId); set(value); update(undefined)
    void task.run(async signal => update(await lookup(kind, value.trim(), batchId.trim(), signal, next)))
  }
  return <Sheet title="操作核对">
    <form className="d-flex flex-column gap-3" autoComplete="off" onSubmit={e => { e.preventDefault(); check(type, id) }}>
      <label className="d-block">
        <span className="form-label">操作类型</span>
        <select className="form-select" value={type} disabled={task.pending} onChange={e => {
          choose(e.target.value as Check['type']); set(''); setBatch(''); update(undefined)
        }}>
          {kinds.map(k => <option key={k} value={k}>{operationTypes[k]}</option>)}
        </select>
      </label>
      <label className="d-block">
        <span className="form-label">{byBatch(type) ? '批次编号' : '业务操作编号'}</span>
        <input className={id && !idPattern.test(id.trim()) ? 'form-control is-invalid' : 'form-control'} value={id} onChange={e => { set(e.target.value); update(undefined) }} disabled={task.pending}
          placeholder="请输入完整编号" aria-invalid={!!id && !idPattern.test(id.trim())} />
      </label>
      {(type === 'binding' || type === 'model') && <label className="d-block">
        <span className="form-label">批次编号{type === 'model' && '（批量操作填写）'}</span>
        <input className="form-control" value={batch} disabled={task.pending} onChange={e => { setBatch(e.target.value); update(undefined) }} />
      </label>}
      <Button type="submit" disabled={task.pending || ((type === 'binding' || (type === 'model' && !!batch)) && !idPattern.test(batch.trim())) || !idPattern.test(id.trim())}>查询办理结果</Button>
    </form>
    {task.feedback}
    {!!task.error && <p className="alert alert-warning">结果待核对。请保留编号，勿重复提交。</p>}
    {result?.receipt && <Codes receipt={result.receipt} />}
    {result?.rows && <ChangeRows rows={result.rows} />}
    {type === 'acquisition' && result?.total !== undefined && <Pager {...paging} total={result.total}
      change={patch => check(type, id, batch, { ...paging, ...patch })} />}
    {result?.batch && <Results initial={result.batch} />}
    {result?.job && <Job initial={result.job} />}
    {!result && !!recent.length && <section>
      <h3>本次登录最近操作</h3>
      <ul className="list-group list-group-flush">{recent.filter(r => kinds.includes(r.type)).map(r => {
        const value = byBatch(r.type) ? r.batchId! : r.id
        return <li className="list-group-item" key={r.id}>
          <Button variant="link" disabled={task.pending} onClick={() => check(r.type, value, r.batchId ?? '')}>{operationTypes[r.type]} · {value}</Button>
        </li>
      })}</ul>
    </section>}
  </Sheet>
}
