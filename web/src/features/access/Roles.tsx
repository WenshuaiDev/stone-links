import { useEffect, useRef, useState } from 'react'
import { Link, useNavigate } from '@tanstack/react-router'
import { z } from 'zod'
import { IconArrowLeft, IconLock, IconPlus, IconShieldCheck } from '@tabler/icons-react'
import { api, notify, queryClient, useCan, useListDraft } from '@/app/session'
import { Button, Panel, StateTag } from '@/components/ui'
import { FormActions, FormGrid, PageHeader, Refresh } from '@/components/layout'
import { captureFocus, DataList, Empty, FilterBar, Pagination, RecordActions, usePageCorrection } from '@/components/list'
import { Field } from '@/components/Field'
import { ChangeOperation } from '@/gen/identity/v1/authorization_pb'
import { PermissionStatus, RiskLevel, type Permission } from '@/gen/identity/v1/permission_pb'
import { RoleType, RoleStatus, type Role } from '@/gen/identity/v1/role_pb'
import { ApiFailure, routes } from '@/lib/client'
import { ErrorReason } from '@/gen/common/v1/error_pb'
import { dateTime } from '@/lib/utils'
import { keywordSchema } from '@/lib/validation'
import { AuditTrail } from './Audits'
import { LinkedGrants } from './Grants'
import { AccessTabs, DraftGuard, firstPage, Issue, Result, useDirectory, useFilters, useRead, useSubmission } from './Shared'
import { Reason, Review, validReason, type Draft } from './Review'

const roleFields = z.object({
  name: z.string().refine(v => !/[\p{Cc}\p{Cs}\p{Zl}\p{Zp}]/u.test(v), '角色名不可包含控制字符')
    .transform(v => v.normalize('NFC').trim().replace(/\s+/gu, ' '))
    .refine(v => [...v].length <= 64 && /[\p{L}\p{N}\p{P}\p{S}]/u.test(v), '请输入 1–64 个字符的角色名'),
  description: z.string().refine(v => !/[\p{Cc}\p{Cs}\p{Zl}\p{Zp}]/u.test(v) && [...v].length <= 256, '说明不能超过 256 个字符，不能包含控制字符'),
})

const roleType = (role: Role) => role.systemManaged ? '系统托管' : role.type === RoleType.CUSTOM ? '自定义' : '系统内置'
const roleStatus = (role: Role) => role.status === RoleStatus.ENABLED ? '已启用' : '已停用'
type Mode = 'new' | 'edit' | 'copy' | 'enable' | 'disable' | 'delete'
const titles: Record<Mode, string> = { new: '新增角色', edit: '编辑角色', copy: '复制角色', enable: '启用角色', disable: '停用角色', delete: '删除角色' }

function useRolePanel(detail = false) {
  const [view, open] = useState<{ mode: Mode; role?: Role }>()
  const restore = useRef<() => void>(undefined)
  const navigate = useNavigate()
  const canRead = useCan('identity.role.read')
  const show = (mode: Mode, role?: Role) => {
    restore.current = captureFocus()
    open({ mode, role })
  }
  const saved = async (message: string, id?: string) => {
    open(undefined)
    notify(message)
    if (id && canRead) await navigate({ to: '/system/roles/$id', params: { id }, ignoreBlocker: true })
    if (detail && view?.mode === 'delete') await navigate({ to: '/system/roles', ignoreBlocker: true })
    await queryClient.invalidateQueries()
  }
  return { show, panel: view && <RolePanel {...view} saved={saved} close={() => open(undefined)} restore={() => restore.current?.()} /> }
}

function RolePanel({ mode, role, close, restore, saved }: {
  mode: Mode; role?: Role; close(): void; restore(): void; saved(message: string, id?: string): Promise<void>
}) {
  const edit = mode === 'edit', copy = mode === 'copy', info = edit || copy || mode === 'new'
  const [name, setName] = useState(edit ? role!.name : '')
  const [desc, setDesc] = useState(edit ? role!.description : '')
  const [reason, setReason] = useState('')
  const [discard, setDiscard] = useState(false)
  const [pending, setPending] = useState(false)
  const [version, setVersion] = useState(role?.version ?? 1n)
  const [latest, setLatest] = useState<Role>()
  const [validation, setValidation] = useState<{ field: string; message: string }>()
  const nameInput = useRef<HTMLInputElement>(null)
  const descInput = useRef<HTMLInputElement>(null)
  const save = useSubmission()
  const [stale, setStale] = useState(false)
  const conflict = stale || (save.error instanceof ApiFailure && save.error.reason === ErrorReason.VERSION_CONFLICT)
  const source = useRead(routes.getRolePermissions, { id: role?.id }, copy)
  const dirty = !!reason || name !== (edit ? role!.name : '') || desc !== (edit ? role!.description : '')
  const onClose = () => dirty ? setDiscard(true) : close()
  const submit = () => save.run(async () => {
    if (conflict) return
    const parsed = roleFields.safeParse({ name, description: desc })
    if (!parsed.success) {
      const issue = parsed.error.issues[0]!
      const field = String(issue.path[0])
      setValidation({ field, message: issue.message })
      ;(field === 'name' ? nameInput : descInput).current?.focus()
      return
    }
    setValidation(undefined)
    if (mode === 'new') {
      const result = await api(routes.createRole, parsed.data)
      await saved('角色已创建', result.role!.id)
    } else if (copy) {
      const result = await api(routes.copyRole, { id: role!.id, change: { expectedVersion: version, name: parsed.data.name } })
      await saved('副本已创建，当前为停用状态', result.role!.id)
    } else {
      const change = { expectedVersion: version,
        name: parsed.data.name !== role!.name ? parsed.data.name : undefined,
        description: desc !== role!.description ? desc : undefined,
      }
      if (change.name === undefined && change.description === undefined) { setValidation({ field: 'name', message: '请先修改资料' }); return }
      await api(routes.updateRole, { id: role!.id, change })
      await saved('角色资料已保存')
    }
  })
  const value = { id: role?.id, change: { expectedVersion: version, reason: reason.trim() } }
  const draft: Draft = mode === 'enable'
    ? { operation: ChangeOperation.ENABLE_ROLE, input: { case: 'enableRole', value } }
    : mode === 'delete' ? { operation: ChangeOperation.DELETE_ROLE, input: { case: 'deleteRole', value } }
    : { operation: ChangeOperation.DISABLE_ROLE, input: { case: 'disableRole', value } }
  const transition = async (previewToken: string) => {
    const data = { id: role!.id, change: { ...value.change, previewToken } }
    if (mode === 'delete') await api(routes.deleteRole, data)
    else if (mode === 'disable') await api(routes.disableRole, data)
    else await api(routes.enableRole, data)
    await saved(titles[mode] + '成功')
  }
  const reload = role && (conflict || !!save.error) && !save.unknown && <Button variant="link" disabled={save.pending} onClick={() => save.run(async () => {
    const fresh = (await api(routes.getRole, { id: role.id })).role!
    setLatest(fresh); setVersion(fresh.version); setStale(false)
    if (copy) await source.refetch()
  })}>加载最新版本</Button>
  return <Panel title={titles[mode]} description={role ? role.name + ' · 版本 ' + String(version) : '新角色默认启用，初始无权限。'}
    drawer={info} busy={save.pending || pending} onClose={onClose} onRestore={restore}>
    <DraftGuard dirty={dirty} />
    {info ? <form onSubmit={e => { e.preventDefault(); void submit() }}>
      {copy && <Result query={source}>{data => <div className="alert alert-warning">
        <p>副本初始停用，不复制成员、范围和历史。</p>
        <p>复制权限　{data.permissions.map(p => p.name).join('、') || '无'}</p>
        {!!data.retiredCodes.length && <p>存在已退役权限，请先在来源角色中移除。</p>}
      </div>}</Result>}
      <Field label="角色名称" ref={nameInput} autoComplete="off" value={name} error={validation?.field === 'name' ? validation.message : undefined}
        onChange={e => { setName(e.target.value); setValidation(undefined) }} required />
      {!copy && <Field label="角色说明" ref={descInput} value={desc} error={validation?.field === 'description' ? validation.message : undefined}
        onChange={e => { setDesc(e.target.value); setValidation(undefined) }} placeholder="选填，最多 256 个字符" />}
      <Issue error={save.error} />
      {latest && <p className="alert alert-warning">最新版本 {String(latest.version)} · {latest.name} · {latest.description || '无说明'}。请核对后再次保存。</p>}
      {reload}
      <FormActions>
        <Button variant="outline" onClick={onClose}>取消</Button>
        <Button type="submit" disabled={conflict || save.pending || save.unknown || (copy && (!source.data || !!source.data.retiredCodes.length))}>保存角色</Button>
      </FormActions>
    </form> : <>
      <p className="alert alert-warning mb-4">{mode === 'disable' ? '该角色下所有授权将暂停生效，授权记录保留。' :
        mode === 'enable' ? '仅恢复仍有效且范围可用的授权。' : '仅可删除无历史授权的停用角色，删除后不能再使用原名。'}</p>
      <Reason value={reason} change={setReason} />
      <Issue error={save.error} />
      {latest && <p className="alert alert-warning">最新版本 {String(latest.version)} · {latest.name} · {roleStatus(latest)}，请重新核对影响。</p>}
      {reload}
      <FormActions>
        <Button variant="outline" onClick={onClose}>取消</Button>
        <Review key={String(version)} draft={draft} disabled={conflict || !validReason(reason)} commit={transition} onPending={setPending}
          onError={e => setStale(e instanceof ApiFailure && e.reason === ErrorReason.VERSION_CONFLICT)}>
          {titles[mode]}　{latest?.name ?? role!.name}
        </Review>
      </FormActions>
    </>}
    {discard && <Panel title="放弃未保存的修改？" onClose={() => setDiscard(false)}>
      <FormActions><Button variant="outline" onClick={() => setDiscard(false)}>继续编辑</Button><Button variant="destructive" onClick={close}>放弃修改</Button></FormActions>
    </Panel>}
  </Panel>
}

const operation: Record<Mode, string> = {
  new: 'create', copy: 'copy', edit: 'update', enable: 'enable', disable: 'disable', delete: 'delete',
}

function RoleActions({ role, show, inList = false }: {
  role: Role; show: (mode: Mode, role: Role) => void; inList?: boolean
}) {
  const builtIn = role.type === RoleType.BUILTIN
  const modes: Mode[] = builtIn ? [] : ['edit', 'copy', ...(role.status === RoleStatus.ENABLED ? ['disable' as const] : ['enable' as const, 'delete' as const])]
  const allowed = modes.filter(mode => role.allowedActions.includes('identity.role.' + operation[mode]))
  const label = role.name + ' · ' + role.id
  const action = (mode: Mode) => <Button key={mode} variant="link" size="sm"
    aria-label={inList ? titles[mode] + ' ' + label : undefined}
    className={mode === 'delete' ? 'text-danger' : ''} onClick={() => show(mode, role)}>{titles[mode]}</Button>
  const note = builtIn && <span className="text-secondary d-inline-flex align-items-center gap-1"><IconLock className="icon icon-sm" />系统保护</span>
  if (!inList) return <div className="btn-list align-items-center">{note}{allowed.map(action)}</div>
  const secondary = allowed.filter(mode => mode !== 'edit')
  return <RecordActions label={label} note={note}
    detail={<Link className="link-primary" to="/system/roles/$id" params={{ id: role.id }} aria-label={'详情 ' + label}>详情</Link>}
    primary={allowed.includes('edit') && action('edit')}
    more={!!secondary.length && secondary.map(action)} />
}

const initial = { ...firstPage, keyword: '', status: '' as '' | 'ENABLED' | 'DISABLED', type: '' as '' | 'BUILTIN' | 'CUSTOM' }
export function NewRole() {
  const { show, panel } = useRolePanel()
  return <>
    <PageHeader title="新增角色" />
    <section className="card">
      <div className="empty">
        <div className="empty-icon"><IconShieldCheck className="icon" aria-hidden="true" /></div>
        <div className="empty-action"><Button onClick={() => show('new')}><IconPlus className="icon" />新增角色</Button></div>
      </div>
    </section>
    {panel}
  </>
}

export function Roles() {
  const canCreate = useCan('identity.role.create')
  const [filter, change] = useFilters('identity.roles.list', initial)
  const [keyword, setKeyword] = useListDraft('identity.roles.list.keyword', filter.keyword)
  const [invalid, setInvalid] = useState(false)
  const { page, pageSize, status, type } = filter
  const query = useRead(routes.listRoles, {
    page, pageSize, keyword: filter.keyword || undefined, status: status ? RoleStatus[status] : undefined, type: type ? RoleType[type] : undefined,
  })
  const { show, panel } = useRolePanel()
  usePageCorrection(page, pageSize, !query.isFetching && query.isSuccess ? query.data.total : undefined, change)
  const apply = () => {
    const result = keywordSchema.safeParse(keyword)
    setInvalid(!result.success)
    if (result.success) { setKeyword(result.data); change({ keyword: result.data }) }
  }
  const clearKeyword = () => { setInvalid(false); setKeyword(''); change({ keyword: '' }) }
  const active = [
    ...(filter.keyword ? [{ label: '角色名称 ' + filter.keyword, clear: clearKeyword }] : []),
    ...(type ? [{ label: type === 'BUILTIN' ? '系统内置' : '自定义', clear: () => change({ type: '' }) }] : []),
    ...(status ? [{ label: status === 'ENABLED' ? '已启用' : '已停用', clear: () => change({ status: '' }) }] : []),
  ]
  return <>
    <PageHeader title="角色管理">
      <Refresh query={query} />
      {canCreate && <Button onClick={() => show('new')}><IconPlus className="icon" />新增角色</Button>}
    </PageHeader>
    <section className="card" aria-label="角色列表">
      <FilterBar active={active} pending={filter.keyword !== keyword} onApply={apply}
        onReset={() => { change(initial); setKeyword(''); setInvalid(false) }}
        error={invalid ? '关键词最多 64 个字符，不能包含控制字符。' : ''}
        search={<label><span className="form-label">角色名称</span>
          <input className={invalid ? 'form-control is-invalid' : 'form-control'} type="search" autoComplete="off" value={keyword} aria-invalid={invalid} placeholder="搜索角色"
            onChange={e => { setKeyword(e.target.value); setInvalid(false) }} /></label>}>
        <label><span className="form-label">角色类型</span>
          <select className="form-select" value={type} onChange={e => change({ type: e.target.value as typeof type })}>
            <option value="">全部类型</option><option value="BUILTIN">系统内置</option><option value="CUSTOM">自定义</option>
          </select>
        </label>
        <label><span className="form-label">角色状态</span>
          <select className="form-select" value={status} onChange={e => change({ status: e.target.value as typeof status })}>
            <option value="">全部状态</option><option value="ENABLED">已启用</option><option value="DISABLED">已停用</option>
          </select>
        </label>
      </FilterBar>
      <Result query={query}>{data => <>
        <DataList label="角色列表" records={data.roles} recordKey={role => role.id}
          empty={<Empty total={data.total} noun="角色" filtered={!!active.length} />}
          actions={role => <RoleActions role={role} show={show} inList />}
          fields={[
            { key: 'name', label: '角色名称', kind: 'identity', group: '角色', width: 172, render: role =>
              <Link className="link-primary d-inline-flex align-items-center gap-2" to="/system/roles/$id" params={{ id: role.id }}>
                <IconShieldCheck className="icon flex-shrink-0" aria-hidden="true" /><span className="text-break">{role.name}</span>
              </Link> },
            { key: 'type', label: '类型', kind: 'subtitle', group: '角色', width: 110, render: role =>
              <span className={'badge ' + (role.type === RoleType.BUILTIN ? 'bg-blue-lt' : 'bg-purple-lt')}>{roleType(role)}</span> },
            { key: 'permissions', label: '权限数', group: '权限与关联', width: 76, render: role => role.permissionCount },
            { key: 'subjects', label: '关联主体', group: '权限与关联', width: 92, render: role => String(role.subjectCount) },
            { key: 'grants', label: '授权数', group: '权限与关联', width: 76, render: role => String(role.grantCount) },
            { key: 'status', label: '状态', kind: 'status', width: 98, render: role =>
              <StateTag tone={role.status === RoleStatus.ENABLED ? 'green' : 'gray'}>{roleStatus(role)}</StateTag> },
            { key: 'updated', label: '最近修改（上海时间）', kind: 'secondary', width: 144, render: role => dateTime(role.updatedAt) },
          ]} />
        <Pagination page={page} pageSize={pageSize} total={data.total} change={change} />
      </>}</Result>
    </section>
    {panel}
  </>
}

function sources(p: Permission) {
  return p.conditionalDependencies.filter(d => d.scopeCode).map(d => d.permissionCode)
}

export function missingEntrance(p: Permission, selected: Set<string>) {
  const alternatives = sources(p)
  return alternatives.length > 0 && !alternatives.some(code => selected.has(code))
}

export function linkedSelection(selected: string[], code: string, permissions: Permission[]) {
  const selectedSet = new Set(selected)
  const rules = new Map(permissions.map(p => [p.code, p]))
  const remove = selectedSet.has(code)
  const affected = new Set([code])
  function visit(item: string) {
    const related = remove ? permissions.filter(p => {
      if (!selectedSet.has(p.code)) return false
      const alternatives = sources(p)
      return p.dependencies.includes(item) || (alternatives.includes(item) &&
        !alternatives.some(parent => selectedSet.has(parent) && !affected.has(parent)))
    }).map(p => p.code)
      : rules.get(item)?.dependencies ?? []
    for (const dep of related) {
      if (affected.has(dep)) continue
      affected.add(dep)
      visit(dep)
    }
  }
  visit(code)
  const next = new Set(selected)
  for (const item of affected) {
    if (remove) next.delete(item)
    else if (rules.has(item)) next.add(item)
  }
  return { remove, next: [...next], extra: [...affected].filter(x => x !== code && selectedSet.has(x) === remove) }
}

// Keep only the operator's draft across background reads. Fresh descriptions,
// current selections and the target version still come from the server.
function usePermissionDraft() {
  const [draft, set] = useState<{ codes: string[]; version: bigint }>()
  const [reason, setReason] = useState('')
  const [saved, setSaved] = useState<Pick<Role, 'id' | 'version'>>()
  return { draft, set, reason, setReason, saved, setSaved }
}
function PermissionEditor({ id, role, current, retired, reload, form }: {
  id: string; role: Role; current: Permission[]; retired: string[]; reload(): void
  form: ReturnType<typeof usePermissionDraft>
}) {
  const directory = useDirectory()
  const editable = role.allowedActions.includes('identity.role.configure')
  const manageProtected = useCan('identity.grant.manage_protected')
  const { draft, set, reason, setReason, saved, setSaved } = form
  // A permission write advances the session revision and remounts this editor.
  // Announce completion only after the committed version and directory are back.
  useEffect(() => {
    if (saved?.id !== id || role.version < saved.version || !directory.isSuccess || directory.isFetching) return
    setSaved(undefined)
    notify(role.version === saved.version ? '功能权限已更新' : '功能权限已更新，角色已有后续变更')
  }, [id, role.version, saved, setSaved, directory.isSuccess, directory.isFetching])
  const [pending, setPending] = useState<ReturnType<typeof linkedSelection>>()
  const [search, setSearch] = useState('')
  const [module, setModule] = useState('')
  const [only, setOnly] = useState(false)
  const codes = draft?.codes ?? current.map(p => p.code)
  const version = draft?.version ?? role.version
  const changed = version !== role.version
  const permissions = directory.data ?? []
  const name = (code: string) => permissions.find(p => p.code === code)?.name ?? code
  const toggle = (code: string) => {
    const next = linkedSelection(codes, code, permissions)
    if (next.extra.length) setPending(next)
    else set({ codes: next.next, version })
  }
  const selected = new Set(codes)
  const incomplete = permissions.filter(p => selected.has(p.code) && missingEntrance(p, selected))
  const groupFor = (p: Permission) => p.groupName ? p.module + ' · ' + p.groupName : p.module
  const shown = permissions.filter(p => (!only || selected.has(p.code)) && (!module || p.module === module)
    && [p.code, p.name, p.module, p.description].some(f => f.toLowerCase().includes(search.toLowerCase())))
  const added = codes.filter(c => !current.some(p => p.code === c))
  const removed = current.filter(p => !selected.has(p.code)).map(p => p.code)
  const change = { expectedVersion: version, permissionCodes: codes, reason: reason.trim() }
  return <section className="card" aria-label="功能权限">
    <div className="card-header flex-wrap justify-content-between gap-3">
      <h2 className="card-title">功能权限 · 已选 {codes.length} 项</h2>
      <label className="form-check mb-0">
        <input className="form-check-input" type="checkbox" checked={only} onChange={e => setOnly(e.target.checked)} />
        <span className="form-check-label">只看已选</span>
      </label>
    </div>
    <div className="card-body space-y-4">
      <FormGrid>
        <input className="form-control" aria-label="搜索权限" type="search" value={search} onChange={e => setSearch(e.target.value.trim())} placeholder="搜索权限名称、模块或代码" />
        <select className="form-select" aria-label="权限模块" value={module} onChange={e => setModule(e.target.value)}>
          <option value="">全部模块</option>{[...new Set(permissions.map(p => p.module))].map(m => <option key={m}>{m}</option>)}
        </select>
      </FormGrid>
      {role.systemManaged && <p className="alert alert-info">新增模块后自动同步全部用户权限和完整数据范围。</p>}
      {!editable && !role.systemManaged && <p className="alert alert-info">{role.type === RoleType.BUILTIN ? '系统内置角色只可查看。' : '该角色只读。'}</p>}
      {editable && !manageProtected && <p className="alert alert-info">你无权配置受保护的操作。</p>}
      {!!retired.length && <p className="alert alert-warning">失效权限　{retired.join('、')}。
        {role.systemManaged ? '以上权限已随目录停用，无需手动调整授权。' : editable ? '保存当前有效权限后重新配置关联授权。' : '请联系角色维护人员核对授权。'}
      </p>}
      <Result query={directory}>{() => <div className="space-y-5">
        {[...new Set(shown.map(groupFor))].map(group => <fieldset key={group}>
          <legend className="form-label">{group === 'identity' ? '后台管理' : group}</legend>
          <FormGrid>
            {shown.filter(p => groupFor(p) === group).map(p => <label className="form-check mb-0 text-break" key={p.code}>
              <input className="form-check-input" type="checkbox" aria-label={p.code} disabled={!editable || (p.riskLevel === RiskLevel.PROTECTED && !manageProtected) || p.status !== PermissionStatus.ACTIVE}
                checked={selected.has(p.code)} onChange={() => toggle(p.code)} />
              <span className="form-check-label min-w-0">
                <span className="fw-medium">{p.name}</span>
                {p.riskLevel === RiskLevel.PROTECTED ? <span className="badge bg-orange-lt ms-2">受保护</span> :
                  p.riskLevel !== RiskLevel.NORMAL && <span className="badge bg-red-lt ms-2">高风险</span>}
                <span className="form-check-description">{p.code} · {p.scopeRequired ? (role.systemManaged && selected.has(p.code) ? '完整范围' : '需配置范围') : '全局操作'}</span>
                {p.description && p.description !== p.name && <span className="d-block">{p.description}</span>}
                {!!p.dependencies.length && <span className="d-block">依赖 {p.dependencies.map(name).join('、')}</span>}
                {!!sources(p).length && <span className="d-block">同一授权至少选择一个入口　{sources(p).map(name).join(' 或 ')}</span>}
                {p.conditionalDependencies.filter(d => d.purpose).map(d =>
                  <span key={d.permissionCode} className="d-block">{d.purpose}时，同一授权另需{name(d.permissionCode)}</span>)}
              </span>
            </label>)}
          </FormGrid>
        </fieldset>)}
        {!shown.length && <p className="text-secondary">没有匹配的权限</p>}
      </div>}</Result>
      {editable && <>
        {(!!added.length || !!removed.length) && <p className="alert alert-warning">新增操作需逐条补配授权。移除后立即失效，重新添加也不会自动恢复。</p>}
        {!!incomplete.length && <p role="alert" className="alert alert-warning">请为{incomplete.map(p => p.name).join('、')}选择至少一个入口权限。</p>}
        {codes.length > 100 && <p className="alert alert-warning">每个角色最多 100 项权限。</p>}
        {changed && <p className="alert alert-warning">角色已更新至版本 {String(role.version)}。请核对新增、移除列表，再选择沿用草稿或重新配置。
          <Button variant="link" onClick={() => set({ codes, version: role.version })}>确认沿用草稿</Button></p>}
        <Reason value={reason} change={setReason} />
        <div className="d-flex align-items-center flex-wrap justify-content-between gap-3">
          <div>新增 {added.length} 项　移除 {removed.length} 项</div>
          <div className="btn-list">
            <Button variant="outline" onClick={() => { set(undefined); setReason(''); reload() }}>重读角色</Button>
            <Review disabled={changed || !validReason(reason) || incomplete.length > 0 || codes.length > 100 || (!added.length && !removed.length && !retired.length)}
              draft={{ operation: ChangeOperation.SET_ROLE_PERMISSIONS, input: { case: 'setRolePermissions', value: { id, change } } }}
              onError={reload} commit={async previewToken => {
                const result = await api(routes.setRolePermissions, { id, change: { ...change, previewToken } })
                // The session refresh will fetch this role under its new revision.
                // Refetching now would race it with a read under the old revision.
                set(undefined); setReason(''); setSaved({ id, version: result.role!.version })
              }}>
              <p>角色　{role.name}</p>
              <p>新增　{added.map(name).join('、') || '无'}</p>
              <p>移除　{removed.map(name).join('、') || '无'}</p>
              {!codes.length && <p className="alert alert-warning">将移除该角色的全部操作。</p>}
            </Review>
          </div>
        </div>
      </>}
    </div>
    {pending && <Panel title={pending.remove ? '同时移除依赖项？' : '同时选中前置权限？'}
      description={pending.extra.map(name).join('、')} onClose={() => setPending(undefined)}>
      <FormActions><Button variant="outline" onClick={() => setPending(undefined)}>取消</Button>
        <Button onClick={() => { set({ codes: pending.next, version }); setPending(undefined) }}>确认联动</Button></FormActions>
    </Panel>}
  </section>
}

export function RoleDetail({ id }: { id: string }) {
  const query = useRead(routes.getRolePermissions, { id })
  const { show, panel } = useRolePanel(true)
  const [tab, setTab] = useState('功能权限')
  const linked = useCan('identity.grant.read')
  const audit = useCan('identity.audit.authorization.read')
  const tabs = ['功能权限', ...(linked ? ['关联授权'] : []), ...(audit ? ['变更记录'] : [])]
  const form = usePermissionDraft()
  return <>
    <DraftGuard dirty={!!form.draft || !!form.reason} />
    <Link className="link-primary d-inline-flex align-items-center gap-2" to="/system/roles"><IconArrowLeft className="icon" />返回角色列表</Link>
    <PageHeader title="角色详情"><Refresh query={query} /></PageHeader>
    <Result query={query}>{data => {
      const role = data.role!
      return <>
        <section className="card">
          <div className="card-header flex-wrap justify-content-between gap-3">
            <h2 className="card-title text-break"><IconShieldCheck className="icon me-2" />{role.name}{' '}
              <StateTag tone={role.status === RoleStatus.ENABLED ? 'green' : 'gray'}>{roleType(role)} · {roleStatus(role)}</StateTag>
            </h2>
            <RoleActions role={role} show={show} />
            {!linked && role.allowedActions.includes('identity.grant.create') && <Button asChild>
              <Link to="/system/grants/new" search={{ roleId: role.id }}>新增授权</Link>
            </Button>}
          </div>
          <div className="card-body text-break">
            {role.description && <p>{role.description}</p>}
            <div>{role.code} · 版本 {String(role.version)} · {String(role.subjectCount)} 个主体 · {String(role.grantCount)} 条授权 · {String(role.effectiveGrantCount)} 条可生效</div>
          </div>
        </section>
        <AccessTabs tabs={tabs} active={tab} choose={setTab} />
        <div hidden={tab !== '功能权限'}><PermissionEditor form={form} id={id} role={role} current={data.permissions} retired={data.retiredCodes}
          reload={() => { void query.refetch() }} /></div>
        {linked && tab === '关联授权' && <LinkedGrants role={role} />}
        {audit && tab === '变更记录' && <AuditTrail targetId={id} targetType="ROLE" />}
      </>
    }}</Result>
    {panel}
  </>
}
