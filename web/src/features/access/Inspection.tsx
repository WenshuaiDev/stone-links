import { useState } from 'react'
import { useQuery } from '@tanstack/react-query'
import { Link } from '@tanstack/react-router'
import { create } from '@bufbuild/protobuf'
import { ArrowLeft, CheckCircle2, ChevronDown, CircleX, ScanSearch, ShieldCheck, UsersRound } from 'lucide-react'
import { api, useCan, useIdentityKey, useUser } from '@/app/session'
import { Button } from '@/components/ui'
import { PageHeader, Refresh } from '@/components/layout'
import { Decision, InspectionDecision, type AccessSource, type EffectiveAccess, type Inspection } from '@/gen/identity/v1/authorization_pb'
import { InspectionMode, SubjectKind, type ContextField, type SubjectSummary } from '@/gen/identity/v1/permission_pb'
import { Intent, ScopeDefinitionSchema, type Parameters, type SimulationCandidate } from '@/gen/identity/v1/scope_pb'
import { UserStatus, type User } from '@/gen/identity/v1/user_pb'
import { routes } from '@/lib/client'
import { dateTime } from '@/lib/utils'
import { AuditTrail } from './Audits'
import { LinkedGrants } from './Grants'
import { ParameterEditor, SubjectPicker } from './Editors'
import { Issue, Result, StateTag, collect, useRead, useSubmission } from './Shared'
import { describe, standardKey, subjectRef, validParameters } from './values'

function Sources({ sources }: { sources: AccessSource[] }) {
  const manager = useCan('identity.grant.read')
  return <ul className="my-2 space-y-2">
    {sources.map((s, i) => <li key={i} className="space-y-1 rounded-xl bg-muted/70 p-4 text-sm leading-6">
      <p><strong>{s.role?.name || '角色来源'}</strong> · {s.validFrom ? dateTime(s.validFrom) : '起始时间未记录'} 至 {s.validUntil ? dateTime(s.validUntil) : '长期'}</p>
      {s.grantId && (manager ? <Link className="subtle-link" to="/system/grants/$id" params={{ id: s.grantId }}>授权 {s.grantId}</Link>
        : <p className="hint">来源 {s.grantId}</p>)}
      {!!s.groupIds.length && <p className="hint">条件组　{s.groupIds.join('、')}</p>}
    </li>)}
  </ul>
}

function Access({ access }: { access: EffectiveAccess }) {
  const modules = [...new Set(access.actions.map(a => a.code.split('.')[0]!))]
  return <section className="box space-y-5">
    <div>
      <h2 className="flex items-center gap-2"><ShieldCheck className="shrink-0 text-primary" />{access.subject?.label} · 权限来源</h2>
      <p className="hint mt-2">核对时刻 {dateTime(access.asOf)}（上海时间）
        {access.nextChangeAt && ' · 下次变化 ' + dateTime(access.nextChangeAt)} · 授权版本 {String(access.authorizationVersion)}</p>
    </div>
    {!access.actions.length && <p className="note">当前没有可用操作。</p>}
    {modules.map(module => <section className="divide-y rounded-xl border" key={module}>
      <h3 className="rounded-t-xl bg-muted/60 px-4 py-3">{module === 'identity' ? '后台管理' : module}</h3>
      {access.actions.filter(a => a.code.split('.')[0] === module).map(a => <details key={a.code} className="access-permission group px-4 open:pb-3">
        <summary className="grid items-center gap-x-3 gap-y-2 py-3 text-foreground hover:text-primary">
          <span>{a.code}</span>
          <span><StateTag tone={a.decision === Decision.DENY ? 'red' : a.decision === Decision.RESTRICTED ? 'amber' : 'green'}>
            {a.decision === Decision.DENY ? '拒绝' : a.decision === Decision.RESTRICTED ? '范围受限' : '允许'}
          </StateTag></span>
          <span className="hint">{a.sources.length} 个来源</span>
          <ChevronDown aria-hidden="true" size={18} className="text-muted-foreground transition-transform group-open:rotate-180" />
        </summary>
        <Sources sources={a.sources} />
        {a.groups.map((g, i) => <div className="my-2 text-sm" key={i}>
          <p>条件组 {g.id}　{g.description}</p>
          {!!g.conditions.length && <p>{g.conditions.map(describe).join(' 且 ')}</p>}
          {!!g.dependencies.length && <p>同时满足本条授权的 {g.dependencies.join('、')}</p>}
          {g.grantId && <p className="hint">来源授权　{g.grantId}</p>}
        </div>)}
        {a.limitations.map((text, i) => <p className="note" key={i}>{text}</p>)}
      </details>)}
    </section>)}
  </section>
}

export function Mine() {
  const query = useRead(routes.getMyPermissions, {})
  return <>
    <Link className="subtle-link inline-flex gap-2" to="/account"><ArrowLeft size={18} />返回个人账号</Link>
    <PageHeader title="我的权限"><Refresh query={query} /></PageHeader>
    <Result query={query}>{data => <Access access={data.access!} />}</Result>
  </>
}

function Effective({ subject }: { subject: Pick<SubjectSummary, 'kind' | 'issuer' | 'id'> }) {
  const query = useRead(routes.getEffectivePermissions, { kind: subject.kind, issuer: subject.issuer, subjectId: subject.id })
  return <Result query={query}>{data => <Access access={data.access!} />}</Result>
}

export function UserAccess({ user }: { user: User }) {
  const [tab, choose] = useState('')
  const actor = useUser()
  const create = useCan('identity.grant.create') && user.id !== actor.id && user.status === UserStatus.ENABLED && user.passwordSet
  const linked = useCan('identity.grant.read')
  const effective = useCan('identity.grant.inspect')
  const audit = useCan('identity.audit.authorization.read')
  const tabs = [...(linked ? ['关联授权'] : []), ...(effective ? ['实际权限'] : []), ...(audit ? ['变更记录'] : [])]
  if (!tabs.length && !create) return null
  return <>
    <div className="access-tabs">{!linked && create && <Button asChild>
      <Link to="/system/grants/new" search={{ subjectId: user.id }}>新增授权</Link>
    </Button>}{tabs.map(t =>
      <Button key={t} variant={t === tab ? 'default' : 'outline'} aria-pressed={t === tab} onClick={() => choose(t === tab ? '' : t)}>{t}</Button>)}
    </div>
    {linked && tab === '关联授权' && <LinkedGrants user={user} />}
    {effective && tab === '实际权限' && <Effective subject={{ kind: SubjectKind.USER, issuer: 'identity', id: user.id }} />}
    {audit && tab === '变更记录' && <AuditTrail subjectId={user.id} />}
  </>
}

function ContextParameter({ field, value, change }: { field: ContextField; value?: Parameters; change(p: Parameters): void }) {
  const definition = create(ScopeDefinitionSchema, { name: field.label, parameterType: field.parameterType, editorKey: standardKey(field.parameterType) })
  return <fieldset className="rounded-lg border p-3">
    <legend className="px-2 text-sm">{field.label} · {field.domain} · {field.required ? '必填' : '选填'}</legend>
    <ParameterEditor context definition={definition} purpose={{ intent: Intent.SIMULATE }} permissionCode="" value={value} change={change} />
  </fieldset>
}

export function Inspector() {
  const effective = useCan('identity.grant.inspect')
  const simulate = useCan('identity.grant.simulate')
  const [selected, select] = useState<SubjectSummary[]>([])
  const [code, setCode] = useState('')
  const [target, setTarget] = useState('')
  const [context, set] = useState<Record<string, Parameters>>({})
  const [result, show] = useState<Inspection>()
  const { error, pending, run } = useSubmission()
  const subject = selected[0]
  const kind = subject?.kind ?? SubjectKind.USER
  const directory = useQuery({
    queryKey: ['actions', ...useIdentityKey(), Intent.SIMULATE, kind, subject?.issuer, subject?.id],
    enabled: simulate,
    queryFn: ({ signal }) => collect<SimulationCandidate>(async page => {
      const data = await api(routes.listPermissions, { page, pageSize: 100, intent: Intent.SIMULATE, kind }, signal, true)
      return { items: data.candidates, total: data.total }
    }),
  })
  const action = directory.data?.find(p => p.code === code)
  const optionalTarget = action?.inspectionMode === InspectionMode.GLOBAL && !!action.targetDomain
  const needsTarget = action?.inspectionMode === InspectionMode.TARGET || action?.inspectionMode === InspectionMode.TRANSFER ||
    (optionalTarget && !!target.trim())
  const fields = optionalTarget && !needsTarget ? [] : action?.contextFields ?? []
  const valid = !!subject && !!action && (!needsTarget || !!target.trim()) &&
    fields.every(f => (!f.required && !context[f.name]) || validParameters(f.parameterType, context[f.name]))
  function reset(next: string) { setCode(next); setTarget(''); set({}); show(undefined) }
  const inspect = () => run(async () => {
    if (!subject || !action || !valid) return
    show(undefined)
    const response = await api(routes.inspectAccess, {
      subject: subjectRef(subject), permissionCode: code, targetRef: needsTarget ? { domain: action.targetDomain || action.scopeDomain, id: target.trim() } : undefined,
      context: fields.filter(f => context[f.name]).map(f => ({ name: f.name, value: context[f.name] })),
    })
    show(response.inspection)
  })
  return <>
    <PageHeader title="权限检查" />
    <p className="hint">检查当前时刻的真实权限。不会以目标身份登录，也不会执行选定的操作。</p>
    <fieldset disabled={pending} className="access-inspection">
      <div className="grid items-start gap-5">
        <section className="box space-y-4">
          <h2 className="flex items-center gap-2"><UsersRound size={21} className="text-primary" />选择主体</h2>
          <SubjectPicker selected={selected} intent={simulate ? Intent.SIMULATE : Intent.INSPECT} change={v => { select(v); reset('') }} />
        </section>
        {simulate && <div className="min-w-0 space-y-5">
          <section className="box space-y-5">
            <h2 className="flex items-center gap-2"><ScanSearch size={21} className="text-primary" />检查条件</h2>
            <Result query={directory}>{permissions => <label>检查操作
              <select value={code} onChange={e => reset(e.target.value)}>
                <option value="">请选择操作</option>{permissions.map(p => <option value={p.code} key={p.code}>{p.name} · {p.code}</option>)}
              </select>
            </label>}</Result>
            {optionalTarget && <p className="hint">不填目标仅检查功能授权。填写目标后，将按当前状态和路径核实实际资格。</p>}
            {(needsTarget || optionalTarget) && <label>目标 ID<input autoComplete="off" placeholder={action?.targetDomain || action?.scopeDomain} value={target}
              onChange={e => { show(undefined); setTarget(e.target.value); if (!e.target.value.trim()) set({}) }} /></label>}
            {fields.map(f => <ContextParameter field={f} key={f.name} value={context[f.name]}
              change={value => {
                show(undefined)
                const next = { ...context, [f.name]: value }
                if (!f.required && !validParameters(f.parameterType, value)) delete next[f.name]
                set(next)
              }} />)}
            <Issue error={error} />
            <Button className="w-full" disabled={!valid || pending} onClick={inspect}><ScanSearch />模拟检查</Button>
          </section>
          {result && <section className="box space-y-3" aria-live="polite">
            <h2 className="flex items-center gap-2">
              {result.decision === InspectionDecision.ALLOW ? <><CheckCircle2 className="text-green-700" />允许执行</> : <><CircleX className="text-destructive" />拒绝执行</>}
            </h2>
            <p className="hint">{dateTime(result.asOf)}（上海时间） · {result.reasonCodes.join('、')}</p>
            {result.reasonCodes.includes('FEATURE_ONLY') && <p className="note">仅核对功能授权，未核对具体对象。</p>}
            <p>匹配来源 {result.matchedSources.length} 项</p>
            <Sources sources={result.matchedSources} />
            {!!result.failedConditions.length && <p className="note">未命中条件　{result.failedConditions.join('、')}</p>}
          </section>}
        </div>}
      </div>
    </fieldset>
    {effective && subject && <Effective subject={subject} />}
  </>
}
