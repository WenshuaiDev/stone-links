import { useEffect, useId, useRef, useState } from 'react'
import { Link, useNavigate } from '@tanstack/react-router'
import { create } from '@bufbuild/protobuf'
import { ArrowLeft, ArrowRight, CalendarDays, CircleCheck, ClipboardCheck, ShieldCheck, UsersRound } from 'lucide-react'
import { api, notify, queryClient, useCan, useUser } from '@/app/session'
import { Button, Panel } from '@/components/ui'
import { FormActions, FormGrid, PageHeader } from '@/components/layout'
import { Pagination, usePageCorrection } from '@/components/list'
import { Pending, Problem } from '@/components/Feedback'
import { ChangeOperation } from '@/gen/identity/v1/authorization_pb'
import type { Binding, Grant } from '@/gen/identity/v1/grant_pb'
import { SubjectKind, SubjectSummarySchema, type SubjectSummary } from '@/gen/identity/v1/permission_pb'
import type { BindingCandidate, RoleCandidate } from '@/gen/identity/v1/role_pb'
import { Intent } from '@/gen/identity/v1/scope_pb'
import { UserStatus } from '@/gen/identity/v1/user_pb'
import { routes } from '@/lib/client'
import { dateTime } from '@/lib/utils'
import { BindingEditor, BindingSummary, buildBindings, draftScopes, recipientRestrictions, useDefinitions, validBindings, validateBindings } from './Bindings'
import { Search, SubjectPicker, type BindingIntent } from './Editors'
import { Reason, Review, validReason, type Draft } from './Review'
import { DraftGuard, Issue, Result, useRead, firstPage } from './Shared'
import { instant, localTime, subjectKey, subjectRef } from './values'

export type Prefill = { roleId?: string; subjectId?: string; copyId?: string }
export function Wizard({ id, prefill = {} }: { id?: string; prefill?: Prefill }) {
  return <Prepare key={JSON.stringify([id, prefill])} id={id} prefill={prefill} />
}

function Prepare({ id, prefill }: { id?: string; prefill: Prefill }) {
  const readGrants = useCan('identity.grant.read')
  const readUsers = useCan('identity.user.read')
  const source = id ?? (readGrants ? prefill.copyId : undefined)
  const record = useRead(routes.getGrant, { id: source }, !!source)
  const user = useRead(routes.getUser, { id: prefill.subjectId }, !!prefill.subjectId && readUsers)
  const actor = useUser()
  const target = user.data?.user
  const grant = record.data?.grant
  const [initial, setInitial] = useState<{ grant?: Grant; subject?: SubjectSummary }>()
  useEffect(() => {
    if (initial || (source && !grant) || (prefill.subjectId && !target)) return
    setInitial({ grant, subject: target && create(SubjectSummarySchema, {
      id: target.id, label: target.displayName + '（' + target.username + '）', issuer: 'identity', kind: SubjectKind.USER,
      available: actor.id !== target.id && target.passwordSet && target.status === UserStatus.ENABLED,
    }) })
  }, [initial, grant, target, actor.id, source, prefill.subjectId])
  const waiting = (source && !grant) || (prefill.subjectId && !target) || !initial
  const failed = source && record.error ? record : prefill.subjectId && user.error ? user : undefined
  if ((prefill.copyId && !readGrants) || (prefill.subjectId && !readUsers)) return <p className="note">无权读取预选项，请从新增授权入口选择。</p>
  if (!id && grant && !grant.allowedActions.includes('identity.grant.create')) {
    return <p className="note">当前授权不可复制。请核对角色状态、可用操作和受保护授权资格。</p>
  }
  if (id && grant && (grant.id !== id || !grant.subject || !grant.role)) {
    return <p className="note">原授权信息不完整，请重新打开。</p>
  }
  if (id && grant && !grant.allowedActions.includes('identity.grant.update')) {
    return <p className="note">当前授权不可修改。请核对期限、暂停状态、主体和受保护操作资格。</p>
  }
  return <>
    {failed ? <Problem error={failed.error} onRetry={() => failed.refetch()} /> : waiting && <Pending>正在核对预选项…</Pending>}
    {initial && <div hidden={!!failed || !!waiting} className="space-y-5">
      <Builder seed={initial.grant} latest={grant} edit={!!id} prefill={prefill} initial={initial.subject}
        reload={() => { if (source) void record.refetch() }} />
    </div>}
  </>
}

function ChosenSubjects({ subjects }: { subjects: SubjectSummary[] }) {
  if (subjects.length === 1) {
    const single = subjects[0]!
    return <p>主体　{single.label} · {single.issuer} / {single.id}</p>
  }
  return <details>
    <summary>查看已选主体（{subjects.length}）</summary>
    <ul className="max-h-48 divide-y overflow-y-auto text-sm leading-6">
      {subjects.map(s => <li key={subjectKey(s)} className="py-2">{s.label} · {s.issuer} / {s.id}</li>)}
    </ul>
  </details>
}

const steps = ['选择主体', '选择角色', '范围与时间', '预览和确认']
type Configuration = {
  role: Pick<RoleCandidate, 'id' | 'name' | 'version'>
  permissions: BindingCandidate[]
  bindings: Binding[]
  validityOnly: boolean
}
function Builder({ seed, latest, edit, prefill, initial, reload }: {
  seed?: Grant; latest?: Grant; edit: boolean; prefill: Prefill; initial?: SubjectSummary; reload(): void
}) {
  const navigate = useNavigate()
  const [source, setSource] = useState(seed)
  const original = edit ? source : undefined
  const outdated = !!source && source.version !== latest?.version
  const [chosen, setSubjects] = useState<SubjectSummary[]>(initial?.available ? [initial] : [])
  const subjects = original?.subject ? [original.subject] : chosen
  const [roleId, chooseRole] = useState(source?.role?.id ?? prefill.roleId ?? '')
  const [keyword, setKeyword] = useState('')
  const [paging, setPage] = useState(firstPage)
  const [validityOnly, chooseValidity] = useState(edit)
  const canRead = useCan('identity.grant.read')
  const canAudit = useCan('identity.audit.authorization.read')
  const [switchTo, setSwitch] = useState('')
  const [step, setStep] = useState(edit ? 2 : 1)
  const progress = useRef<HTMLOListElement>(null)
  const previous = useRef(step)
  const dateError = useId()
  useEffect(() => {
    if (previous.current === step) return
    previous.current = step
    progress.current?.querySelector<HTMLElement>('[aria-current="step"]')?.focus()
  }, [step])
  const [config, set] = useState<Configuration>()
  const [start, setStart] = useState(localTime(original?.validFrom))
  const [end, setEnd] = useState(localTime(original?.validUntil))
  const [endDate, asDate] = useState(false)
  const [reason, setReason] = useState('')
  const [busy, setBusy] = useState(false)
  const [done, finish] = useState(false)
  const [problems, fail] = useState<{ location: string; error: unknown }>()
  const [descriptions, describe] = useState<string[]>([])
  const [batch, setBatch] = useState<{ id: string; grants: Grant[] }>()
  const validation = useRef<AbortController | null>(null)
  useEffect(() => () => validation.current?.abort(), [])
  const purpose: BindingIntent = original
    ? { intent: Intent.UPDATE, grantId: original.id }
    : { intent: Intent.CREATE }
  const restricted = edit ? undefined : recipientRestrictions(subjects)
  const kind = subjects[0]?.kind
  const roles = useRead(routes.listRoles, { ...paging, keyword: keyword || undefined, intent: Intent.CREATE, kind }, step === 2 && !edit)
  const changePage = (patch: Partial<typeof firstPage>) => setPage({ ...paging, ...patch })
  usePageCorrection(paging.page, paging.pageSize, !roles.isFetching && roles.isSuccess ? roles.data.total : undefined, changePage)
  const selected = useRead(routes.getRolePermissions, {
    id: roleId, ...purpose, kind: edit ? undefined : kind,
  }, step > 1 && !!roleId && !validityOnly)
  const role = selected.data?.candidate
  const permissions = selected.data?.candidates ?? []
  const compatible = subjects.length > 0 && !!role && permissions.length > 0
  const definitions = useDefinitions(config?.permissions ?? [], purpose)
  const validFrom = instant(start, original?.validFrom)
  const validUntil = instant(end, original?.validUntil, endDate)
  const invalidDate = (!!start && !validFrom) || (!!end && !validUntil) || (edit && !validFrom) ||
    (validFrom && validUntil && (validFrom.seconds > validUntil.seconds ||
      (validFrom.seconds === validUntil.seconds && validFrom.nanos >= validUntil.nanos)))
  const stale = !!config && !config.validityOnly && (!role || role.id !== config.role.id || role.version !== config.role.version)
  const valid = !!config && !stale && !outdated && !invalidDate && validReason(reason) &&
    (config.validityOnly || (compatible && validBindings(config.permissions, config.bindings, definitions.byCode, restricted)))
  const draft = { roleId, expectedRoleVersion: config?.role.version, scopes: draftScopes(config?.bindings ?? []), validFrom, validUntil }
  const single = { draft, subject: subjects[0] && subjectRef(subjects[0]), reason: reason.trim() }
  const multiple = { draft, subjects: subjects.map(subjectRef), reason: reason.trim() }
  const replacement = config?.validityOnly
    ? { case: 'validity' as const, value: { validFrom, validUntil } }
    : { case: 'draft' as const, value: draft }
  const change = { replacement, expectedVersion: original?.version, reason: reason.trim() }
  const request: Draft = original
    ? { operation: ChangeOperation.REPLACE_GRANT, input: { case: 'replaceGrant', value: { id: original.id, change } } }
    : subjects.length > 1 ? { operation: ChangeOperation.BATCH_CREATE_GRANTS, input: { case: 'batchCreateGrants', value: multiple } }
    : { operation: ChangeOperation.CREATE_GRANT, input: { case: 'createGrant', value: single } }
  const validate = async () => {
    if (!config || !valid) return false
    if (config.validityOnly) return true
    validation.current?.abort()
    const controller = new AbortController()
    validation.current = controller
    fail(undefined)
    const messages = await validateBindings(config.bindings, purpose, subjects,
      (location, error) => fail({ location, error }), controller.signal)
    if (!messages || controller.signal.aborted) return false
    describe(messages)
    return true
  }
  const commit = async (previewToken: string) => {
    if (!valid) return
    if (!edit && subjects.length > 1) {
      const response = await api(routes.batchCreateGrants, { ...multiple, previewToken })
      finish(true)
      setBatch({ id: response.batchId, grants: response.grants })
      void queryClient.invalidateQueries()
      return
    }
    const response = original
      ? await api(routes.replaceGrant, { id: original.id, change: { ...change, previewToken } })
      : await api(routes.createGrant, { ...single, previewToken })
    finish(true)
    notify(original ? '授权已修改' : '授权已创建')
    if (canRead) await navigate({ to: '/system/grants/$id', params: { id: response.grant!.id }, ignoreBlocker: true })
    else await navigate({ to: '/', ignoreBlocker: true })
  }
  const switchRole = (id: string) => {
    set(undefined); chooseRole(id); setSwitch(''); fail(undefined)
  }
  const configure = () => {
    describe([])
    if (validityOnly && original?.role) {
      set({ role: { ...original.role, version: original.acceptedRoleVersion },
        permissions: [], bindings: original.bindings, validityOnly: true })
      setStep(3)
      return
    }
    if (!role) return
    // A grant may need repair solely because a selected resource disappeared.
    // Keep this generation's IDs for R27 to resolve and mark as unavailable.
    // buildBindings rejects associations replaced by a later role generation.
    const initialBindings = role.id === source?.role?.id ? source.bindings.filter(b =>
      source.causes.includes('INVALID_SCOPE') || !source.missingPermissions.includes(b.permissionCode)) : []
    const prior = config?.role.id === role.id ? config.bindings : initialBindings
    set({ role, permissions, bindings: buildBindings(permissions, prior), validityOnly: false })
    setStep(3)
  }
  if (batch) return <section className="box space-y-4">
    <h1 className="flex items-center gap-3"><CircleCheck size={30} className="text-green-700" />批量授权成功</h1>
    <p>{batch.grants.length} 条授权已一并提交。批次编号　{batch.id}</p>
    <div className="divide-y border-y">
      {batch.grants.map(g => <p key={g.id} className="py-3">{canRead
        ? <Link className="subtle-link" to="/system/grants/$id" params={{ id: g.id }}>{g.subject?.label} · {g.id}</Link>
        : <span>{g.subject?.label} · {g.id}</span>}</p>)}
    </div>
    {canAudit && <Link className="subtle-link" to="/system/audits" search={{ batchId: batch.id }}>查询同批审计</Link>}
  </section>
  return <>
    <DraftGuard dirty={!done && (!!config || !!reason || (!edit && (!!subjects.length || !!roleId)))} />
    {canRead && <Link className="subtle-link inline-flex gap-2" to="/system/grants"><ArrowLeft size={18} />返回授权列表</Link>}
    <PageHeader title={edit ? '修改授权' : source ? '复制授权' : '新增授权'} />
    {outdated && latest && <section className="box space-y-3">
      <p className="note">原授权已从版本 {String(source.version)} 变化到 {String(latest.version)}。请核对最新版，草稿不会自动覆盖。</p>
      <p>最新有效期　{dateTime(latest.validFrom)} 至 {latest.validUntil ? dateTime(latest.validUntil) : '长期'}（上海时间）</p>
      <BindingSummary bindings={latest.bindings} />
      <Button onClick={() => { setSource(latest); setStep(2); fail(undefined); if (!validityOnly) void selected.refetch() }}>保留草稿并核对最新版本</Button>
    </section>}
    <ol ref={progress} className="surface grant-steps" aria-label="授权进度">{steps.map((text, i) =>
      <li key={text} tabIndex={-1} aria-current={step === i + 1 ? 'step' : undefined} className={step > i + 1 ? 'complete' : undefined}>
        <span>{i + 1}</span>{text}{step === i + 1 && <small>第 {step} / {steps.length} 步</small>}
      </li>)}</ol>
    <section className="box space-y-5">
      {!edit && step === 1 && <>
        <h2 className="flex items-center gap-2"><UsersRound size={21} className="text-primary" />选择授权主体</h2>
        {source && <p className="note">仅复用可用的角色和条件，请重新选择主体、时间和事由。</p>}
        {initial && !initial.available && <p className="note">预选账号未设密、已停用或为本人，请选择其他主体。</p>}
        <SubjectPicker selected={subjects} change={v => { setSubjects(v); fail(undefined) }} />
        <FormActions><Button disabled={!subjects.length} onClick={() => setStep(2)}>下一步，选择角色<ArrowRight /></Button></FormActions>
      </>}
      {step === 2 && <>
        <h2 className="flex items-center gap-2"><ShieldCheck size={21} className="text-primary" />选择授权角色</h2>
        <ChosenSubjects subjects={subjects} />
        {edit ? <>
          <p className="note">{original?.role?.name} · 已确认版本 {String(original?.acceptedRoleVersion)}，当前版本 {String(original?.currentRoleVersion)}。主体与角色不可更换。</p>
          <label className="choice"><input type="radio" name="replacement" checked={validityOnly}
            onChange={() => chooseValidity(true)} />仅修改期限，保留原确认版本与范围</label>
          <label className="choice"><input type="radio" name="replacement" checked={!validityOnly}
            onChange={() => chooseValidity(false)} />重新确认完整角色，配置全部范围</label>
        </> : <>
          <Search label="搜索角色" query={value => { setKeyword(value); changePage({ page: 1 }) }} />
          <Result query={roles}>{data => <>
            <FormGrid>
              {!data.candidates.length && <p className="hint">没有匹配的可绑定角色。请核对角色状态、主体类型及受保护操作资格。</p>}
              {data.candidates.map(item => <label key={item.id} className="check">
                <input type="radio" name="selectedRole" aria-label={item.name} checked={item.id === roleId}
                  onChange={() => config ? setSwitch(item.id) : switchRole(item.id)} />
                <span><strong>{item.name}</strong> · 版本 {String(item.version)}</span>
              </label>)}
            </FormGrid>
            <Pagination {...paging} total={data.total} change={changePage} />
          </>}</Result>
        </>}
        {roleId && !validityOnly && selected.isError && <p className="note">无法使用当前角色。请核对角色是否启用、主体类型和受保护授权资格。</p>}
        {roleId && !validityOnly && <Result query={selected}>{data => <>
          <div className="space-y-2 rounded-xl bg-muted/70 p-4">
            <h3>{data.candidate!.name} · 版本 {String(data.candidate!.version)}</h3>
            {data.candidates.map(p => <p className="hint" key={p.rolePermissionId}>{p.name} · {p.code} · {p.scopeDomain || '全局'}</p>)}
          </div>
          {!compatible && <p className="note">角色不可用或含不适用于当前主体的操作。</p>}
          {stale && <p className="note">角色版本已变化，请重新核对。新增操作需要补配，失效操作不再提交。</p>}
        </>}</Result>}
        <FormActions>
          {!edit && <Button variant="outline" onClick={() => setStep(1)}>上一步</Button>}
          <Button disabled={!roleId || (!validityOnly && !compatible)} onClick={configure}>下一步，{validityOnly ? '修改期限' : '配置范围'}<ArrowRight /></Button>
        </FormActions>
      </>}
      {step === 3 && config && <>
        {config.validityOnly ? <>
          <h2>{config.role.name} · 仅修改期限</h2>
          <p className="note">不会补配新增权限，也不会更改原有范围。</p>
          <BindingSummary bindings={config.bindings} />
        </> : <>
        <div className="toolbar"><h2>{config.role.name} · 配置操作范围</h2>
          <Button variant="outline" onClick={() => { setStep(2); void selected.refetch() }}>重读角色</Button></div>
        {stale && <p className="note">角色版本已变化，请重新核对角色与操作。</p>}
        <BindingEditor permissions={config.permissions} bindings={config.bindings} purpose={purpose} definitions={definitions} restricted={restricted}
          change={bindings => { set({ ...config, bindings }); fail(undefined) }} />
        </>}
        <h3 className="flex items-center gap-2 border-t pt-5"><CalendarDays size={19} className="text-primary" />授权有效期（上海时间）</h3>
        <FormGrid className="items-end">
          <label>开始时间 · {edit ? '必填' : '留空立即生效'}<input aria-label="开始时间" aria-invalid={!!invalidDate} aria-describedby={invalidDate ? dateError : undefined} type="datetime-local" step="1" value={start} onChange={e => setStart(e.target.value)} /></label>
          <label>截止时间 · 留空长期有效<input aria-label="截止时间" aria-invalid={!!invalidDate} aria-describedby={invalidDate ? dateError : undefined} type={endDate ? 'date' : 'datetime-local'} step="1" value={end} onChange={e => setEnd(e.target.value)} /></label>
          <label className="choice"><input type="checkbox" checked={endDate} onChange={e => { asDate(e.target.checked); setEnd('') }} />按结束日，次日零点失效</label>
        </FormGrid>
        {invalidDate && <p role="alert" id={dateError} className="note">请核对起止时间，截止时间必须晚于开始时间。</p>}
        <Reason value={reason} change={setReason} />
        {!valid && <p className="hint">请核对操作范围及参数，填写有效时间与事由后继续。</p>}
        <FormActions>
          <Button variant="outline" onClick={() => setStep(2)}>上一步</Button>
          <Button disabled={!valid} onClick={() => setStep(4)}>下一步，核对授权<ArrowRight /></Button>
        </FormActions>
      </>}
      {step === 4 && config && <>
        <h2 className="flex items-center gap-2"><ClipboardCheck size={21} className="text-primary" />核对授权</h2>
        <div className="space-y-2 leading-7">
          <ChosenSubjects subjects={subjects} />
          <p>角色　{config.role.name} · 版本 {String(config.role.version)} · {config.validityOnly ? '仅修改期限' : '完整确认'}</p>
          <p>有效期　{validFrom ? dateTime(validFrom) : '立即生效'} 至 {validUntil ? dateTime(validUntil) : '长期'}（上海时间，截止时刻失效）</p>
          <p>事由　{reason.trim()}</p>
        </div>
        <BindingSummary bindings={config.bindings} />
        <p className="note">动态条件将随实际归属变化。依赖范围取同一授权内的交集。请在预览中核对权限变化和其他来源。</p>
        {problems && <div><p className="note">{problems.location}</p><Issue error={problems.error} /></div>}
        {stale && <p className="note">角色版本已变化，请返回重新核对。</p>}
        <FormActions>
          <Button variant="outline" disabled={busy} onClick={() => setStep(3)}>上一步</Button>
          <Review draft={request} disabled={!valid} before={validate} commit={commit} onPending={setBusy}
            onError={() => { if (!config.validityOnly) void selected.refetch(); reload() }}>
            <ChosenSubjects subjects={subjects} />
            <p>角色　{config.role.name}</p>
            <p>{validFrom ? dateTime(validFrom) : '立即生效'} 至 {validUntil ? dateTime(validUntil) : '长期'}（上海时间）</p>
            <p>事由　{reason.trim()}</p>
            <BindingSummary bindings={config.bindings} />
            {!validUntil && <p className="note">本次为长期授权。请核对是否需要设置截止时间。</p>}
            <p className="hint">动态条件随实际归属变化。每项操作还须在同一授权内满足其依赖范围。</p>
            {descriptions.map(text => <p key={text}>{text}</p>)}
          </Review>
        </FormActions>
      </>}
    </section>
    {switchTo && <Panel title="更换角色？" description="更换后将清空已配置的全部范围条件。" onClose={() => setSwitch('')}>
      <FormActions><Button variant="outline" onClick={() => setSwitch('')}>取消</Button>
        <Button onClick={() => switchRole(switchTo)}>确认更换</Button></FormActions>
    </Panel>}
  </>
}
