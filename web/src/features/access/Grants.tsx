import { useRef, useState } from 'react'
import { Link } from '@tanstack/react-router'
import { IconArrowLeft, IconCalendarTime, IconKey, IconPlus } from '@tabler/icons-react'
import { issuers } from '@/app/extensions'
import { api, notify, queryClient, useListDraft, usePrivateSession } from '@/app/session'
import { AccordionItem, Button, Panel, StateTag } from '@/components/ui'
import { DetailGrid, FormActions, PageHeader, Refresh } from '@/components/layout'
import { captureFocus, DataList, Empty, FilterBar, Pagination, RecordActions, SelectionBar, usePageCorrection } from '@/components/list'
import { Problem } from '@/components/Feedback'
import { ChangeOperation } from '@/gen/identity/v1/authorization_pb'
import { EffectiveState as State, GrantStatus, type Grant, type GrantSummary } from '@/gen/identity/v1/grant_pb'
import { SubjectKind } from '@/gen/identity/v1/permission_pb'
import type { Role } from '@/gen/identity/v1/role_pb'
import { UserStatus, type User } from '@/gen/identity/v1/user_pb'
import { ApiFailure, routes } from '@/lib/client'
import { ErrorReason } from '@/gen/common/v1/error_pb'
import { dateTime } from '@/lib/utils'
import { keywordSchema } from '@/lib/validation'
import { AuditTrail } from './Audits'
import { BindingSummary } from './Bindings'
import { OtherSources, useOtherSources } from './OtherSources'
import { Reason, Review, validReason, type Draft } from './Review'
import { DraftGuard, firstPage, hasDraft, Issue, Result, useFilters, useRead, useRoles, useSubmission } from './Shared'
import { instant, localTime } from './values'
import { timestampFromDate } from '@bufbuild/protobuf/wkt'

const labels: Record<State, string> = {
  [State.UNSPECIFIED]: '未知', [State.EFFECTIVE]: '生效中', [State.INCOMPLETE]: '待补配',
  [State.SCHEDULED]: '待生效', [State.INVALID_SCOPE]: '范围待修复', [State.REVOKED]: '已撤销',
  [State.SUSPENDED]: '已暂停', [State.SUBJECT_UNAVAILABLE]: '主体不可用', [State.ROLE_UNAVAILABLE]: '角色不可用',
  [State.EXPIRED]: '已过期',
}

function GrantState({ state }: { state: State }) {
  const tone = state === State.EFFECTIVE ? 'green' : state === State.SCHEDULED ? 'blue'
    : state === State.INCOMPLETE || state === State.INVALID_SCOPE ? 'amber' : 'gray'
  return <StateTag tone={tone}>{labels[state]}</StateTag>
}

type Item = Grant | GrantSummary
type Action = '暂停' | '恢复' | '撤销' | '批量撤销'
const ownGrant = (item: Item, id: string) => item.subject?.kind === SubjectKind.USER && item.subject.id === id
function period(item: Item) {
  return dateTime(item.validFrom) + ' 至 ' + (item.validUntil ? dateTime(item.validUntil) : '长期')
}

function ChangeSummary({ items }: { items: Item[] }) {
  return <div className="list-group mb-3 max-h-60 overflow-y-auto text-break">{items.map(i => <div key={i.id} className="list-group-item">
    <div>{i.subject?.label || i.subject?.id} · {i.subject?.issuer} · {i.role?.name} <GrantState state={i.effectiveState} /></div>
    <div className="text-secondary">授权 {i.id} · 版本 {String(i.version)}</div>
    <div>有效期　{period(i)}（上海时间）</div>
    {'bindings' in i ? <BindingSummary bindings={i.bindings} /> : <div>范围　{i.scopeSummary || '见授权详情'}</div>}
  </div>)}</div>
}

function GrantAction({ items: initial, action, close, saved, restore }: {
  items: Item[]; action: Action; close(): void; saved(): void; restore(): void
}) {
  const [reason, setReason] = useState('')
  const [pending, setPending] = useState(false)
  const [discard, confirmDiscard] = useState(false)
  const [items, setItems] = useState(initial)
  const [conflict, setConflict] = useState(false)
  const latest = useSubmission()
  const item = items[0]!
  const cancel = () => reason ? confirmDiscard(true) : close()
  const required = action === '暂停' ? 'identity.grant.suspend' : action === '恢复' ? 'identity.grant.resume' : 'identity.grant.revoke'
  const unavailable = items.some(i => !i.allowedActions.includes(required))
  const reload = () => latest.run(async () => {
    const refreshed = []
    for (const i of items) refreshed.push((await api(routes.getGrant, { id: i.id })).grant!)
    setItems(refreshed)
    setConflict(false)
  })
  const value = { id: item.id, change: { expectedVersion: item.version, reason: reason.trim() } }
  const batch = { items: items.map(i => ({ id: i.id, expectedVersion: i.version })), reason: reason.trim() }
  const draft: Draft = action === '暂停'
    ? { operation: ChangeOperation.SUSPEND_GRANT, input: { case: 'suspendGrant', value } }
    : action === '恢复' ? { operation: ChangeOperation.RESUME_GRANT, input: { case: 'resumeGrant', value } }
    : action === '撤销' ? { operation: ChangeOperation.REVOKE_GRANT, input: { case: 'revokeGrant', value } }
    : { operation: ChangeOperation.BATCH_REVOKE_GRANTS, input: { case: 'batchRevokeGrants', value: batch } }
  const commit = async (previewToken: string) => {
    const data = { id: value.id, change: { ...value.change, previewToken } }
    if (action === '批量撤销') {
      const { batchId, grants } = await api(routes.batchRevokeGrants, { ...batch, previewToken })
      notify(`已撤销 ${grants.length} 条授权，批次编号 ${batchId}`)
    } else {
      if (action === '暂停') await api(routes.suspendGrant, data)
      if (action === '恢复') await api(routes.resumeGrant, data)
      if (action === '撤销') await api(routes.revokeGrant, data)
      notify('授权已' + action + '，请核对更新后的有效范围')
    }
    saved()
    void queryClient.invalidateQueries()
  }
  return <Panel title={action + '授权'} busy={pending || latest.pending} onClose={cancel} onRestore={restore}>
    <DraftGuard dirty={!!reason} />
    <ChangeSummary items={items} />
    {action.includes('撤销') && <p className="alert alert-warning">撤销后无法恢复，再次授权需创建新记录。</p>}
    <Reason value={reason} change={setReason} />
    <Issue error={latest.error} />
    {items !== initial && <p className="alert alert-warning">已加载最新版本。{unavailable && '当前状态不能继续此操作，请返回重新选择。'}</p>}
    {conflict && <Button variant="link" disabled={latest.pending} onClick={reload}>加载最新版本</Button>}
    <FormActions><Button variant="outline" disabled={pending || latest.pending} onClick={cancel}>取消</Button>
      <Review key={items.map(i => String(i.version)).join('-')} draft={draft}
        disabled={unavailable || conflict || !validReason(reason)} commit={commit} onPending={setPending}
        onError={e => setConflict(e instanceof ApiFailure && e.reason === ErrorReason.VERSION_CONFLICT)}>
        <p>{action} {items.length} 条授权。事由　{reason.trim()}</p>
        <ChangeSummary items={items} />
      </Review>
    </FormActions>
    {discard && <Panel title="放弃未保存的修改？" description="离开后将清空事由。" onClose={() => confirmDiscard(false)}>
      <FormActions><Button variant="outline" onClick={() => confirmDiscard(false)}>继续编辑</Button>
        <Button variant="destructive" onClick={close}>放弃修改</Button></FormActions>
    </Panel>}
  </Panel>
}

function useAction(saved?: () => void) {
  const { revision } = usePrivateSession()
  const [view, open] = useState<{ items: Item[]; action: Action; revision: string }>()
  const restore = useRef<() => void>(undefined)
  return {
    show: (items: Item[], action: Action) => {
      restore.current = captureFocus()
      open({ items, action, revision })
    },
    panel: view && (view.action !== '批量撤销' || view.revision === revision) &&
      <GrantAction {...view} close={() => open(undefined)} restore={() => restore.current?.()}
        saved={() => { open(undefined); saved?.() }} />,
  }
}

function ScopeSummary({ summary }: { summary: string }) {
  if (!summary) return <>见授权详情</>
  if (summary.length <= 48) return <>{summary}</>
  return <AccordionItem title="各项操作范围">
    <p className="text-break mb-0">{summary}</p>
  </AccordionItem>
}

function Controls({ item, show, inList = false }: {
  item: Item; show(items: Item[], action: Action): void; inList?: boolean
}) {
  const { user } = usePrivateSession()
  const own = ownGrant(item, user.id)
  const active = item.status === GrantStatus.ACTIVE
  const revoked = item.status === GrantStatus.REVOKED
  const label = (item.subject?.label || item.subject?.id || '主体') + ' · ' + item.id
  const name = (text: string) => inList ? text + ' ' + label : undefined
  const note = item.role?.systemManaged ? <span className="text-secondary">{revoked ? '系统托管，已交接' : '系统托管，仅可通过维护命令交接'}</span>
    : own ? <span className="text-secondary">不能调整本人授权</span>
    : revoked ? undefined
    : item.effectiveState === State.EXPIRED ? <span className="text-secondary">已过期，不能延长或恢复</span>
    : !active && item.missingPermissions.length ? <span className="text-secondary">缺项无法恢复，请撤销后重新绑定</span>
    : !item.allowedActions.length ? <span className="text-secondary">仅可查看</span> : undefined
  const edit = item.allowedActions.includes('identity.grant.update') &&
    <Link className="link-primary" to="/system/grants/$id/edit" params={{ id: item.id }} aria-label={name('修改授权')}>修改授权</Link>
  const copy = item.allowedActions.includes('identity.grant.create') &&
    <Link className="link-primary" to="/system/grants/new" search={{ copyId: item.id }} aria-label={name('复制授权')}>复制授权</Link>
  const toggle = item.allowedActions.includes(active ? 'identity.grant.suspend' : 'identity.grant.resume') &&
    <Button size="sm" variant="link" aria-label={name(active ? '暂停' : '恢复')}
      onClick={() => show([item], active ? '暂停' : '恢复')}>{active ? '暂停' : '恢复'}</Button>
  const revoke = item.allowedActions.includes('identity.grant.revoke') &&
    <Button size="sm" variant="link" className="text-danger" aria-label={name('撤销')} onClick={() => show([item], '撤销')}>撤销</Button>
  if (!inList) return <div className="btn-list align-items-center">{copy}{edit}{toggle}{revoke}{note}</div>
  const more = (edit && copy) || toggle || revoke ? <>{edit && copy}{toggle}{revoke}</> : undefined
  return <RecordActions label={label} note={note} primary={edit || copy} more={more}
    detail={<Link className="link-primary" to="/system/grants/$id" params={{ id: item.id }} aria-label={name('详情')}>详情</Link>} />
}

const base = { ...firstPage, keyword: '', issuer: '', subjectId: '', roleId: '', module: '', scopeCode: '', status: '' as '' | keyof typeof GrantStatus,
  effectiveState: '' as '' | keyof typeof State, from: '', until: '', expiresBefore: '' }
type Filters = typeof base
type LinkContext = { user?: User; role?: Role }
export function LinkedGrants(context: LinkContext) {
  return <section className="space-y-4"><Grants key={contextKey(context)} {...context} /></section>
}

const contextKey = ({ user, role }: LinkContext) =>
  'identity.grants.' + (user ? 'user.' + user.id : role ? 'role.' + role.id : 'list')
const statusNames = { ACTIVE: '有效记录', SUSPENDED: '已暂停', REVOKED: '已撤销', UNSPECIFIED: '未知' }
const times = [['from', '创建自'], ['until', '创建至'], ['expiresBefore', '将在此之前到期']] as const

export function Grants({ user: target, role }: LinkContext) {
  const { user: actor, revision, permissions } = usePrivateSession()
  const canSelect = permissions.includes('identity.grant.revoke')
  const canReadRoles = permissions.includes('identity.role.read')
  const initial = { ...base, roleId: role?.id ?? '', issuer: target ? 'identity' : '', subjectId: target?.id ?? '' }
  const context = contextKey({ user: target, role })
  const [filter, change] = useFilters(context, initial)
  const [draft, set] = useListDraft(context + '.filters', filter)
  const [error, setError] = useState<{ field: keyof Filters; message: string }>()
  const [batch, select] = useListDraft<{ revision: string; values: Item[] }>(context + '.selection', { revision, values: [] })
  const selected = canSelect && batch.revision === revision ? batch.values : []
  const setSelected = (values: Item[]) => select({ revision, values })
  const { show, panel } = useAction(() => setSelected([]))
  const roles = useRoles(!role && canReadRoles)
  const { page, pageSize, keyword, issuer, subjectId, roleId, module, scopeCode, status, effectiveState, from, until, expiresBefore } = filter
  const query = useRead(routes.listGrants, { page, pageSize, keyword: keyword || undefined,
    kind: !issuer ? undefined : issuer === 'identity' ? SubjectKind.USER : SubjectKind.APPLICATION,
    issuer: issuer || undefined, subjectId: subjectId || undefined, roleId: roleId || undefined,
    module: module || undefined, scopeCode: scopeCode || undefined, status: status ? GrantStatus[status] : undefined,
    effectiveState: effectiveState ? State[effectiveState] : undefined,
    from: instant(from), until: instant(until), expiresBefore: instant(expiresBefore),
  })
  usePageCorrection(page, pageSize, !query.isFetching && query.isSuccess ? query.data.total : undefined, change)
  const apply = (v: Filters) => {
    const parsed = keywordSchema.safeParse(v.keyword)
    if (!parsed.success) { setError({ field: 'keyword', message: parsed.error.issues[0]!.message }); return }
    const start = instant(v.from), end = instant(v.until)
    if (start && end && end.seconds <= start.seconds) {
      setError({ field: 'until', message: '创建截止时间须晚于开始时间。' })
      return
    }
    const next = { ...v, keyword: parsed.data, pageSize, page: 1 }
    setError(undefined); setSelected([]); set(next); change(next)
  }
  const remove = (patch: Partial<Filters>) => () => {
    setError(undefined)
    setSelected([])
    set({ ...draft, ...patch })
    change(patch)
  }
  const active = [
    ...(keyword ? [{ label: '关键词 ' + keyword, clear: remove({ keyword: '' }) }] : []),
    ...(roleId ? [{ label: '角色 ' + (role?.name || roles.data?.find(r => r.id === roleId)?.name || roleId),
      clear: role ? undefined : remove({ roleId: '' }) }] : []),
    ...(issuer || subjectId ? [{ label: '主体 ' + [target?.displayName || issuer, subjectId].filter(Boolean).join(' / '),
      clear: target ? undefined : remove({ issuer: '', subjectId: '' }) }] : []),
    ...(effectiveState ? [{ label: labels[State[effectiveState]], clear: remove({ effectiveState: '' }) }] : []),
    ...(status ? [{ label: statusNames[status], clear: remove({ status: '' }) }] : []),
    ...(module ? [{ label: '模块 ' + module, clear: remove({ module: '' }) }] : []),
    ...(scopeCode ? [{ label: '范围 ' + scopeCode, clear: remove({ scopeCode: '' }) }] : []),
    ...times.flatMap(([key, title]) => filter[key] ? [{ label: title + ' ' + filter[key].replace('T', ' '), clear: remove({ [key]: '' }) }] : []),
  ]
  const canAdd = permissions.includes('identity.grant.create') &&
    (!target || (target.id !== actor.id && target.passwordSet && target.status === UserStatus.ENABLED)) &&
    (!role || role.allowedActions.includes('identity.grant.create'))
  const link = target ? { subjectId: target.id } : role ? { roleId: role.id } : {}
  const embedded = !!(target || role)
  const selectedIds = new Set(selected.map(item => item.id))
  const selection = (g: GrantSummary) => {
    const checked = selectedIds.has(g.id)
    const reason = ownGrant(g, actor.id) ? '本人授权' : g.status === GrantStatus.REVOKED ? '授权已撤销'
      : !g.allowedActions.includes('identity.grant.revoke') ? '无权撤销此项授权'
      : !checked && selected.length >= 50 ? '已选满 50 条' : ''
    return <label className="form-check-single">
      <input className="form-check-input" aria-label={'选择授权 ' + g.id} aria-description={reason || undefined} type="checkbox" checked={checked} disabled={!!reason}
        onChange={() => setSelected(checked ? selected.filter(v => v.id !== g.id) : [...selected, g])} />
    </label>
  }
  const header = <PageHeader title={embedded ? '关联授权' : '授权管理'} embedded={embedded}>
    <Refresh query={query} />
    {canAdd && <Button asChild><Link to="/system/grants/new" search={link}><IconPlus className="icon" />新增授权</Link></Button>}
  </PageHeader>
  return <>
    {!embedded && header}
    <section className="card" aria-label="授权列表">
      {embedded && header}
      <FilterBar active={active} pending={hasDraft(filter, draft)} onApply={() => apply(draft)} onReset={() => apply(initial)}
        error={error?.message}
        search={<label><span className="form-label">关键词</span>
          <input className={error?.field === 'keyword' ? 'form-control is-invalid' : 'form-control'} type="search" autoComplete="off" placeholder="搜索授权" value={draft.keyword}
            aria-invalid={error?.field === 'keyword'} onChange={e => { setError(undefined); set({ ...draft, keyword: e.target.value }) }} /></label>}
        extra={<>
          <label><span className="form-label">授权状态</span>
            <select className="form-select" value={draft.status} onChange={e => set({ ...draft, status: e.target.value as Filters['status'] })}>
              <option value="">全部状态</option><option value="ACTIVE">有效记录</option><option value="SUSPENDED">已暂停</option><option value="REVOKED">已撤销</option>
            </select>
          </label>
          {!target && <>
            <label><span className="form-label">主体提供方</span>
              <select className="form-select" value={draft.issuer} onChange={e => set({ ...draft, issuer: e.target.value, subjectId: '' })}>
                <option value="">全部</option><option value="identity">用户</option>{issuers().map(x => <option key={x}>{x}</option>)}
              </select>
            </label>
            <label><span className="form-label">主体 ID</span>
              <input className="form-control" value={draft.subjectId} onChange={e => set({ ...draft, subjectId: e.target.value, issuer: draft.issuer || 'identity' })} /></label>
          </>}
          <label><span className="form-label">模块</span>
            <input className="form-control" value={draft.module} onChange={e => set({ ...draft, module: e.target.value })} /></label>
          <label><span className="form-label">范围代码</span>
            <input className="form-control" value={draft.scopeCode} onChange={e => set({ ...draft, scopeCode: e.target.value })} /></label>
          {times.map(([key, label]) => <label key={key}><span className="form-label">{label}（上海时间）</span>
            <input className={error?.field === key ? 'form-control is-invalid' : 'form-control'} type="datetime-local" step="1" value={draft[key]}
              aria-invalid={error?.field === key} onChange={e => { setError(undefined); set({ ...draft, [key]: e.target.value }) }} /></label>)}
          <div className="btn-list col-span-full">
            <Button variant="link" onClick={() => apply({ ...draft, effectiveState: 'INCOMPLETE' })}>待补配</Button>
            <Button variant="link" onClick={() => apply({ ...draft, expiresBefore: localTime(timestampFromDate(new Date(Date.now() + 604800000))) })}><IconCalendarTime className="icon" />七天内到期</Button>
          </div>
        </>}>
        {!role && canReadRoles && <label><span className="form-label">角色</span>
          <select className="form-select" value={draft.roleId} onChange={e => set({ ...draft, roleId: e.target.value })}>
            <option value="">全部角色</option>{roles.data?.map(r => <option key={r.id} value={r.id}>{r.name}</option>)}
          </select>
        </label>}
        <label><span className="form-label">生效情况</span>
          <select className="form-select" value={draft.effectiveState} onChange={e => set({ ...draft, effectiveState: e.target.value as Filters['effectiveState'] })}>
            <option value="">所有情况</option>{Object.entries(State).map(([name, n]) => n !== State.UNSPECIFIED &&
              <option key={name} value={name}>{labels[n]}</option>)}
          </select>
        </label>
      </FilterBar>
      <Problem error={roles.error} onRetry={() => roles.refetch()} />
      {canSelect && <SelectionBar count={selected.length} limit={50} onClear={() => setSelected([])}
        pageCount={query.data?.grants.filter(g => selectedIds.has(g.id)).length ?? 0}
        selected={<ChangeSummary items={selected} />}>
        {selected.length >= 50 && <span className="text-secondary">已选满 50 条，请取消部分选择再添加。</span>}
        <Button variant="outline" onClick={() => show(selected, '批量撤销')}>批量撤销（{selected.length}）</Button>
      </SelectionBar>}
      <Result query={query}>{data => <>
        <DataList<GrantSummary> label="授权列表" records={data.grants} recordKey={g => g.id}
          empty={<Empty total={data.total} noun="授权" filtered={active.some(f => f.clear)} />}
          selection={canSelect ? selection : undefined} actions={g => <Controls item={g} show={show} inList />}
          fields={[
            { key: 'subject', label: '主体', kind: 'identity', group: '主体与角色', width: 164, render: g => <>
              <Link className="link-primary" to="/system/grants/$id" params={{ id: g.id }}>{g.subject?.label || g.subject?.id}</Link>
              {g.subject?.issuer && g.subject.issuer !== 'identity' && <div className="text-secondary">{g.subject.issuer}</div>}
            </> },
            { key: 'role', label: '来源角色', group: '主体与角色', width: 128, render: g => g.role?.name },
            { key: 'state', label: '生效情况', kind: 'status', width: 128, render: g => <>
              <GrantState state={g.effectiveState} />
              {g.causes.length > 0 && <div className="text-secondary">{g.causes.join('、')}</div>}
            </> },
            { key: 'scope', label: '范围', width: 145, compactDetail: true, render: g => <ScopeSummary summary={g.scopeSummary} /> },
            { key: 'period', label: '有效期（上海时间）', width: 148, render: period },
          ]} />
        <Pagination page={page} pageSize={pageSize} total={data.total} change={change} />
      </>}</Result>
    </section>
    {panel}
  </>
}

export function GrantDetail({ id }: { id: string }) {
  const query = useRead(routes.getGrant, { id })
  const others = useOtherSources(query.data?.grant)
  const { show, panel } = useAction()
  const { permissions } = usePrivateSession()
  return <>
    <Link className="link-primary d-inline-flex align-items-center gap-2" to="/system/grants"><IconArrowLeft className="icon" />返回授权列表</Link>
    <PageHeader title="授权详情"><Refresh query={{
      isFetching: query.isFetching || others.query.isFetching,
      refetch: () => {
        if (others.enabled) void others.query.refetch()
        return query.refetch()
      },
    }} /></PageHeader>
    <Result query={query}>{data => {
      const g = data.grant!
      return <>
        <section className="card">
          <div className="card-header flex-wrap justify-content-between gap-3">
            <h2 className="card-title text-break"><IconKey className="icon me-2" />{g.subject?.label} · {g.role?.name}</h2>
            <Controls item={g} show={show} />
          </div>
          <div className="card-body text-break">
            <DetailGrid>
              <div className="datagrid-item"><dt className="datagrid-title">生效情况</dt><dd className="datagrid-content"><GrantState state={g.effectiveState} /> {g.causes.join('、')}</dd></div>
              <div className="datagrid-item"><dt className="datagrid-title">主体</dt><dd className="datagrid-content">{g.subject?.issuer} / {g.subject?.id}</dd></div>
              <div className="datagrid-item"><dt className="datagrid-title">授权 ID</dt><dd className="datagrid-content">{g.id} · 版本 {String(g.version)}</dd></div>
              <div className="datagrid-item"><dt className="datagrid-title">有效期（上海时间）</dt><dd className="datagrid-content">{period(g)}</dd></div>
              <div className="datagrid-item"><dt className="datagrid-title">已确认角色版本 / 当前版本</dt><dd className="datagrid-content">{String(g.acceptedRoleVersion)} / {String(g.currentRoleVersion)}</dd></div>
              <div className="datagrid-item"><dt className="datagrid-title">创建人</dt><dd className="datagrid-content">{g.createdBy || '系统'}　{dateTime(g.createdAt)}（上海时间）</dd></div>
              {g.revokedAt && <div className="datagrid-item"><dt className="datagrid-title">撤销人</dt><dd className="datagrid-content">{g.revokedBy}　{dateTime(g.revokedAt)}（上海时间）</dd></div>}
              <div className="datagrid-item col-span-full"><dt className="datagrid-title">事由</dt><dd className="datagrid-content">{g.remark || '无'}</dd></div>
            </DetailGrid>
          </div>
          <div className="card-body">
            {!!g.missingPermissions.length && <p className="alert alert-warning">待补配　{g.missingPermissions.join('、')}。{g.status === GrantStatus.ACTIVE ? '请重新确认整条授权。' : '暂停或撤销的授权不可补配。'}</p>}
            <BindingSummary bindings={g.bindings} />
          </div>
          {g.subject?.kind === SubjectKind.USER && permissions.includes('identity.user.read') && <div className="card-footer">
            <Link className="link-primary" to="/system/users/$id" params={{ id: g.subject.id }}>查看主体其他授权及实际权限</Link>
          </div>}
        </section>
        <OtherSources grant={g} result={others} />
        {permissions.includes('identity.audit.authorization.read') && <AuditTrail targetId={id} targetType="GRANT" />}
      </>
    }}</Result>
    {panel}
  </>
}
