import { useEffect, useId, useRef, useState } from 'react'
import { Link, useNavigate } from '@tanstack/react-router'
import { create } from '@bufbuild/protobuf'
import { IconArrowLeft, IconArrowRight, IconCalendarWeek, IconCircleCheck, IconClipboardCheck, IconShieldCheck, IconUsers } from '@tabler/icons-react'
import { api, notify, queryClient, useCan, useUser } from '@/app/session'
import { AccordionItem, Button, Panel } from '@/components/ui'
import { DetailGrid, FormActions, FormGrid, PageHeader } from '@/components/layout'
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
  if ((prefill.copyId && !readGrants) || (prefill.subjectId && !readUsers)) return <p className="alert alert-warning">无权读取预选项，请从新增授权入口选择。</p>
  if (!id && grant && !grant.allowedActions.includes('identity.grant.create')) {
    return <p className="alert alert-warning">当前授权不可复制。请核对角色状态、可用操作和受保护授权资格。</p>
  }
  if (id && grant && (grant.id !== id || !grant.subject || !grant.role)) {
    return <p className="alert alert-warning">原授权信息不完整，请重新打开。</p>
  }
  if (id && grant && !grant.allowedActions.includes('identity.grant.update')) {
    return <p className="alert alert-warning">当前授权不可修改。请核对期限、暂停状态、主体和受保护操作资格。</p>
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
    return <div className="text-break">主体　{single.label} · {single.issuer} / {single.id}</div>
  }
  return <AccordionItem title={'查看已选主体（' + subjects.length + '）'}>
    <ul className="list-group list-group-flush list-group-sm text-break max-h-48 overflow-y-auto">
      {subjects.map(s => <li key={subjectKey(s)} className="list-group-item">{s.label} · {s.issuer} / {s.id}</li>)}
    </ul>
  </AccordionItem>
}

const steps = ['主体', '角色', '范围与时间', '确认']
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
  if (batch) return <section className="card text-break">
    <div className="card-header">
      <h1 className="card-title"><IconCircleCheck className="icon text-success me-2" />批量授权成功</h1>
    </div>
    <div className="card-body">已提交 {batch.grants.length} 条授权 · 批次编号 {batch.id}</div>
    <ul className="list-group list-group-flush">
      {batch.grants.map(g => <li key={g.id} className="list-group-item">{canRead
        ? <Link className="link-primary" to="/system/grants/$id" params={{ id: g.id }}>{g.subject?.label} · {g.id}</Link>
        : <span>{g.subject?.label} · {g.id}</span>}</li>)}
    </ul>
    {canAudit && <div className="card-footer"><Link className="link-primary" to="/system/audits" search={{ batchId: batch.id }}>查询同批审计</Link></div>}
  </section>
  return <>
    <DraftGuard dirty={!done && (!!config || !!reason || (!edit && (!!subjects.length || !!roleId)))} />
    {canRead && <Link className="link-primary d-inline-flex align-items-center gap-2" to="/system/grants"><IconArrowLeft className="icon" />返回授权列表</Link>}
    <PageHeader title={edit ? '修改授权' : source ? '复制授权' : '新增授权'} />
    {outdated && latest && <section className="card card-body space-y-3">
      <p className="alert alert-warning">原授权已从版本 {String(source.version)} 变化到 {String(latest.version)}。请核对最新版，草稿不会自动覆盖。</p>
      <p>最新有效期　{dateTime(latest.validFrom)} 至 {latest.validUntil ? dateTime(latest.validUntil) : '长期'}（上海时间）</p>
      <BindingSummary bindings={latest.bindings} />
      <Button onClick={() => { setSource(latest); setStep(2); fail(undefined); if (!validityOnly) void selected.refetch() }}>保留草稿并核对最新版本</Button>
    </section>}
    <section className="card text-break">
      <div className="card-header">
        <ol ref={progress} className="steps steps-counter" aria-label="授权进度">
          {steps.map((text, i) => <li key={text} tabIndex={-1} aria-current={step === i + 1 ? 'step' : undefined}
            className={step === i + 1 ? 'step-item active' : 'step-item'} aria-label={text}>
            <span className="d-none d-sm-block mt-2">{text}</span>
          </li>)}
        </ol>
      </div>
      <div className="card-body space-y-4">
        <div className="d-sm-none text-secondary">第 {step} / {steps.length} 步</div>
        {!edit && step === 1 && <>
          <h2 className="card-title"><IconUsers className="icon me-2" />选择授权主体</h2>
          {source && <p className="alert alert-info">仅复制可用的角色和条件。</p>}
          {initial && !initial.available && <p className="alert alert-warning">预选账号未设密、已停用或为本人，请选择其他主体。</p>}
          <SubjectPicker selected={subjects} change={v => { setSubjects(v); fail(undefined) }} />
          <FormActions><Button disabled={!subjects.length} onClick={() => setStep(2)}>下一步，选择角色<IconArrowRight className="icon icon-end" /></Button></FormActions>
        </>}
        {step === 2 && <>
          <h2 className="card-title"><IconShieldCheck className="icon me-2" />{edit ? '修改方式' : '选择授权角色'}</h2>
          <ChosenSubjects subjects={subjects} />
          {edit ? <>
            <p className="alert alert-info">{original?.role?.name} · 已确认版本 {String(original?.acceptedRoleVersion)}，当前版本 {String(original?.currentRoleVersion)}。主体与角色不可更换。</p>
            <label className="form-check">
              <input className="form-check-input" type="radio" name="replacement" checked={validityOnly} onChange={() => chooseValidity(true)} />
              <span className="form-check-label">仅修改期限，保留原确认版本与范围</span>
            </label>
            <label className="form-check">
              <input className="form-check-input" type="radio" name="replacement" checked={!validityOnly} onChange={() => chooseValidity(false)} />
              <span className="form-check-label">重新确认完整角色，配置全部范围</span>
            </label>
          </> : <>
            <Search label="搜索角色" query={value => { setKeyword(value); changePage({ page: 1 }) }} />
            <Result query={roles}>{data => <>
              <FormGrid>
                {!data.candidates.length && <div className="empty col-span-full">没有可绑定的角色。</div>}
                {data.candidates.map(item => <label key={item.id} className="form-check mb-0">
                  <input className="form-check-input" type="radio" name="selectedRole" aria-label={item.name} checked={item.id === roleId}
                    onChange={() => config ? setSwitch(item.id) : switchRole(item.id)} />
                  <span className="form-check-label">{item.name} · 版本 {String(item.version)}</span>
                </label>)}
              </FormGrid>
              <Pagination {...paging} total={data.total} change={changePage} />
            </>}</Result>
          </>}
          {roleId && !validityOnly && selected.isError && <p className="alert alert-warning">无法使用当前角色。请核对角色是否启用、主体类型和受保护授权资格。</p>}
          {roleId && !validityOnly && <Result query={selected}>{data => <>
            <div className="list-group list-group-sm">
              <h3 className="list-group-header mb-0">{data.candidate!.name} · 版本 {String(data.candidate!.version)}</h3>
              {data.candidates.map(p => <div className="list-group-item" key={p.rolePermissionId}>{p.name} · {p.code} · {p.scopeDomain || '全局'}</div>)}
            </div>
            {!compatible && <p className="alert alert-warning">角色不可用或含不适用于当前主体的操作。</p>}
            {stale && <p className="alert alert-warning">角色版本已变化，请重新核对。新增操作需要补配，失效操作不再提交。</p>}
          </>}</Result>}
          <FormActions>
            {!edit && <Button variant="outline" onClick={() => setStep(1)}>上一步</Button>}
            <Button disabled={!roleId || (!validityOnly && !compatible)} onClick={configure}>下一步，{validityOnly ? '修改期限' : '配置范围'}<IconArrowRight className="icon icon-end" /></Button>
          </FormActions>
        </>}
        {step === 3 && config && <>
          {config.validityOnly ? <>
            <h2 className="card-title">{config.role.name} · 仅修改期限</h2>
            <p className="alert alert-warning">不会补配新增权限，也不会更改原有范围。</p>
            <BindingSummary bindings={config.bindings} />
          </> : <>
            <div className="d-flex align-items-center flex-wrap justify-content-between gap-3"><h2 className="card-title mb-0">{config.role.name} · 配置操作范围</h2>
              <Button variant="outline" onClick={() => { setStep(2); void selected.refetch() }}>重读角色</Button></div>
            {stale && <p className="alert alert-warning">角色版本已变化，请重新核对角色与操作。</p>}
            <BindingEditor permissions={config.permissions} bindings={config.bindings} purpose={purpose} definitions={definitions} restricted={restricted}
              change={bindings => { set({ ...config, bindings }); fail(undefined) }} />
          </>}
          <h3 className="card-title border-top pt-3"><IconCalendarWeek className="icon me-2" />授权有效期（上海时间）</h3>
          <FormGrid className="align-items-end">
            <label>
              <span className="form-label">开始时间 · {edit ? '必填' : '留空立即生效'}</span>
              <input className={invalidDate ? 'form-control is-invalid' : 'form-control'} aria-label="开始时间" aria-invalid={!!invalidDate} aria-describedby={invalidDate ? dateError : undefined}
                type="datetime-local" step="1" value={start} onChange={e => setStart(e.target.value)} />
            </label>
            <label>
              <span className="form-label">截止时间 · 留空长期有效</span>
              <input className={invalidDate ? 'form-control is-invalid' : 'form-control'} aria-label="截止时间" aria-invalid={!!invalidDate} aria-describedby={invalidDate ? dateError : undefined}
                type={endDate ? 'date' : 'datetime-local'} step="1" value={end} onChange={e => setEnd(e.target.value)} />
            </label>
            <label className="form-check">
              <input className="form-check-input" type="checkbox" checked={endDate} onChange={e => { asDate(e.target.checked); setEnd('') }} />
              <span className="form-check-label">按结束日，次日零点失效</span>
            </label>
          </FormGrid>
          {invalidDate && <p role="alert" id={dateError} className="alert alert-warning">请核对起止时间，截止时间必须晚于开始时间。</p>}
          <Reason value={reason} change={setReason} />
          <FormActions>
            <Button variant="outline" onClick={() => setStep(2)}>上一步</Button>
            <Button disabled={!valid} onClick={() => setStep(4)}>下一步，核对授权<IconArrowRight className="icon icon-end" /></Button>
          </FormActions>
        </>}
        {step === 4 && config && <>
          <h2 className="card-title"><IconClipboardCheck className="icon me-2" />核对授权</h2>
          <ChosenSubjects subjects={subjects} />
          <DetailGrid>
            <div className="datagrid-item"><dt className="datagrid-title">角色</dt><dd className="datagrid-content">{config.role.name} · 版本 {String(config.role.version)} · {config.validityOnly ? '仅修改期限' : '完整确认'}</dd></div>
            <div className="datagrid-item"><dt className="datagrid-title">有效期（上海时间，截止时刻失效）</dt><dd className="datagrid-content">{validFrom ? dateTime(validFrom) : '立即生效'} 至 {validUntil ? dateTime(validUntil) : '长期'}</dd></div>
            <div className="datagrid-item"><dt className="datagrid-title">事由</dt><dd className="datagrid-content">{reason.trim()}</dd></div>
          </DetailGrid>
          <BindingSummary bindings={config.bindings} />
          {problems && <div><p className="alert alert-warning">{problems.location}</p><Issue error={problems.error} /></div>}
          {stale && <p className="alert alert-warning">角色版本已变化，请返回重新核对。</p>}
          <FormActions>
            <Button variant="outline" disabled={busy} onClick={() => setStep(3)}>上一步</Button>
            <Review draft={request} disabled={!valid} before={validate} commit={commit} onPending={setBusy}
              onError={() => { if (!config.validityOnly) void selected.refetch(); reload() }}>
              <ChosenSubjects subjects={subjects} />
              <p>角色　{config.role.name}</p>
              <p>{validFrom ? dateTime(validFrom) : '立即生效'} 至 {validUntil ? dateTime(validUntil) : '长期'}（上海时间）</p>
              <p>事由　{reason.trim()}</p>
              <BindingSummary bindings={config.bindings} />
              {!validUntil && <p className="alert alert-warning">本次为长期授权，未设置截止时间。</p>}
              <p>动态条件随实际归属变化。每项操作还须在同一授权内满足其依赖范围。</p>
              {descriptions.map(text => <p key={text}>{text}</p>)}
            </Review>
          </FormActions>
        </>}
      </div>
    </section>
    {switchTo && <Panel title="更换角色？" description="更换后将清空已配置的全部范围条件。" onClose={() => setSwitch('')}>
      <FormActions><Button variant="outline" onClick={() => setSwitch('')}>取消</Button>
        <Button onClick={() => switchRole(switchTo)}>确认更换</Button></FormActions>
    </Panel>}
  </>
}
