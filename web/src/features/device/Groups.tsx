import { modelText } from './Choices'
import { useId, useState } from 'react'
import { FolderPlus } from 'lucide-react'
import { api, useCan, useListDraft, usePrivateSession } from '@/app/session'
import { Button } from '@/components/ui'
import { FormActions, PageHeader, Refresh } from '@/components/layout'
import { DataList, Empty, FilterBar, RecordActions } from '@/components/list'
import { ErrorReason } from '@/gen/common/v1/error_pb'
import type { DeviceStatus, GroupRow, Preview, Receipt } from '@/gen/device/v1/shared_pb'
import { ApiFailure } from '@/lib/client'
import { DraftGuard, useFilters } from '@/features/access/Shared'
import { deviceRoutes as routes } from './api'
import { grants, states, stateNames, useWorkspace, validate } from './model'
import { Codes, Details, fallback, firstPage, Pager, refreshRecords, Result, Sheet, Status, time, useExpiry, useRead, useTask } from './shared'

function visible(row: GroupRow) {
  return row.visibleCount === undefined ? '无设备查看权限' : String(row.visibleCount) + ' 台'
}

function GroupActions({ row, detail }: { row: GroupRow; detail?: boolean }) {
  const { open } = useWorkspace()
  const member = row.allowedActions.includes(grants.member)
  const edit = row.allowedActions.includes(grants.editGroup) &&
    <Button variant="link" onClick={() => open({ kind: 'groupForm', row })}>编辑</Button>
  const remove = row.allowedActions.includes(grants.removeGroup) &&
    <Button variant="link" onClick={() => open({ kind: 'removeGroup', row })}>删除空组</Button>
  const members = member && <>
    <Button variant="link" onClick={() => open({ kind: 'batch', action: 'join', items: [], group: row })}>添加成员</Button>
    <Button variant="link" onClick={() => open({ kind: 'batch', action: 'leave', items: [], group: row })}>移出成员</Button>
  </>
  if (detail) return <div className="device-tools">{edit}{members}{remove}</div>
  return <RecordActions label={row.name}
    detail={<Button variant="link" onClick={() => open({ kind: 'group', id: row.groupId })}>详情</Button>}
    primary={edit} more={(members || remove) && <>{members}{remove}</>} />
}

const initial = { ...firstPage, keyword: '', sortBy: 'createdAt', descending: true }
export function Groups() {
  const { open } = useWorkspace()
  const create = useCan(grants.addGroup)
  const read = useCan(grants.groups)
  const { epoch } = usePrivateSession()
  const [params, update] = useFilters('device.groups.' + epoch, initial)
  const [draft, set] = useListDraft('device.groupDraft', params)
  const [error, show] = useState<string>()
  const query = useRead(routes.listDeviceGroups, { ...params, keyword: params.keyword || undefined }, read)
  const apply = (next: typeof initial) => {
    const issue = validate(next.keyword, 64)
    show(issue)
    if (issue) return
    update({ ...next, page: 1, pageSize: params.pageSize, keyword: next.keyword.trim() })
    set(next)
  }
  return <section className="surface device-list">
    <div className="table-title">
      <PageHeader title={read ? '分组目录' : '设备分组'} embedded>
        {read && <Refresh query={query} />}
        {create && <Button onClick={() => open({ kind: 'groupForm' })}><FolderPlus />新建分组</Button>}
      </PageHeader>
    </div>
    {!read ? <p className="hint border-t p-5">可新建空组并核对本人创建结果。当前无分组目录查看权限。</p> : <>
      <FilterBar onApply={() => apply(draft)} onReset={() => apply(initial)} error={error}
        active={params.keyword ? [{ label: params.keyword, clear: () => apply({ ...params, keyword: '' }) }] : []}
        pending={params.keyword !== draft.keyword || params.sortBy !== draft.sortBy || params.descending !== draft.descending}
        search={<label>分组名称<input type="search" autoComplete="off" placeholder="搜索分组名称" value={draft.keyword} aria-invalid={!!error}
          onChange={e => set({ ...draft, keyword: e.target.value })} /></label>}>
        <label>排序<select value={draft.sortBy} onChange={e => set({ ...draft, sortBy: e.target.value })}>
          <option value="createdAt">创建时间</option><option value="name">名称</option>
        </select></label>
        <label>顺序<select value={String(draft.descending)} onChange={e => set({ ...draft, descending: e.target.value === 'true' })}>
          <option value="true">降序</option><option value="false">升序</option>
        </select></label>
      </FilterBar>
      <Result query={query}>{data => <>
        <DataList label="分组目录" records={data.items} recordKey={g => g.groupId}
          empty={<Empty total={data.total} noun="分组" filtered={!!params.keyword} />}
          fields={[
            { key: 'name', label: '分组名称', kind: 'identity', render: g => <strong>{g.name}</strong> },
            { key: 'count', label: '本人可见成员', render: visible },
            { key: 'description', label: '说明', width: 220, kind: 'secondary', render: g => fallback(g.description) },
            { key: 'createdAt', label: '创建时间（北京时间）', render: g => time(g.createdAt) },
          ]} actions={g => <GroupActions row={g} />} />
        <Pager {...params} total={data.total} change={v => update({ ...params, ...v })} />
      </>}</Result>
    </>}
  </section>
}

export function GroupDetails({ id }: { id: string }) {
  const { open } = useWorkspace()
  const [filter, set] = useState<{ page: number; pageSize: number; status?: DeviceStatus }>(firstPage)
  const query = useRead(routes.getDeviceGroup, { groupId: id, ...filter })
  return <Sheet title="分组详情" hint="仅统计和展示你有权查阅的设备。">
    <Result query={query}>{data => {
      const row = data.group!
      return <>
        <h2>{row.name}</h2>
        <Details rows={[['分组 ID', row.groupId], ['说明', row.description], ['本人可见成员', visible(row)],
          ['创建时间（北京）', time(row.createdAt)], ['修改时间（北京）', time(row.updatedAt)]]} />
        <GroupActions row={row} detail />
        {row.visibleCount !== undefined && <>
          <label>成员状态<select value={filter.status ?? ''} onChange={e => set({ ...filter, page: 1,
            status: states.find(s => String(s) === e.target.value) })}>
            <option value="">全部状态</option>{states.map(s => <option value={s} key={s}>{stateNames[s]}</option>)}
          </select></label>
          <DataList label="本人可见成员" records={data.items} recordKey={d => d.deviceId}
            empty={<Empty total={data.total} noun="可见成员" filtered={!!filter.status} />}
            fields={[
              { key: 'name', label: '设备名称', kind: 'identity', render: d => d.name },
              { key: 'code', label: '设备编码', kind: 'subtitle', render: d => d.deviceCode },
              { key: 'type', label: '设备类型', render: d => d.effectiveType?.pathNames.join(' / ') },
              { key: 'model', label: '型号', render: d => modelText(d.modelSummary) },
              { key: 'status', label: '状态', kind: 'status', render: d => <Status value={d.status} /> },
            ]} actions={d => <Button variant="link" onClick={() => open({ kind: 'view', id: d.deviceId })}>设备详情</Button>} />
          <Pager {...filter} total={data.total} change={patch => set({ ...filter, ...patch })} />
        </>}
      </>
    }}</Result>
  </Sheet>
}

export function GroupForm({ row }: { row?: GroupRow }) {
  const { close } = useWorkspace()
  const task = useTask()
  const prefix = useId()
  const [name, setName] = useState(row?.name ?? '')
  const [description, setDescription] = useState(row?.description ?? '')
  const [base, change] = useState(row)
  const [submitted, set] = useState(false)
  const [receipt, done] = useState<Receipt>()
  const nameError = submitted && validate(name, 80, true)
  const descError = submitted && validate(description, 500)
  const conflict = task.error instanceof ApiFailure && task.error.reason === ErrorReason.VERSION_CONFLICT
  const nameTaken = task.error instanceof ApiFailure && task.error.issue?.detailCode === 'GROUP_NAME_TAKEN'
  const dirty = name.trim() !== (base?.name ?? '') || description.trim() !== (base?.description ?? '')
  const submit = () => {
    set(true)
    if (validate(name, 80, true) || validate(description, 500) || !dirty || conflict) return
    const input = { operationId: crypto.randomUUID(), name: name.trim(), description: description.trim() || undefined }
    void task.run(async signal => {
      const result = base ? await api(routes.updateDeviceGroup, { ...input, groupId: base.groupId, expectedVersion: base.version }, signal)
        : await api(routes.createDeviceGroup, input, signal)
      done(result.receipt)
      refreshRecords()
    }, { type: base ? 'group' : 'creation', id: input.operationId })
  }
  return <Sheet title={row ? '编辑分组' : '新建分组'} busy={task.pending} dirty={!receipt && dirty && !task.unknown}
    hint={row ? '改名保留原 ID、成员与关联授权。' : '新组为空，保存后可单独添加成员。'}>
    {task.feedback}
    {receipt ? <><h2>{row ? '分组已更新' : '空组已创建'}</h2><Codes receipt={receipt} /><Button onClick={close}>完成</Button></> :
      !task.unknown && <form noValidate autoComplete="off" onSubmit={e => { e.preventDefault(); submit() }}>
        <DraftGuard dirty={dirty} />
        <label>分组名称（必填）<input required aria-label="分组名称" aria-invalid={!!nameError || nameTaken}
          aria-describedby={nameError || nameTaken ? prefix + 'name' : undefined} placeholder="最多 80 个字符" value={name} onChange={e => setName(e.target.value)} /></label>
        {(nameError || nameTaken) && <p role="alert" id={prefix + 'name'} className="text-destructive">{nameError || '分组名称已使用，请更换名称'}</p>}
        <label>说明<input value={description} aria-invalid={!!descError} aria-describedby={descError ? prefix + 'desc' : undefined}
          placeholder="选填，最多 500 个字符" onChange={e => setDescription(e.target.value)} /></label>
        {descError && <p role="alert" id={prefix + 'desc'} className="text-destructive">{descError}</p>}
        {base && conflict && <Button variant="outline" onClick={() => task.run(async signal => {
          const { group } = await api(routes.getDeviceGroup, { groupId: base.groupId }, signal)
          if (!group?.allowedActions.includes(grants.editGroup)) return close()
          change(group)
        })}>读取最新资料并保留草稿</Button>}
        {base && row && base.version !== row.version &&
          <Details rows={[['当前名称', base.name], ['当前说明', base.description], ['最新版本', String(base.version)]]} />}
        <FormActions><Button type="submit" disabled={task.pending || (!!base && !dirty) || conflict}>保存分组</Button></FormActions>
      </form>}
  </Sheet>
}

export function RemoveGroup({ row }: { row: GroupRow }) {
  const { close } = useWorkspace()
  const task = useTask()
  const [preview, show] = useState<Preview>()
  const [receipt, done] = useState<Receipt>()
  const expired = useExpiry(preview?.expiresAt)
  const inspect = () => task.run(async signal => {
    const data = await api(routes.previewGroupDeletion, { groupId: row.groupId, expectedVersion: row.version, expectedMemberRevision: row.memberRevision }, signal)
    show(data.preview)
  })
  const commit = () => {
    if (!preview || expired) return
    const operationId = crypto.randomUUID()
    void task.run(async signal => {
      const result = await api(routes.deleteDeviceGroup, { operationId, previewToken: preview.previewToken }, signal)
      done(result.receipt)
      refreshRecords()
    }, { type: 'group', id: operationId })
  }
  return <Sheet title="删除空组" hint="仅允许删除没有任何实际成员的分组。" busy={task.pending}>
    {task.feedback}
    {receipt ? <><h2>分组已删除</h2><Codes receipt={receipt} /><Button onClick={close}>完成</Button></> :
      !task.unknown && <>
        <h2>{row.name}</h2>
        {preview && <>
          <p>{preview.summary}</p>{preview.warnings.map(w => <p key={w} className="note">{w}</p>)}
          {!!preview.affectedActions.length && <p>关联操作　{preview.affectedActions.join('、')}</p>}
          <p className="hint">{expired ? '预览已过期' : '有效至北京时间 ' + time(preview.expiresAt)}</p>
        </>}
        <FormActions>
          <Button variant="outline" disabled={task.pending} onClick={close}>取消</Button>
          {preview && !expired && !task.error ? <Button variant="destructive" disabled={task.pending} onClick={commit}>确认删除空组</Button>
            : <Button disabled={task.pending} onClick={inspect}>核对删除影响</Button>}
        </FormActions>
      </>}
  </Sheet>
}
