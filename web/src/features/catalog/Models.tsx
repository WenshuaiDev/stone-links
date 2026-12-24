import { useState } from 'react'
import { IconPlus } from '@tabler/icons-react'
import { useCan, useListDraft, usePrivateSession } from '@/app/session'
import { Button, Panel, StateTag } from '@/components/ui'
import { FormActions, Refresh } from '@/components/layout'
import { DataList, Empty, FilterBar, RecordActions, SelectionBar } from '@/components/list'
import { useFilters } from '@/features/access/Shared'
import { deviceRoutes as routes } from '@/features/device/api'
import { Details, fallback, firstPage, Pager, Result, time, useRead, type DeviceHeader } from '@/features/device/shared'
import { Capability } from '@/features/device/acquisition/Capability'
import { Materials } from '@/features/material/Materials'
import { ModelStatus, type DeviceModel } from '@/gen/device/v1/catalog_pb'
import { CatalogSheet, History, modelRef, names, path, statuses, Totals, TypeSelect, type Navigate } from './Shared'
import { ModelEditor, forms, type EditAction } from './ModelEditor'
import { ModelBatch, batchActions, batchLabels, type BatchAction } from './ModelBatch'

const initial = { keyword: '', pathQuery: '', manufacturer: '', available: '', missing: '', status: '', typeId: '', typePath: '', includeDescendants: true }
type Filter = typeof initial
type Editor = { kind: 'edit'; action: EditAction; row?: DeviceModel } | { kind: 'batch'; action: BatchAction; rows: DeviceModel[] }
const missing = ['manufacturer', 'vendorModel', 'type', 'description', 'specification', 'IMAGE', 'MANUAL', 'SPECIFICATION', 'INSTALLATION', 'WIRING', 'PROTOCOL', 'SOFTWARE', 'OTHER']
const required = ['name', 'code', 'manufacturer', 'vendorModel', 'type']
const listed = (keys: string[]) => keys.map(k => names[k] ?? k).join('、')

function Filters({ applied, apply }: { applied: Filter; apply(f: Filter): void }) {
  const [f, update] = useState(applied)
  const canSelect = useCan('device.type.read')
  const select = (filter: Filter) => { update(filter); apply(filter) }
  const tags = [
    ['keyword', '关键词', applied.keyword], ['pathQuery', '路径', applied.pathQuery], ['manufacturer', '厂商', applied.manufacturer],
    ['available', '实际可用', applied.available ? applied.available === 'yes' ? '可用' : '不可用' : ''],
    ['status', '状态', applied.status && statuses[Number(applied.status) as ModelStatus]],
    ['missing', '缺少', names[applied.missing]], ['typeId', applied.includeDescendants ? '类型含下级' : '仅本级', applied.typePath],
  ] as const
  return <FilterBar deferExtra onApply={() => apply(f)} onReset={() => select(initial)} pending={JSON.stringify(f) !== JSON.stringify(applied)}
    search={<label>
      <span className="form-label">型号关键词</span>
      <input className="form-control" type="search" maxLength={100} placeholder="编码、名称、厂商型号、厂商、硬件版本"
        value={f.keyword} onChange={e => update({ ...f, keyword: e.target.value })} />
    </label>}
    active={tags.filter(([, , value]) => !!value).map(([key, title, value]) => ({ label: title + ' ' + value,
      clear: () => select({ ...applied, [key]: '', ...(key === 'typeId' && { typePath: '' }) }),
    }))}
    extra={<>
      <label>
        <span className="form-label">厂商</span>
        <input className="form-control" maxLength={128} value={f.manufacturer} onChange={e => update({ ...f, manufacturer: e.target.value })} />
      </label>
      <label>
        <span className="form-label">类型路径</span>
        <input className="form-control" placeholder="例如 传感器 / 温度" value={f.pathQuery} onChange={e => update({ ...f, pathQuery: e.target.value })} />
      </label>
      <label>
        <span className="form-label">缺少资料</span>
        <select className="form-select" value={f.missing} onChange={e => update({ ...f, missing: e.target.value })}>
          <option value="">不限</option>{missing.map(k => <option key={k} value={k}>{names[k]}</option>)}</select>
      </label>
      {canSelect && <div className="col-span-full">
        <TypeSelect title="按类型筛选" leaf={false} all selectedId={f.typeId} change={row => update({ ...f, typeId: row?.typeId ?? '', typePath: row ? path(row.pathNames) : '' })} />
        {f.typePath && <div className="btn-list align-items-center"><strong>{f.typePath}</strong>
          <label className="form-check mb-0">
            <input className="form-check-input" type="checkbox" checked={f.includeDescendants} onChange={e => update({ ...f, includeDescendants: e.target.checked })} />
            <span className="form-check-label">包含下级</span>
          </label>
          <Button variant="link" onClick={() => update({ ...f, typeId: '', typePath: '' })}>取消类型筛选</Button>
        </div>}
      </div>}
    </>}>
    <label>
      <span className="form-label">自身状态</span>
      <select className="form-select" value={f.status} onChange={e => update({ ...f, status: e.target.value })}>
        <option value="">全部状态</option>{[ModelStatus.PENDING, ModelStatus.ENABLED, ModelStatus.DISABLED].map(s =>
          <option key={s} value={s}>{statuses[s]}</option>)}</select>
    </label>
    <label>
      <span className="form-label">实际可用</span>
      <select className="form-select" value={f.available} onChange={e => update({ ...f, available: e.target.value })}>
        <option value="">不限</option><option value="yes">可用</option><option value="no">不可用</option></select>
    </label>
  </FilterBar>
}

function Availability({ row }: { row: DeviceModel }) {
  return <div className="d-flex flex-wrap gap-1 align-items-center">
    <StateTag tone={row.available ? 'green' : row.status === ModelStatus.PENDING ? 'amber' : 'gray'}>{statuses[row.status]}</StateTag>
    <span className={row.blockedBy ? 'text-danger' : 'text-secondary'}>{row.blockedBy ? '类型停用' : row.available ? '可用' : '不可新增使用'}</span>
  </div>
}

function Actions({ row, edit }: { row: DeviceModel; edit(next: Editor): void }) {
  return <div className="btn-list align-items-center">
    {(['update', 'correct', 'delete'] as const).map(action => row.allowedActions.includes('device.model.' + action) &&
      <Button key={action} size="sm" variant={action === 'delete' ? 'destructive' : 'outline'}
        onClick={() => edit({ kind: 'edit', row, action })}>{forms[action]}</Button>)}
    {batchActions.map(action => row.allowedActions.includes('device.model.' + action) &&
      <Button key={action} size="sm" variant="outline" onClick={() => edit({ kind: 'batch', rows: [row], action })}>{batchLabels[action]}型号</Button>)}
  </div>
}

function ModelDetail({ id, edit, close, onDevices }: Navigate & { id: string; edit(next: Editor): void; close(): void }) {
  const query = useRead(routes.getDeviceModel, { modelId: id })
  const [history, show] = useState(false)
  const [files, expand] = useState(false)
  const [capability, toggle] = useState(false)
  return <CatalogSheet title="型号详情" close={close}>
    <Result query={query}>{data => {
      const row = data.model!, c = row.completeness!
      const materials = row.allowedActions.some(x => x.startsWith('device.material.'))
      return <>
        <h2>{row.name} · {row.code}</h2>
        <Availability row={row} />
        <Actions row={row} edit={edit} />
        <h3>基本资料</h3>
        <Details rows={[
          ['类型路径', path(row.effectiveType!.pathNames)], ['厂商', row.manufacturer], ['厂商型号', row.vendorModel], ['硬件版本', row.hardwareVersion],
          ['编码状态', row.codeLocked ? '永久锁定' : '尚未使用'], ['首次使用', row.codeLocked ? time(row.firstUsedAt) : '尚未使用'],
          ['说明', row.descriptionLines.join('\n')], ['技术规格', row.specificationLines.join('\n')], ['最后更新', time(row.updatedAt)],
        ]} />
        <h3>完整性</h3>
        <p>{required.map(key => names[key] + (c.requiredMissing.includes(key) ? '缺失' : '已具备')).join(' · ')}</p>
        <p>可选缺项　{listed(c.optionalMissing) || '无'}</p>
        <p>已有当前版　{listed(c.materialCategories) || '无'}</p>
        {c.requiredMissing.some(key => key === 'manufacturer' || key === 'vendorModel') && !row.allowedActions.includes('device.model.correct') &&
          <p className="text-secondary">请联系型号资料维护人员补齐身份资料。</p>}
        {data.devices && <Totals title="关联设备" counts={data.devices} show={() => onDevices({ modelIds: [id] })} />}
        <Button variant="outline" aria-expanded={capability} onClick={() => toggle(!capability)}>采集能力</Button>
        {capability && <Capability row={row} />}
        {materials && <>
          <Button variant="outline" aria-expanded={files} onClick={() => expand(!files)}>公共技术资料</Button>
          {files && <Materials modelId={id} target={modelRef(row)} actions={row.allowedActions} />}
        </>}
        {row.allowedActions.includes('device.model.history') && <>
          <Button variant="outline" aria-expanded={history} onClick={() => show(!history)}>型号历史</Button>
          {history && <History model id={id} />}
        </>}
      </>
    }}</Result>
  </CatalogSheet>
}

export function Models({ onDevices, renderHeader }: Navigate & DeviceHeader) {
  const { epoch, revision, permissions } = usePrivateSession()
  const [applied, set] = useFilters('device.models.' + epoch, { ...firstPage, filter: initial })
  const [selected, select] = useListDraft<DeviceModel[]>('catalog.selection', [])
  const [next, ask] = useState<Filter>()
  const [detail, view] = useState<string>()
  const [editor, edit] = useState<Editor>()
  const { page, pageSize, filter: f } = applied
  const query = useRead(routes.listDeviceModels, {
    keyword: f.keyword.trim() || undefined, pathQuery: f.pathQuery.trim() || undefined, manufacturer: f.manufacturer.trim() || undefined,
    typeId: f.typeId || undefined, includeDescendants: f.typeId ? f.includeDescendants : undefined,
    status: f.status ? Number(f.status) as ModelStatus : undefined, available: f.available ? f.available === 'yes' : undefined,
    missing: f.missing || undefined, page, pageSize,
  })
  const actions = batchActions.filter(key => permissions.includes('device.model.' + key))
  const toggle = (rows: DeviceModel[], state: boolean) => {
    const keys = new Set(rows.map(d => d.modelId))
    const rest = selected.filter(d => !keys.has(d.modelId))
    select(state ? [...rest, ...rows] : rest)
  }
  const chosen = (row: DeviceModel) => selected.some(x => x.modelId === row.modelId)
  const items = query.data?.items ?? []
  const pageCount = items.filter(chosen).length
  const all = !!items.length && pageCount === items.length
  const apply = (filter: Filter) => { set({ filter }); select([]); ask(undefined) }
  const close = () => edit(undefined)
  const saved = (id?: string) => { close(); select([]); view(id) }
  return <>
    {renderHeader(<>
      <Refresh query={query} />
      {permissions.includes('device.model.create') && <Button onClick={() => edit({ kind: 'edit', action: 'create' })}>
        <IconPlus className="icon d-none d-sm-inline" aria-hidden />新建型号
      </Button>}
    </>)}
    <section className="card device-list">
      <Filters key={revision} applied={f} apply={filter => JSON.stringify(f) === JSON.stringify(filter) ? void query.refetch() : selected.length ? ask(filter) : apply(filter)} />
      {next && <Panel title="更换筛选并清空选择？" description={'将清空已选的 ' + selected.length + ' 个型号。'} onClose={() => ask(undefined)}>
        <FormActions><Button variant="outline" onClick={() => ask(undefined)}>取消</Button><Button onClick={() => apply(next)}>清空并查询</Button></FormActions>
      </Panel>}
      <SelectionBar count={selected.length} pageCount={pageCount} limit={200} onClear={() => select([])}
        selected={<div className="device-scroll">{selected.map(x => <Button variant="link" key={x.modelId} onClick={() => toggle([x], false)}>
          移除 {x.code} · {x.name}</Button>)}</div>}>
        {actions.map(action => <Button key={action} size="sm" variant="outline"
          onClick={() => edit({ kind: 'batch', action, rows: selected })}>批量{batchLabels[action]}</Button>)}
      </SelectionBar>
      <Result query={query}>{data => <>
        {!!actions.length && <div className="card-body py-2">
          <label className="form-check mb-0">
            <input className="form-check-input" type="checkbox" checked={all}
              disabled={!items.length || (!all && selected.length + items.length - pageCount > 200)}
              onChange={e => toggle(items, e.target.checked)} />
            <span className="form-check-label">全选本页</span>
          </label>
        </div>}
        <DataList label="型号列表" records={data.items} recordKey={r => r.modelId}
          selection={actions.length ? row => <label className="form-check-single">
            <input className="form-check-input" type="checkbox" checked={chosen(row)} disabled={!chosen(row) && selected.length >= 200}
              aria-label={'选择 ' + row.code} onChange={e => toggle([row], e.target.checked)} />
          </label> : undefined}
          fields={[
            { key: 'name', label: '型号名称', kind: 'identity', width: 148, group: '型号', render: r => <strong>{r.name}</strong> },
            { key: 'code', label: '型号编码', kind: 'subtitle', width: 138, group: '型号', render: r => <span className="font-monospace text-secondary">{r.code}</span> },
            { key: 'status', label: '状态', kind: 'status', width: 120, render: r => <Availability row={r} /> },
            { key: 'type', label: '类型路径', width: 135, render: r => path(r.effectiveType!.pathNames) },
            { key: 'identity', label: '厂商 / 厂商型号 / 硬件版本', width: 157, render: r => <div>{fallback(r.manufacturer)}
              <p className="text-secondary mb-0">{fallback(r.vendorModel)} · {fallback(r.hardwareVersion)}</p></div> },
            { key: 'missing', label: '必备缺项', compactDetail: true, render: r => listed(r.completeness!.requiredMissing) || '无' },
            { key: 'updated', label: '更新于（北京）', kind: 'secondary', width: 144, render: r => time(r.updatedAt) },
          ]}
          empty={<Empty total={data.total} noun="型号" filtered={JSON.stringify(f) !== JSON.stringify(initial)} />}
          actions={r => <RecordActions label={r.code} detail={<Button size="sm" variant="link" onClick={() => view(r.modelId)}>详情</Button>}
            more={r.allowedActions.some(x => x.startsWith('device.model.') && !x.endsWith('history')) && <Actions row={r} edit={edit} />} />} />
        <Pager page={page} pageSize={pageSize} total={data.total} change={set} />
      </>}</Result>
      {detail && !editor && <ModelDetail key={detail} id={detail} onDevices={onDevices} close={() => view(undefined)} edit={edit} />}
      {editor?.kind === 'edit' && <ModelEditor {...editor} close={close} saved={saved} />}
      {editor?.kind === 'batch' && <ModelBatch {...editor} close={close} saved={() => saved(detail)} />}
    </section>
  </>
}
