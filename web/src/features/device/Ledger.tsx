import { useState } from 'react'
import { Download, Plus, Upload } from 'lucide-react'
import { useListDraft, usePrivateSession } from '@/app/session'
import { Button, Panel } from '@/components/ui'
import { FormActions, PageHeader, Refresh } from '@/components/layout'
import { DataList, Empty, FilterBar, RecordActions, SelectionBar } from '@/components/list'
import { useFilters } from '@/features/access/Shared'
import { AssociationState, DeviceStatus as S, type DeviceRow, type GroupLabel } from '@/gen/device/v1/shared_pb'
import { deviceRoutes as routes } from './api'
import { Choices, modelText, optionId, optionText } from './Choices'
import { actions, grants, stateActions, stateNames, states, useWorkspace, validate, type Filter, type Picked } from './model'
import { fallback, firstPage, instant, Pager, Result, Status, StatusCounts, time, useRead } from './shared'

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
  return <div className="col-span-full space-y-2">
    <label>搜索可见分组<input type="search" value={keyword} autoComplete="off" onChange={e => { setPage(firstPage); search(e.target.value) }} /></label>
    {[...keyword.trim()].length > 64 ? <p className="note">组名关键词不能超过 64 字</p> : <Result query={query}>{data => <>
      <div className="device-scroll device-tools">
        {data.items.map(g => {
          const checked = selected.includes(g.groupId)
          return <label key={g.groupId} className="choice"><input type="checkbox" checked={checked} disabled={!checked && selected.length >= 100}
            onChange={() => change(checked ? selected.filter(id => id !== g.groupId) : [...selected, g.groupId], g)} />{g.name}</label>
        })}
        {!data.items.length && <p className="hint">没有可选分组</p>}
      </div>
      {data.total > 20n && <Pager {...paging} total={data.total} change={v => setPage({ ...paging, ...v })} />}
    </>}</Result>}
    {!!selected.length && <p className="hint">已选 {selected.length} / 100 组，匹配任意一组　{labels}</p>}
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
    search={<label>关键词<input type="search" placeholder="编码、名称、序列号、厂商、型号或类型" autoComplete="off"
      value={v.keyword} aria-invalid={error?.key === 'keyword'} onChange={e => update({ keyword: e.target.value })} /></label>}
    extra={<>
      <fieldset className="col-span-full"><legend className="text-sm font-medium">管理状态</legend>
        <div className="device-tools">{states.map(s => <label className="choice" key={s}>
          <input type="checkbox" checked={v.statuses.includes(s)} onChange={e => update({ statuses: e.target.checked
            ? [...v.statuses, s] : v.statuses.filter(x => x !== s) })} />{stateNames[s]}</label>)}</div>
      </fieldset>
      {(['typeIds', 'modelIds'] as const).map(key => <div key={key} className="space-y-2">
        <Choices purpose="filter" model={key === 'modelIds'} choose={option => {
          if (!option || v[key].length >= 100 || v[key].includes(optionId(option))) return
          remember({ ...labels, [optionId(option)]: optionText(option) })
          update({ [key]: [...v[key], optionId(option)] })
        }} />
        {v[key].map(id => <Button variant="link" type="button" key={id} onClick={() => update({ [key]: v[key].filter(k => k !== id) })}>移除 {labels[id] ?? id}</Button>)}
      </div>)}
      <label className="choice"><input type="checkbox" checked={v.includeDescendants} onChange={e => update({ includeDescendants: e.target.checked })} />包含下级类型</label>
      <label>型号关联<select value={v.associationState} onChange={e => update({ associationState: Number(e.target.value) as AssociationState })}>
        <option value={AssociationState.UNSPECIFIED}>全部</option><option value={AssociationState.LINKED}>已关联</option><option value={AssociationState.DIRECT}>未关联</option>
      </select></label>
      <label>类型路径<input value={v.pathQuery} onChange={e => update({ pathQuery: e.target.value })} /></label>
      <label>型号编码<input value={v.modelCode} maxLength={64} onChange={e => update({ modelCode: e.target.value })} /></label>
      <label>厂商<textarea rows={2} autoComplete="off" value={v.manufacturers} onChange={e => update({ manufacturers: e.target.value })}
        aria-invalid={error?.key === 'manufacturers'} placeholder="精确匹配，每行填写一个完整厂商名" /></label>
      {(['createdFrom', 'createdUntil'] as const).map(key => <label key={key}>{key === 'createdFrom' ? '创建自（含）' : '截止（不含）'} · 北京时间
        <input type="datetime-local" step="1" aria-invalid={error?.key === key} value={v[key]} onChange={e => update({ [key]: e.target.value })} /></label>)}
      <label className="choice"><input type="checkbox" checked={v.ungrouped} onChange={e => update({ ungrouped: e.target.checked, groups: [] })} />仅未分组设备</label>
      {!v.ungrouped && <GroupPicker selected={v.groups} labels={groupNames(v.groups)} change={(groups, g) => {
        remember({ ...labels, [g.groupId]: g.name })
        update({ groups })
      }} />}
    </>}>
    <label>排序<select value={v.sortBy} onChange={e => update({ sortBy: e.target.value })}>
      {Object.entries(sorts).map(([key, label]) => <option value={key} key={key}>{label}</option>)}
    </select></label>
    <label>顺序<select value={String(v.descending)} onChange={e => update({ descending: e.target.value === 'true' })}>
      <option value="true">降序</option><option value="false">升序</option>
    </select></label>
  </FilterBar>
}

export function RowActions({ row, detail }: { row: DeviceRow; detail?: boolean }) {
  const { open } = useWorkspace()
  const { permissions } = usePrivateSession()
  const more = stateActions.filter(action => row.allowedActions.includes(grants[action]))
  const member = permissions.includes(grants.member)
  const canExport = row.allowedActions.includes(grants.export)
  const link = (['bind', 'replace', 'unbind'] as const).filter(mode => row.allowedActions.includes(grants[mode]))
  const buttons = <>
    {link.map(mode => <Button variant="link" key={mode} onClick={() => open({ kind: 'link', mode, items: [row], oldModelId: row.modelSummary?.modelId })}>
      {{ bind: '补关联型号', replace: '更正型号', unbind: '解除关联' }[mode]}
    </Button>)}
    {more.map(action => <Button key={action} variant="link" onClick={() => open({ kind: 'batch', action, items: [row] })}>{actions[action]}</Button>)}
    {member && (['join', 'leave'] as const).map(action => action === 'join' && row.status === S.RETIRED ? null :
      <Button key={action} variant="link" onClick={() => open({ kind: 'batch', action, items: [row] })}>{actions[action]}</Button>)}
    {canExport && <Button variant="link" onClick={() => open({ kind: 'export', items: [row] })}>导出</Button>}
  </>
  const edit = row.allowedActions.includes(grants.edit) && <Button variant="link" onClick={() => open({ kind: 'edit', id: row.deviceId })}>编辑</Button>
  if (detail) return <div className="device-tools">{edit}{buttons}</div>
  return <RecordActions label={row.deviceCode}
    detail={<Button variant="link" onClick={() => open({ kind: 'view', id: row.deviceId })}>详情</Button>}
    primary={edit} more={(more.length > 0 || link.length > 0 || member || canExport) && buttons} />
}

export function Ledger({ suspend }: { suspend: boolean }) {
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
  return <section className="surface device-list">
    <div className="table-title">
      <PageHeader title="设备台账" embedded>
        <Refresh query={query} />
        {permissions.includes(grants.export) && <Button variant="outline" aria-label="导出所有匹配项" onClick={() => open({ kind: 'export', filter: criteria })}>
          <Download /><span>导出<span className="hidden sm:inline">所有</span>匹配项</span>
        </Button>}
        {permissions.includes(grants.import) && <Button variant="outline" onClick={() => open({ kind: 'batch', action: 'import', items: [] })}><Upload />导入</Button>}
        {permissions.includes(grants.create) && <Button onClick={() => open({ kind: 'edit' })}><Plus />登记设备</Button>}
      </PageHeader>
    </div>
    <Filters key={revision} current={current} change={v => JSON.stringify(v) === JSON.stringify(current) ? void query.refetch() : selected.length ? ask(v) : apply(v)} />
    {next && <Panel title="更换筛选并清空选择？" description={'将清空已选的 ' + selected.length + ' 台设备。'} onClose={() => ask(undefined)}>
      <FormActions><Button variant="outline" onClick={() => ask(undefined)}>取消</Button><Button onClick={() => apply(next)}>清空并查询</Button></FormActions>
    </Panel>}
    <SelectionBar count={selected.length} pageCount={pageCount} limit={200} onClear={() => select([])}
      selected={<div className="device-scroll">{selected.map(d =>
        <Button size="sm" variant="link" key={d.deviceId} onClick={() => toggle([d], false)}>移除 {d.deviceCode} · {d.name}</Button>)}</div>}>
      <span>跨页保留</span>
      {batch.map(action => <Button key={action} size="sm" variant="outline"
        onClick={() => open({ kind: 'batch', action, items: selected })}>批量{actions[action]}</Button>)}
      {permissions.includes(grants.batchBind) && <Button size="sm" variant="outline" disabled={selected.length > 200} onClick={() => open({ kind: 'link', mode: 'batch', items: selected })}>批量补关联</Button>}
      {permissions.includes(grants.member) && (['join', 'leave'] as const).map(action => <Button key={action} size="sm" variant="outline"
        onClick={() => open({ kind: 'batch', action, items: selected })}>{actions[action]}</Button>)}
      {permissions.includes(grants.export) && <Button size="sm" variant="outline" onClick={() => open({ kind: 'export', items: selected })}>导出已选</Button>}
    </SelectionBar>
    <Result query={query}>{data => <>
      {(canSelect || data.distribution) && <div className="device-summary">
        {canSelect && <label className="choice"><input type="checkbox" checked={pageFull}
          disabled={!onPage.length || (!pageFull && selected.length + onPage.length - pageCount > 200)}
          onChange={e => toggle(onPage, e.target.checked)} />全选本页</label>}
        {data.distribution && <p className="device-counts">
          <span className="max-[360px]:sr-only">当前筛选</span><StatusCounts counts={data.distribution} />
        </p>}
      </div>}
      <DataList label="设备列表" records={data.items} recordKey={d => d.deviceId}
        selection={canSelect ? d => <label><input type="checkbox" checked={on(d)} disabled={!on(d) && selected.length >= 200}
          aria-label={'选择 ' + d.deviceCode} onChange={e => toggle([d], e.target.checked)} /></label> : undefined}
        fields={[
          { key: 'name', label: '设备名称', kind: 'identity', width: 115, group: '设备', render: d => <strong>{d.name}</strong> },
          { key: 'code', label: '设备编码', kind: 'subtitle', width: 106, group: '设备', render: d => <code>{d.deviceCode}</code> },
          { key: 'status', label: '状态', kind: 'status', width: 98, render: d => <Status value={d.status} /> },
          { key: 'type', label: '设备类型', width: 130, render: d => d.effectiveType?.pathNames.join(' / ') },
          { key: 'groups', label: '可见分组', width: 108, compactDetail: true, render: d => d.ungrouped ? '未分组' : d.groups.map(g => g.name).join('、') || '暂无可见分组' },
          { key: 'manufacturer', label: '厂商 / 型号', kind: 'secondary', width: 202, render: d => <div>
            {fallback(d.manufacturer)}<p className="text-xs leading-[18px] text-muted-foreground">{modelText(d.modelSummary)}</p>
          </div> },
          { key: 'updated', label: '更新于（北京）', kind: 'secondary', width: 156, render: d => <span className="text-sm">{time(d.updatedAt)}</span> },
        ]}
        empty={<Empty total={data.total} noun="设备" filtered={filtered} />} actions={d => <RowActions row={d} />} />
      <Pager page={page} pageSize={pageSize} total={data.total} change={patch => set({ ...applied, ...patch })} />
    </>}</Result>
  </section>
}
