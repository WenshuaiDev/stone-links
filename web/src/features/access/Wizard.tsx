import { useEffect, useId, useRef, useState } from 'react'
import { Link, useNavigate } from '@tanstack/react-router'
import { create } from '@bufbuild/protobuf'
import { ArrowLeft, ArrowRight, CalendarDays, CircleCheck, ClipboardCheck, ShieldCheck, UsersRound } from 'lucide-react'
import { api, notify, queryClient, useUser } from '@/app/session'
import { Button, Panel } from '@/components/ui'
import { FormActions, FormGrid, PageHeader } from '@/components/layout'
import { Pending, Problem } from '@/components/Feedback'
import { ChangeOperation } from '@/gen/identity/v1/authorization_pb'
import { GrantKind, type Binding, type Grant } from '@/gen/identity/v1/grant_pb'
import { RiskLevel, SubjectKind, SubjectSummarySchema, type Permission, type SubjectSummary } from '@/gen/identity/v1/permission_pb'
import { RoleStatus, RoleType, type Role } from '@/gen/identity/v1/role_pb'
import { Intent } from '@/gen/identity/v1/scope_pb'
import { UserStatus } from '@/gen/identity/v1/user_pb'
import { routes } from '@/lib/client'
import { dateTime } from '@/lib/utils'
import { BindingEditor, BindingSummary, buildBindings, useDefinitions, validBindings, validateBindings } from './Bindings'
import { SubjectPicker } from './Editors'
import { Reason, Review, validReason, type Draft } from './Review'
import { DraftGuard, Issue, Result, useRead, useRoles } from './Shared'
import { instant, localTime, subjectKey, subjectRef } from './values'

export type Prefill = { roleId?: string; subjectId?: string; copyId?: string }
export function Wizard({ id, prefill = {} }: { id?: string; prefill?: Prefill }) {
  return <Prepare key={JSON.stringify([id, prefill])} id={id} prefill={prefill} />
}

function Prepare({ id, prefill }: { id?: string; prefill: Prefill }) {
  const source = id ?? prefill.copyId
  const record = useRead(routes.getGrant, { id: source }, !!source)
  const user = useRead(routes.getUser, { id: prefill.subjectId }, !!prefill.subjectId)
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
  if (grant && grant.kind !== GrantKind.CUSTOM) return <p className="note">受保护管理员资格不能在这里修改或复制。</p>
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
type Configuration = { role: Role; permissions: Permission[]; bindings: Binding[] }
function Builder({ seed, latest, edit, prefill, initial, reload }: {
  seed?: Grant; latest?: Grant; edit: boolean; prefill: Prefill; initial?: SubjectSummary; reload(): void
}) {
  const navigate = useNavigate()
  const [source, setSource] = useState(seed)
  const original = edit ? source : undefined
  const outdated = !!source && source.version !== latest?.version
  const [subjects, setSubjects] = useState<SubjectSummary[]>(original?.subject ? [original.subject] : initial?.available ? [initial] : [])
  const [roleId, chooseRole] = useState(source?.role?.id ?? prefill.roleId ?? '')
  const [keyword, setKeyword] = useState('')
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
  const intent = edit ? Intent.UPDATE : Intent.CREATE
  const roles = useRoles(step === 2 && !edit)
  const selected = useRead(routes.getRolePermissions, { id: roleId }, step > 1 && !!roleId)
  const role = selected.data?.role
  const permissions = selected.data?.permissions ?? []
  const compatible = subjects.length > 0 && permissions.length > 0 && permissions.every(p => subjects.every(s => p.subjectKinds.includes(s.kind)))
  const definitions = useDefinitions(config?.permissions ?? [], intent)
  const validFrom = instant(start, original?.validFrom)
  const validUntil = instant(end, original?.validUntil, endDate)
  const invalidDate = (!!start && !validFrom) || (!!end && !validUntil) || (edit && !validFrom) ||
    (validFrom && validUntil && (validFrom.seconds > validUntil.seconds ||
      (validFrom.seconds === validUntil.seconds && validFrom.nanos >= validUntil.nanos)))
  const stale = !!config && (!role || role.id !== config.role.id || role.version !== config.role.version)
  const valid = !!config && !stale && !outdated && !!role && role.status === RoleStatus.ENABLED && compatible && !invalidDate &&
    validReason(reason) && validBindings(config.permissions, config.bindings, definitions.byCode)
  const draft = { roleId, expectedRoleVersion: config?.role.version, bindings: config?.bindings, validFrom, validUntil }
  const single = { draft, subject: subjects[0] && subjectRef(subjects[0]), reason: reason.trim() }
  const multiple = { draft, subjects: subjects.map(subjectRef), reason: reason.trim() }
  const change = { draft, expectedVersion: original?.version, reason: reason.trim() }
  const request: Draft = original
    ? { operation: ChangeOperation.REPLACE_GRANT, input: { case: 'replaceGrant', value: { id: original.id, change } } }
    : subjects.length > 1 ? { operation: ChangeOperation.BATCH_CREATE_GRANTS, input: { case: 'batchCreateGrants', value: multiple } }
    : { operation: ChangeOperation.CREATE_GRANT, input: { case: 'createGrant', value: single } }
  const validate = async () => {
    if (!config || !valid) return false
    validation.current?.abort()
    const controller = new AbortController()
    validation.current = controller
    fail(undefined)
    const messages = await validateBindings(config.bindings, intent, subjects,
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
    await navigate({ to: '/system/grants/$id', params: { id: response.grant!.id }, ignoreBlocker: true })
  }
  const switchRole = (id: string) => {
    set(undefined); chooseRole(id); setSwitch(''); fail(undefined)
  }
  const configure = () => {
    if (!role) return
    const initialBindings = role.id === source?.role?.id ? source.bindings.filter(b =>
      !source.missingPermissions.includes(b.permissionCode)) : []
    const prior = config?.role.id === role.id ? config.bindings : initialBindings
    set({ role, permissions, bindings: buildBindings(permissions, prior) })
    setStep(3)
  }
  if (batch) return <section className="box space-y-4">
    <h1 className="flex items-center gap-3"><CircleCheck size={30} className="text-green-700" />批量授权成功</h1>
    <p>{batch.grants.length} 条授权已一并提交。批次编号　{batch.id}</p>
    <div className="divide-y border-y">
      {batch.grants.map(g => <p key={g.id} className="py-3"><Link className="subtle-link" to="/system/grants/$id" params={{ id: g.id }}>{g.subject?.label} · {g.id}</Link></p>)}
    </div>
    <Link className="subtle-link" to="/system/audits" search={{ batchId: batch.id }}>查询同批审计</Link>
  </section>
  const choices = roles.data?.filter(item => item.type === RoleType.CUSTOM && item.status === RoleStatus.ENABLED &&
    item.permissionCount > 0 && item.name.toLowerCase().includes(keyword.trim().toLowerCase())) ?? []
  return <>
    <DraftGuard dirty={!done && (!!config || !!reason || (!edit && (!!subjects.length || !!roleId)))} />
    <Link className="subtle-link inline-flex gap-2" to="/system/grants"><ArrowLeft size={18} />返回授权列表</Link>
    <PageHeader title={edit ? '修改授权' : source ? '复制授权' : '新增授权'} />
    {outdated && latest && <section className="box space-y-3">
      <p className="note">原授权已从版本 {String(source.version)} 变化到 {String(latest.version)}。请核对最新版，草稿不会自动覆盖。</p>
      <p>最新有效期　{dateTime(latest.validFrom)} 至 {latest.validUntil ? dateTime(latest.validUntil) : '长期'}（上海时间）</p>
      <BindingSummary bindings={latest.bindings} />
      <Button onClick={() => { setSource(latest); setStep(2); fail(undefined); void selected.refetch() }}>保留草稿并核对最新版本</Button>
    </section>}
    <ol ref={progress} className="surface grant-steps" aria-label="授权进度">{steps.map((text, i) =>
      <li key={text} tabIndex={-1} aria-current={step === i + 1 ? 'step' : undefined} className={step > i + 1 ? 'complete' : undefined}>
        <span>{i + 1}</span>{text}{step === i + 1 && <small>第 {step} / {steps.length} 步</small>}
      </li>)}</ol>
    <section className="box space-y-5">
      {step === 1 && <>
        <h2 className="flex items-center gap-2"><UsersRound size={21} className="text-primary" />选择授权主体</h2>
        {source && <p className="note">仅复用可用的角色和条件，请重新选择主体、时间和事由。</p>}
        {initial && !initial.available && <p className="note">预选账号未设密、已停用或为本人，请选择其他主体。</p>}
        <SubjectPicker selected={subjects} change={v => { setSubjects(v); fail(undefined) }} />
        <FormActions><Button disabled={!subjects.length} onClick={() => setStep(2)}>下一步，选择角色<ArrowRight /></Button></FormActions>
      </>}
      {step === 2 && <>
        <h2 className="flex items-center gap-2"><ShieldCheck size={21} className="text-primary" />选择授权角色</h2>
        <ChosenSubjects subjects={subjects} />
        {edit ? <p className="note">主体与角色不可更换。若需更换，请撤销后重新授权。</p> : <>
          <input type="search" aria-label="搜索角色" placeholder="按角色名称搜索" value={keyword} onChange={e => setKeyword(e.target.value)} />
          <Result query={roles}>{() => <FormGrid>
            {!choices.length && <p className="hint">暂无匹配的可授权角色。请先启用角色并配置功能权限。</p>}
            {choices.map(item => <label key={item.id} className="check">
              <input type="radio" name="selectedRole" aria-label={item.name} checked={item.id === roleId}
                onChange={() => config ? setSwitch(item.id) : switchRole(item.id)} />
              <span><strong>{item.name}</strong> · {item.permissionCount} 项权限<span className="mt-1 block hint">{item.description}</span></span>
            </label>)}
          </FormGrid>}</Result>
        </>}
        {roleId && <Result query={selected}>{data => <>
          <div className="space-y-2 rounded-xl bg-muted/70 p-4">
            <h3>{data.role!.name} · 版本 {String(data.role!.version)}</h3>
            {data.permissions.map(p => <p className="hint" key={p.code}>{p.name} · {p.code} · {p.scopeDomain || '全局'}
              {p.riskLevel !== RiskLevel.NORMAL && ' · 高风险'}{!!p.dependencies.length && ' · 依赖 ' + p.dependencies.join('、')}</p>)}
          </div>
          {(!compatible || data.role!.status !== RoleStatus.ENABLED) && <p className="note">角色不可用或含不适用于当前主体的操作。</p>}
          {stale && <p className="note">角色版本已变化，请重新核对。新增操作需要补配，失效操作不再提交。</p>}
        </>}</Result>}
        <FormActions>
          {!edit && <Button variant="outline" onClick={() => setStep(1)}>上一步</Button>}
          <Button disabled={!roleId || !compatible || role?.type !== RoleType.CUSTOM || role.status !== RoleStatus.ENABLED} onClick={configure}>下一步，配置范围<ArrowRight /></Button>
        </FormActions>
      </>}
      {step === 3 && config && <>
        <div className="toolbar"><h2>{config.role.name} · 配置操作范围</h2>
          <Button variant="outline" onClick={() => { setStep(2); void selected.refetch() }}>重读角色</Button></div>
        {stale && <p className="note">角色版本已变化，请重新核对角色与操作。</p>}
        <BindingEditor permissions={config.permissions} bindings={config.bindings} intent={intent} definitions={definitions}
          change={bindings => { set({ ...config, bindings }); fail(undefined) }} />
        <h3 className="flex items-center gap-2 border-t pt-5"><CalendarDays size={19} className="text-primary" />授权有效期（上海时间）</h3>
        <FormGrid className="items-end">
          <label>开始时间 · {edit ? '必填' : '留空立即生效'}<input aria-label="开始时间" aria-invalid={!!invalidDate} aria-describedby={invalidDate ? dateError : undefined} type="datetime-local" step="1" value={start} onChange={e => setStart(e.target.value)} /></label>
          <label>截止时间 · 留空长期有效<input aria-label="截止时间" aria-invalid={!!invalidDate} aria-describedby={invalidDate ? dateError : undefined} type={endDate ? 'date' : 'datetime-local'} step="1" value={end} onChange={e => setEnd(e.target.value)} /></label>
          <label className="choice"><input type="checkbox" checked={endDate} onChange={e => { asDate(e.target.checked); setEnd('') }} />按结束日，次日零点失效</label>
        </FormGrid>
        {invalidDate && <p role="alert" id={dateError} className="note">请核对起止时间，截止时间必须晚于开始时间。</p>}
        <Reason value={reason} change={setReason} />
        {!valid && <p className="hint">请逐项确认全局操作、范围及其参数，填写有效时间与事由后继续。</p>}
        <FormActions>
          <Button variant="outline" onClick={() => setStep(2)}>上一步</Button>
          <Button disabled={!valid} onClick={() => setStep(4)}>下一步，核对授权<ArrowRight /></Button>
        </FormActions>
      </>}
      {step === 4 && config && <>
        <h2 className="flex items-center gap-2"><ClipboardCheck size={21} className="text-primary" />核对授权</h2>
        <div className="space-y-2 leading-7">
          <ChosenSubjects subjects={subjects} />
          <p>角色　{config.role.name} · 版本 {String(config.role.version)}</p>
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
            onError={() => { void selected.refetch(); reload() }}>
            <ChosenSubjects subjects={subjects} />
            <p>角色　{config.role.name}</p>
            <p>{validFrom ? dateTime(validFrom) : '立即生效'} 至 {validUntil ? dateTime(validUntil) : '长期'}（上海时间）</p>
            <p>事由　{reason.trim()}</p>
            <BindingSummary bindings={config.bindings} />
            {!validUntil && <p className="note">本次为长期授权。请核对是否需要设置截止时间。</p>}
            <p className="hint">动态条件随实际归属变化。每项操作还须在同一授权内满足其依赖范围。</p>
            {descriptions.map(text => <p key={text}>{text}</p>)}
            {config.permissions.some(p => p.riskLevel !== RiskLevel.NORMAL) && <p className="note">包含高风险操作</p>}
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
