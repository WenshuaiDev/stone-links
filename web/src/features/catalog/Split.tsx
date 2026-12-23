import { useState } from 'react'
import { api } from '@/app/session'
import { FormActions } from '@/components/layout'
import { Button } from '@/components/ui'
import { collect } from '@/features/access/Shared'
import { deviceRoutes as routes } from '@/features/device/api'
import { useWorkspace } from '@/features/device/model'
import { firstPage, Pager, refreshRecords, useTask } from '@/features/device/shared'
import type { CatalogPreview, DeviceModel, DeviceType, SplitDeviceTypeResponse } from '@/gen/device/v1/catalog_pb'
import { CatalogSheet, Done, modelRef, path, Review, statuses, typeRef } from './Shared'

const child = () => ({ childKey: crypto.randomUUID(), name: '', description: '', sortOrder: '1000' })
type Child = ReturnType<typeof child>
type Choices = Record<string, string>

function Assignment({ rows, children, choices, change }: {
  rows: DeviceModel[]; children: Child[]; choices: Choices; change(next: Choices): void
}) {
  const [query, search] = useState('')
  const [missing, filter] = useState(false)
  const [selected, select] = useState<string[]>([])
  const [paging, page] = useState(firstPage)
  const matches = rows.filter(x => (!missing || !choices[x.modelId]) &&
    [x.code, x.name, x.manufacturer, x.vendorModel, x.hardwareVersion].some(s => s.toLowerCase().includes(query.trim().toLowerCase())))
  const offset = (paging.page - 1) * paging.pageSize
  const visible = matches.slice(offset, offset + paging.pageSize)
  const pick = (ids: string[], checked: boolean) =>
    select(checked ? [...new Set([...selected, ...ids])] : selected.filter(i => !ids.includes(i)))
  const options = children.map(c => <option key={c.childKey} value={c.childKey}>{c.name}</option>)
  return <>
    <div className="catalog-pair">
      <label className="d-block">
        <span className="form-label">搜索型号</span>
        <input className="form-control" type="search" value={query} onChange={e => { search(e.target.value); page(firstPage) }} />
      </label>
      <label className="form-check mb-0">
        <input className="form-check-input" type="checkbox" checked={missing} onChange={e => { filter(e.target.checked); page(firstPage) }} />
        <span className="form-check-label">仅未分配</span>
      </label>
    </div>
    <div className="catalog-pair">
      <label className="form-check mb-0">
        <input className="form-check-input" type="checkbox" checked={!!visible.length && visible.every(x => selected.includes(x.modelId))}
          disabled={!visible.length} onChange={e => pick(visible.map(x => x.modelId), e.target.checked)} />
        <span className="form-check-label">全选本页</span>
      </label>
      <label className="d-block">
        <span className="form-label">批量指定（{selected.length}）</span>
        <select className="form-select" value="" disabled={!selected.length} onChange={e => {
          change({ ...choices, ...Object.fromEntries(selected.map(id => [id, e.target.value])) })
          select([])
        }}><option value="">选择目标子节点</option>{options}</select>
      </label>
    </div>
    <ul className="list-group list-group-flush device-rows catalog-scroll">{visible.map(x => <li className="list-group-item" key={x.modelId}>
      <label className="form-check mb-0">
        <input className="form-check-input" type="checkbox" checked={selected.includes(x.modelId)}
          onChange={e => pick([x.modelId], e.target.checked)} />
        <span className="form-check-label">{x.code} · {x.name} · {statuses[x.status]}</span>
      </label>
      <p>{[x.manufacturer, x.vendorModel, x.hardwareVersion].filter(Boolean).join(' · ')}</p>
      <label className="d-block">
        <span className="form-label">分配到</span>
        <select className="form-select" value={choices[x.modelId] || ''} onChange={e => change({ ...choices, [x.modelId]: e.target.value })}>
          <option value="">未分配</option>{options}</select>
      </label>
    </li>)}</ul>
    <Pager {...paging} total={BigInt(matches.length)} change={patch => page({ ...paging, ...patch })} />
  </>
}

export function Split({ row, saved, close }: { row: DeviceType; saved(id?: string): void; close(): void }) {
  const task = useTask()
  const { record } = useWorkspace()
  const [children, set] = useState<Child[]>(() => [child()])
  const [reason, explain] = useState('')
  const [assigning, assign] = useState(false)
  const [models, list] = useState<DeviceModel[]>([])
  const [choices, change] = useState<Choices>({})
  const [preview, show] = useState<CatalogPreview>()
  const [result, finish] = useState<SplitDeviceTypeResponse>()
  const [message, warn] = useState('')
  const blocked = task.pending || !!task.unknown
  const count = models.filter(x => !choices[x.modelId]).length
  const edit = (c: Child, patch: Partial<Child>) => set(children.map(item => item === c ? { ...item, ...patch } : item))
  const load = () => {
    warn('')
    const names = children.map(c => c.name.trim().replace(/[a-z]/g, x => x.toUpperCase()))
    if (names.some(name => !name) || new Set(names).size !== names.length) {
      warn('子类型名称不能为空或重复。')
      return
    }
    void task.run(async signal => {
      const rows = await collect(page => api(routes.listDeviceModels, { typeId: row.typeId, includeDescendants: false, page, pageSize: 100 }, signal))
      if (!rows.length || new Set(rows.map(r => r.modelId)).size !== rows.length) {
        warn('型号集合已变化，请刷新后重试。')
        return
      }
      list(rows)
      const previous = new Map(models.map(m => [m.modelId, m.catalogStamp]))
      const current = new Map(rows.map(m => [m.modelId, m.catalogStamp]))
      const destinations = new Set<string>(children.map(c => c.childKey))
      change(Object.fromEntries(Object.entries(choices).filter(([id, key]) =>
        destinations.has(key) && current.has(id) && previous.get(id) === current.get(id))))
      assign(true)
    })
  }
  const check = () => {
    const operationId = crypto.randomUUID()
    warn('')
    void task.run(async signal => {
      const draft = await api(routes.beginTypeSplit, {
        target: typeRef(row), reason, operationId,
        children: children.map(c => ({ childKey: c.childKey, input: {
          name: c.name.trim(), description: c.description.trim() || undefined, sortOrder: Number(c.sortOrder),
        } })),
      }, signal)
      if (draft.modelCount !== BigInt(models.length)) {
        warn('型号数量已变化，请返回子节点步骤并重新载入。')
        return
      }
      const draftId = draft.draftId
      const totalParts = Math.ceil(models.length / 200)
      for (let part = 1; part <= totalParts; part++) {
        const assignments = models.slice((part - 1) * 200, part * 200).map(m => ({ childKey: choices[m.modelId], model: modelRef(m) }))
        const id = crypto.randomUUID()
        record({ type: 'type', id })
        await api(routes.putTypeSplitPart, { operationId: id, draftId, assignments, part }, signal)
      }
      show((await api(routes.previewTypeSplit, { draftId, totalParts }, signal)).preview)
    }, { type: 'type', id: operationId })
  }
  const submit = () => {
    const operationId = crypto.randomUUID()
    void task.run(async signal => {
      finish(await api(routes.splitDeviceType, { operationId, previewToken: preview!.previewToken }, signal))
      refreshRecords()
    }, { type: 'type', id: operationId })
  }
  const done = () => saved(row.typeId)
  const stage = result ? 3 : preview ? 2 : assigning ? 1 : 0
  return <CatalogSheet title="细分类型" close={result ? done : close} busy={task.pending} dirty={!result && (!!reason || children.some(c => !!c.name))}>
    <p>{path(row.pathNames)} · 版本 {String(row.version)}</p>
    <ol className="steps steps-counter" aria-label="细分进度">
      {['新建子节点', '分配型号', '核对方案', '细分结果'].map((label, i) =>
        <li key={label} className={i === stage ? 'step-item active' : 'step-item'} aria-current={i === stage ? 'step' : undefined}>{label}</li>)}
    </ol>
    {task.feedback}
    {message && <p role="alert" className="alert alert-danger">{message}</p>}
    {result ? <Done receipt={result.receipt!} close={done}>
      <ul className="list-group list-group-flush device-rows">{result.children.map(x => <li className="list-group-item" key={x.typeId}>
        <strong>{children.find(c => c.childKey === x.childKey)?.name}</strong>
        <p>接收 {models.filter(m => choices[m.modelId] === x.childKey).length} 个型号</p>
      </li>)}</ul>
    </Done> : preview ? <>
      {children.map(c => <p key={c.childKey}>{c.name}　接收 {preview.assignments.filter(a => a.childKey === c.childKey).length} 个型号</p>)}
      <Review value={preview} submit={submit} back={() => show(undefined)} blocked={blocked} />
    </> : assigning ? <>
      <p role="status">共 {models.length} 个型号，未分配 {count} 个</p>
      <Assignment rows={models} children={children} choices={choices} change={change} />
      <FormActions><Button disabled={blocked} variant="outline" onClick={() => { assign(false); warn('') }}>返回子节点</Button>
        <Button disabled={blocked || !!count} onClick={check}>预览细分</Button></FormActions>
    </> : <form className="d-flex flex-column gap-3" onSubmit={e => { e.preventDefault(); load() }}>
      {children.map((c, i) => <fieldset key={c.childKey} className="form-fieldset d-flex flex-column gap-2 mb-0">
        <legend className="form-label">子节点 {i + 1}</legend>
        <div className="catalog-pair">
          <label className="d-block">
            <span className="form-label required">子类型名称</span>
            <input className="form-control" required data-limit={64} pattern="[^/]+" value={c.name} onChange={e => edit(c, { name: e.target.value })} />
          </label>
          <label className="d-block">
            <span className="form-label required">排序号</span>
            <input className="form-control" required type="number" min={1} max={999999} value={c.sortOrder} onChange={e => edit(c, { sortOrder: e.target.value })} />
          </label>
        </div>
        <label className="d-block">
          <span className="form-label">说明</span>
          <input className="form-control" data-limit={500} value={c.description} onChange={e => edit(c, { description: e.target.value })} />
        </label>
        {children.length > 1 && <Button variant="link" onClick={() => set(children.filter(x => x !== c))}>移除子节点</Button>}
      </fieldset>)}
      <Button variant="outline" disabled={children.length >= 100} onClick={() => set([...children, child()])}>添加子节点</Button>
      <label className="d-block">
        <span className="form-label required">细分事由</span>
        <input className="form-control" required data-limit={256} value={reason} onChange={e => explain(e.target.value)} />
      </label>
      <FormActions><Button type="submit" disabled={blocked}>分配型号</Button></FormActions>
    </form>}
  </CatalogSheet>
}
