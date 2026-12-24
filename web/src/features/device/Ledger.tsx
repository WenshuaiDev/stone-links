import { useState } from 'react'
import { IconDownload, IconPlus, IconUpload } from '@tabler/icons-react'
import { useListDraft, usePrivateSession } from '@/app/session'
import { Button, Panel } from '@/components/ui'
import { FormActions, Refresh } from '@/components/layout'
import { DataList, Empty, FilterBar, RecordActions, SelectionBar } from '@/components/list'
import { useFilters } from '@/features/access/Shared'
import { AssociationState, DeviceStatus as S, type DeviceRow, type GroupLabel } from '@/gen/device/v1/shared_pb'
import { deviceRoutes as routes } from './api'
import { Choices, modelText, optionId, optionText } from './Choices'
import { actions, grants, stateActions, stateNames, states, useWorkspace, validate, type Filter, type Picked } from './model'
import { fallback, firstPage, instant, Pager, Result, Status, StatusCounts, time, useRead, type DeviceHeader } from './shared'

const sorts = { createdAt: '创建时间', updatedAt: '更新时间', name: '名称', deviceCode: '编码', status: '状态' }
const empty = {
  keyword: '', statuses: [] as S[], typeIds: [] as string[], manufacturers: '', modelIds: [] as string[],
  includeDescendants: true, associationState: AssociationState.UNSPECIFIED as AssociationState, modelCode: '', pathQuery: '', groups: [] as string[],
  ungrouped: false, createdFrom: '', createdUntil: '', sortBy: 'createdAt', descending: true,
}
type Criteria = typeof empty
export function catalogFilter({ manufacturers, ...filter }: { typeIds?: string[]; modelIds?: string[]; includeDescendants?: boolean; manufacturers?: string[] }) {
  return { ...firstPage, filter: { ...empty, ...filter, manufacturers: manufacturers?.join('\n') ?? '' } }
}
const makers = (v: string) => [...new Set(v.split('\n').map(part => part.trim()).filter(Boolean))]
function filter(v: Criteria): Filter {
  return {
    keyword: v.keyword.trim() || undefined, statuses: v.statuses, typeIds: v.typeIds, includeDescendants: v.includeDescendants,
    associationState: v.associationState || undefined, modelCode: v.modelCode.trim() || undefined, pathQuery: v.pathQuery.trim() || undefined,
    manufacturers: makers(v.manufacturers), modelIds: v.modelIds, groupIds: v.groups,
    ungrouped: v.ungrouped || undefined, createdFrom: instant(v.createdFrom), createdUntil: instant(v.createdUntil),
    sortBy: v.sortBy, descending: v.descending,
  }
}

function GroupPicker({ selected, change, labels }: {
  selected: string[]; change(next: string[], group: GroupLabel): void; labels: string
}) {
  const [keyword, search] = useState('')
  const [paging, setPage] = useState(firstPage)
  const query = useRead(routes.listVisibleDeviceGroups, { ...paging, keyword: keyword.trim() || undefined }, [...keyword.trim()].length <= 64)
  return <div className="col-span-full d-flex flex-column gap-2">
    <label className="d-block">
      <span className="form-label">搜索可见分组</span>
      <input className="form-control" type="search" value={keyword} autoComplete="off" onChange={e => { setPage(firstPage); search(e.target.value) }} />
    </label>
    {[...keyword.trim()].length > 64 ? <p className="invalid-feedback d-block" role="alert">组名关键词不能超过 64 字</p> : <Result query={query}>{data => <>
      <div className="device-scroll d-flex flex-wrap gap-3">
        {data.items.map(g => {
          const checked = selected.includes(g.groupId)
          return <label key={g.groupId} className="form-check mb-0">
            <input className="form-check-input" type="checkbox" checked={checked} disabled={!checked && selected.length >= 100}
              onChange={() => change(checked ? selected.filter(id => id !== g.groupId) : [...selected, g.groupId], g)} />
            <span className="form-check-label">{g.name}</span>
          </label>
        })}
        {!data.items.length && <p className="text-secondary">没有可选分组</p>}
      </div>
      {data.total > 20n && <Pager {...paging} total={data.total} change={v => setPage({ ...paging, ...v })} />}
    </>}</Result>}
    {!!selected.length && <p className="text-secondary">已选 {selected.length} / 100 组，匹配任意一组　{labels}</p>}
  </div>
}

function Filters({ current, change }: { current: Criteria; change(next: Criteria): void }) {
  const [v, set] = useState(current)
  const [labels, remember] = useListDraft<Record<string, string>>('device.groupLabels', {})
  const groupNames = (ids: string[]) => ids.every(id => labels[id]) ? ids.map(id => labels[id]).join('、') : ids.length + ' 项'
  const [error, report] = useState<{ key: string; text: string }>()
  const update = (patch: Partial<Criteria>) => { report(undefined); set({ ...v, ...patch }) }
  const apply = (next: Criteria) => {
    if (next.associationState === AssociationState.DIRECT && (next.modelIds.length || next.modelCode.trim())) {
      return report({ key: 'associationState', text: '查询未关联的设备时，请先清除型号和型号编码。' })
    }
    const text = validate(next.keyword, 64)
    if (text) return report({ key: 'keyword', text })
    const list = makers(next.manufacturers)
    if (list.length > 100 || list.some(value => validate(value, 128))) {
      return report({ key: 'manufacturers', text: '厂商最多填写 100 项，每项最多 128 个字符' })
    }
    const { createdFrom: from, createdUntil: until } = filter(next)
    if ((next.createdFrom && !from) || (next.createdUntil && !until) || (from && until && from.seconds! >= until.seconds!)) {
      return report({ key: 'createdUntil', text: '截止时间须晚于开始时间' })
    }
    report(undefined); set(next); change(next)
  }
  const tags = [
    ['keyword', '关键词', current.keyword], ['createdFrom', '创建自', current.createdFrom], ['createdUntil', '截止', current.createdUntil],
    ['typeIds', current.includeDescendants ? '类型含下级' : '直属类型', groupNames(current.typeIds)], ['manufacturers', '厂商', makers(current.manufacturers).join('、')],
    ['modelIds', '型号', groupNames(current.modelIds)], ['pathQuery', '路径', current.pathQuery], ['modelCode', '型号编码', current.modelCode],
    ['associationState', '关联', current.associationState === AssociationState.LINKED ? '已关联' : current.associationState === AssociationState.DIRECT ? '未关联' : ''],
    ['statuses', '状态', current.statuses.map(s => stateNames[s]).join('、')],
    ['groups', '分组', groupNames(current.groups)], ['ungrouped', '归属', current.ungrouped ? '未分组' : ''],
  ] as const
  return <FilterBar deferExtra onApply={() => apply(v)} onReset={() => apply(empty)} error={error?.text}
    pending={JSON.stringify(v) !== JSON.stringify(current)}
    active={tags.filter(([, , value]) => value).map(([key, label, value]) => ({
      label: label + ' ' + value, clear: () => apply({ ...current, [key]: empty[key] }),
    }))}
    search={<label>
      <span className="form-label">关键词</span>
      <input className={error?.key === 'keyword' ? 'form-control is-invalid' : 'form-control'} type="search" placeholder="编码、名称、序列号、厂商、型号或类型" autoComplete="off"
        value={v.keyword} aria-invalid={error?.key === 'keyword'} onChange={e => update({ keyword: e.target.value })} />
    </label>}
    extra={<>
      <fieldset className="col-span-full"><legend className="form-label">管理状态</legend>
        <div className="d-flex flex-wrap gap-3">{states.map(s => <label key={s} className="form-check mb-0">
          <input className="form-check-input" type="checkbox" checked={v.statuses.includes(s)} onChange={e => update({ statuses: e.target.checked
            ? [...v.statuses, s] : v.statuses.filter(x => x !== s) })} />
          <span className="form-check-label">{stateNames[s]}</span>
        </label>)}</div>
      </fieldset>
      {(['typeIds', 'modelIds'] as const).map(key => <div key={key} className="d-flex flex-column gap-2">
        <Choices purpose="filter" model={key === 'modelIds'} choose={option => {
          if (!option || v[key].length >= 100 || v[key].includes(optionId(option))) return
          remember({ ...labels, [optionId(option)]: optionText(option) })
          update({ [key]: [...v[key], optionId(option)] })
        }} />
        {v[key].map(id => <Button variant="link" type="button" key={id} onClick={() => update({ [key]: v[key].filter(k => k !== id) })}>移除 {labels[id] ?? id}</Button>)}
      </div>)}
      <label className="form-check mb-0">
        <input className="form-check-input" type="checkbox" checked={v.includeDescendants} onChange={e => update({ includeDescendants: e.target.checked })} />
        <span className="form-check-label">包含下级类型</span>
      </label>
      <label>
        <span className="form-label">型号关联</span>
        <select className={error?.key === 'associationState' ? 'form-select is-invalid' : 'form-select'}
            aria-invalid={error?.key === 'associationState'} value={v.associationState} onChange={e => update({ associationState: Number(e.target.value) as AssociationState })}>
          <option value={AssociationState.UNSPECIFIED}>全部</option><option value={AssociationState.LINKED}>已关联</option><option value={AssociationState.DIRECT}>未关联</option>
        </select>
      </label>
      <label>
        <span className="form-label">类型路径</span>
        <input className="form-control" value={v.pathQuery} onChange={e => update({ pathQuery: e.target.value })} />
      </label>
      <label>
        <span className="form-label">型号编码</span>
        <input className="form-control" value={v.modelCode} maxLength={64} onChange={e => update({ modelCode: e.target.value })} />
      </label>
      <label>
        <span className="form-label">厂商</span>
        <textarea className={error?.key === 'manufacturers' ? 'form-control is-invalid' : 'form-control'} rows={2} autoComplete="off" value={v.manufacturers} onChange={e => update({ manufacturers: e.target.value })}
          aria-invalid={error?.key === 'manufacturers'} placeholder="精确匹配，每行填写一个完整厂商名" />
      </label>
      {(['createdFrom', 'createdUntil'] as const).map(key => <label key={key} className="d-block">
        <span className="form-label">{key === 'createdFrom' ? '创建自（含）' : '截止（不含）'} · 北京时间</span>
        <input className={error?.key === key ? 'form-control is-invalid' : 'form-control'} type="datetime-local" step="1" aria-invalid={error?.key === key} value={v[key]} onChange={e => update({ [key]: e.target.value })} />
      </label>)}
      <label className="form-check mb-0">
        <input className="form-check-input" type="checkbox" checked={v.ungrouped} onChange={e => update({ ungrouped: e.target.checked, groups: [] })} />
        <span className="form-check-label">仅未分组设备</span>
      </label>
      {!v.ungrouped && <GroupPicker selected={v.groups} labels={groupNames(v.groups)} change={(groups, g) => {
        remember({ ...labels, [g.groupId]: g.name })
        update({ groups })
      }} />}
    </>}>
    <label>
      <span className="form-label">排序</span>
      <select className="form-select" value={v.sortBy} onChange={e => update({ sortBy: e.target.value })}>
        {Object.entries(sorts).map(([key, label]) => <option value={key} key={key}>{label}</option>)}
      </select>
    </label>
    <label>
      <span className="form-label">顺序</span>
      <select className="form-select" value={String(v.descending)} onChange={e => update({ descending: e.target.value === 'true' })}>
        <option value="true">降序</option><option value="false">升序</option>
      </select>
    </label>
  </FilterBar>
}

export function RowActions({ row, detail }: { row: DeviceRow; detail?: boolean }) {
  const { open } = useWorkspace()
  const { permissions } = usePrivateSession()
  const more = stateActions.filter(action => row.allowedActions.includes(grants[action]))
  const member = permissions.includes(grants.member)
  const canConfigure = row.allowedActions.includes(grants.acquisition)
  const canExport = row.allowedActions.includes(grants.export)
  const link = (['bind', 'replace', 'unbind'] as const).filter(mode => row.allowedActions.includes(grants[mode]))
  const buttons = <>
    {canConfigure && <Button variant="link" onClick={() => open({ kind: 'acquisition', id: row.deviceId })}>采集配置</Button>}
    {detail && row.allowedActions.includes(grants.connections) &&
      <Button variant="link" onClick={() => open({ kind: 'acquisition', id: row.deviceId, reverse: true })}>设备连接</Button>}
    {link.map(mode => <Button variant="link" key={mode} onClick={() => open({ kind: 'link', mode, items: [row], oldModelId: row.modelSummary?.modelId })}>
      {{ bind: '补关联型号', replace: '更正型号', unbind: '解除关联' }[mode]}
    </Button>)}
    {more.map(action => <Button key={action} variant="link" onClick={() => open({ kind: 'batch', action, items: [row] })}>{actions[action]}</Button>)}
    {member && (['join', 'leave'] as const).map(action => action === 'join' && row.status === S.RETIRED ? null :
      <Button key={action} variant="link" onClick={() => open({ kind: 'batch', action, items: [row] })}>{actions[action]}</Button>)}
    {canExport && <Button variant="link" onClick={() => open({ kind: 'export', items: [row] })}>导出</Button>}
  </>
  const edit = row.allowedActions.includes(grants.edit) && <Button variant="link" onClick={() => open({ kind: 'edit', id: row.deviceId })}>编辑</Button>
  if (detail) return <div className="btn-list align-items-center">{edit}{buttons}</div>
  return <RecordActions label={row.deviceCode}
    detail={<Button variant="link" onClick={() => open({ kind: 'view', id: row.deviceId })}>详情</Button>}
    primary={edit} more={(canConfigure || more.length > 0 || link.length > 0 || member || canExport) && buttons} />
}

export function Ledger({ suspend, renderHeader }: DeviceHeader & { suspend: boolean }) {
  const { open } = useWorkspace()
  const { permissions, epoch, revision } = usePrivateSession()
  // Reapply submitted criteria after our own scope-changing write. Labels
  // and selections remain bound to the authorization revision.
  const [applied, set] = useFilters('device.ledger.' + epoch, { ...firstPage, filter: empty })
  const [selected, select] = useListDraft<Picked[]>('device.selection', [])
  const [next, ask] = useState<Criteria>()
  const { page, pageSize, filter: current } = applied
  const criteria = filter(current)
  // Own writes can advance the scope revision on every segment. Wait until
  // the sheet closes before fetching a new, authorized ledger snapshot.
  const query = useRead(routes.listDevices, { page, pageSize, filter: criteria }, !suspend)
  const toggle = (rows: Picked[], state: boolean) => {
    const keys = new Set(rows.map(d => d.deviceId))
    const rest = selected.filter(d => !keys.has(d.deviceId))
    select(state ? [...rest, ...rows] : rest)
  }
  const onPage = query.data?.items ?? []
  const on = (row: Picked) => selected.some(d => d.deviceId === row.deviceId)
  const pageCount = onPage.filter(on).length
  const pageFull = !!onPage.length && pageCount === onPage.length
  const apply = (filter: Criteria) => {
    set({ page: 1, pageSize, filter })
    ask(undefined)
    select([])
  }
  const filtered = Object.entries(current).some(([key, value]) =>
    !['sortBy', 'descending', 'includeDescendants'].includes(key) && (Array.isArray(value) ? !!value.length : !!value))
  const batch = stateActions.filter(a => permissions.includes(grants[a]))
  const canSelect = permissions.includes(grants.batchBind) || batch.length > 0 || permissions.includes(grants.export) || permissions.includes(grants.member)
  return <>
    {renderHeader(<>
      <Refresh query={query} />
      {permissions.includes(grants.export) && <Button variant="outline" aria-label="导出所有匹配项" onClick={() => open({ kind: 'export', filter: criteria })}>
        <IconDownload className="icon d-none d-sm-inline" aria-hidden /><span>导出<span className="d-none d-sm-inline">所有匹配项</span></span>
      </Button>}
      {permissions.includes(grants.import) && <Button variant="outline" onClick={() => open({ kind: 'batch', action: 'import', items: [] })}>
        <IconUpload className="icon d-none d-sm-inline" aria-hidden />导入
      </Button>}
      {permissions.includes(grants.create) && <Button onClick={() => open({ kind: 'edit' })}><IconPlus className="icon d-none d-sm-inline" aria-hidden />登记设备</Button>}
    </>)}
    <section className="card device-list">
      <Filters key={revision} current={current} change={v => JSON.stringify(v) === JSON.stringify(current) ? void query.refetch() : selected.length ? ask(v) : apply(v)} />
      {next && <Panel title="更换筛选并清空选择？" description={'将清空已选的 ' + selected.length + ' 台设备。'} onClose={() => ask(undefined)}>
        <FormActions><Button variant="outline" onClick={() => ask(undefined)}>取消</Button><Button onClick={() => apply(next)}>清空并查询</Button></FormActions>
      </Panel>}
      <SelectionBar count={selected.length} pageCount={pageCount} limit={200} onClear={() => select([])}
        selected={<div className="device-scroll">{selected.map(d =>
          <Button size="sm" variant="link" key={d.deviceId} onClick={() => toggle([d], false)}>移除 {d.deviceCode} · {d.name}</Button>)}</div>}>
        {batch.map(action => <Button key={action} size="sm" variant="outline"
          onClick={() => open({ kind: 'batch', action, items: selected })}>批量{actions[action]}</Button>)}
        {permissions.includes(grants.batchBind) && <Button size="sm" variant="outline" disabled={selected.length > 200} onClick={() => open({ kind: 'link', mode: 'batch', items: selected })}>批量补关联</Button>}
        {permissions.includes(grants.member) && (['join', 'leave'] as const).map(action => <Button key={action} size="sm" variant="outline"
          onClick={() => open({ kind: 'batch', action, items: selected })}>{actions[action]}</Button>)}
        {permissions.includes(grants.export) && <Button size="sm" variant="outline" onClick={() => open({ kind: 'export', items: selected })}>导出已选</Button>}
      </SelectionBar>
      <Result query={query}>{data => <>
        {(canSelect || data.distribution) && <div className="card-body d-flex flex-wrap align-items-center justify-content-between gap-2 py-2">
          {canSelect && <label className="form-check text-nowrap flex-shrink-0 mb-0">
            <input className="form-check-input" type="checkbox" checked={pageFull}
              disabled={!onPage.length || (!pageFull && selected.length + onPage.length - pageCount > 200)}
              onChange={e => toggle(onPage, e.target.checked)} />
            <span className="form-check-label">全选本页</span>
          </label>}
          {data.distribution && <p className="device-counts d-flex gap-1 gap-sm-2 flex-wrap align-items-center mb-0">
            <span className="visually-hidden">当前筛选</span><StatusCounts counts={data.distribution} />
          </p>}
        </div>}
        <DataList label="设备列表" records={data.items} recordKey={d => d.deviceId}
          selection={canSelect ? d => <label className="form-check-single">
            <input className="form-check-input" type="checkbox" checked={on(d)} disabled={!on(d) && selected.length >= 200}
              aria-label={'选择 ' + d.deviceCode} onChange={e => toggle([d], e.target.checked)} />
          </label> : undefined}
          fields={[
            { key: 'name', label: '设备名称', kind: 'identity', width: 115, group: '设备', render: d => <strong>{d.name}</strong> },
            { key: 'code', label: '设备编码', kind: 'subtitle', width: 106, group: '设备', render: d => <span className="font-monospace text-secondary">{d.deviceCode}</span> },
            { key: 'status', label: '状态', kind: 'status', width: 98, render: d => <Status value={d.status} /> },
            { key: 'type', label: '设备类型', width: 130, render: d => d.effectiveType?.pathNames.join(' / ') },
            { key: 'groups', label: '可见分组', width: 108, compactDetail: true, render: d => d.ungrouped ? '未分组' : d.groups.map(g => g.name).join('、') || '暂无可见分组' },
            { key: 'manufacturer', label: '厂商 / 型号', kind: 'secondary', width: 202, render: d => <div>
              {fallback(d.manufacturer)}<p className="text-secondary mb-0">{modelText(d.modelSummary, d.manufacturer)}</p>
            </div> },
            { key: 'updated', label: '更新于（北京）', kind: 'secondary', width: 156, render: d => <span className="text-secondary">{time(d.updatedAt)}</span> },
          ]}
          empty={<Empty total={data.total} noun="设备" filtered={filtered} />} actions={d => <RowActions row={d} />} />
        <Pager page={page} pageSize={pageSize} total={data.total} change={patch => set({ ...applied, ...patch })} />
      </>}</Result>
    </section>
  </>
}
