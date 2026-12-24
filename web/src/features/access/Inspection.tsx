import { useState } from 'react'
import { useQuery } from '@tanstack/react-query'
import { Link } from '@tanstack/react-router'
import { create } from '@bufbuild/protobuf'
import { IconArrowLeft, IconCircleCheck, IconCircleX, IconZoomScan, IconShieldCheck, IconUsers } from '@tabler/icons-react'
import { inspectionIntents } from '@/app/extensions'
import { api, useCan, useIdentityKey, useUser } from '@/app/session'
import { AccordionItem, Button, StateTag } from '@/components/ui'
import { PageHeader, Refresh } from '@/components/layout'
import { Decision, InspectionDecision, type AccessSource, type EffectiveAccess, type Inspection } from '@/gen/identity/v1/authorization_pb'
import { InspectionMode, SubjectKind, type ContextField, type SubjectSummary } from '@/gen/identity/v1/permission_pb'
import { Intent, ParametersSchema, ScopeDefinitionSchema, type Parameters, type SimulationCandidate } from '@/gen/identity/v1/scope_pb'
import { UserStatus, type User } from '@/gen/identity/v1/user_pb'
import { routes } from '@/lib/client'
import { dateTime } from '@/lib/utils'
import { AuditTrail } from './Audits'
import { LinkedGrants } from './Grants'
import { ParameterEditor, SubjectPicker } from './Editors'
import { AccessTabs, Issue, Result, collect, useRead, useSubmission } from './Shared'
import { describe, standardKey, subjectRef, validParameters } from './values'

function Sources({ sources }: { sources: AccessSource[] }) {
  const manager = useCan('identity.grant.read')
  if (!sources.length) return null
  return <ul className="list-group list-group-sm mt-3 text-break">
    {sources.map((s, i) => <li key={i} className="list-group-item">
      <div><strong>{s.role?.name || '角色来源'}</strong> · {s.validFrom ? dateTime(s.validFrom) : '起始时间未记录'} 至 {s.validUntil ? dateTime(s.validUntil) : '长期'}</div>
      {s.grantId && (manager ? <Link className="link-primary" to="/system/grants/$id" params={{ id: s.grantId }}>授权 {s.grantId}</Link>
        : <div className="text-secondary">来源 {s.grantId}</div>)}
      {!!s.groupIds.length && <div className="text-secondary">条件组　{s.groupIds.join('、')}</div>}
    </li>)}
  </ul>
}

function Access({ access }: { access: EffectiveAccess }) {
  const modules = [...new Set(access.actions.map(a => a.code.split('.')[0]!))]
  return <section className="card text-break">
    <div className="card-header flex-wrap justify-content-between gap-2">
      <h2 className="card-title"><IconShieldCheck className="icon me-2" />{access.subject?.label} · 权限来源</h2>
      <div className="text-secondary">核对时刻 {dateTime(access.asOf)}（上海时间）
        {access.nextChangeAt && ' · 下次变化 ' + dateTime(access.nextChangeAt)} · 授权版本 {String(access.authorizationVersion)}</div>
    </div>
    {!access.actions.length && <div className="empty">当前没有可用操作。</div>}
    {modules.map(module => <section className="list-group list-group-flush" key={module}>
      <h3 className="list-group-header mb-0">{module === 'identity' ? '后台管理' : module}</h3>
      {access.actions.filter(a => a.code.split('.')[0] === module).map(a => <AccordionItem key={a.code} className="access-permission"
        title={<span className="access-permission-title d-grid align-items-center gap-2">
          <span>{a.code}</span>
          <span><StateTag tone={a.decision === Decision.DENY ? 'red' : a.decision === Decision.RESTRICTED ? 'amber' : 'green'}>
            {a.decision === Decision.DENY ? '拒绝' : a.decision === Decision.RESTRICTED ? '范围受限' : '允许'}
          </StateTag></span>
          <span className="text-secondary">{a.sources.length} 个来源</span>
        </span>}>
        <Sources sources={a.sources} />
        {a.groups.map((g, i) => <div className="mt-3" key={i}>
          <div>条件组 {g.id}　{g.description}</div>
          {!!g.conditions.length && <div>{g.conditions.map(describe).join(' 且 ')}</div>}
          {!!g.dependencies.length && <div>同时满足本条授权的 {g.dependencies.join('、')}</div>}
          {g.grantId && <div className="text-secondary">来源授权　{g.grantId}</div>}
        </div>)}
        {a.limitations.map((text, i) => <p className="alert alert-warning" key={i}>{text}</p>)}
      </AccordionItem>)}
    </section>)}
  </section>
}

export function Mine() {
  const query = useRead(routes.getMyPermissions, {})
  return <>
    <Link className="link-primary d-inline-flex align-items-center gap-2" to="/account"><IconArrowLeft className="icon" />返回个人账号</Link>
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
    {!linked && create && <Button asChild>
      <Link to="/system/grants/new" search={{ subjectId: user.id }}>新增授权</Link>
    </Button>}
    <AccessTabs tabs={tabs} active={tab} choose={name => choose(name === tab ? '' : name)} />
    {linked && tab === '关联授权' && <LinkedGrants user={user} />}
    {effective && tab === '实际权限' && <Effective subject={{ kind: SubjectKind.USER, issuer: 'identity', id: user.id }} />}
    {audit && tab === '变更记录' && <AuditTrail subjectId={user.id} />}
  </>
}

function ContextParameter({ field, value, change }: { field: ContextField; value?: Parameters; change(p: Parameters): void }) {
  const definition = create(ScopeDefinitionSchema, { name: field.label, parameterType: field.parameterType, editorKey: standardKey(field.parameterType) })
  return <fieldset className="form-fieldset">
    <legend className="form-label text-break">{field.label} · {field.domain} · {field.required ? '必填' : '选填'}</legend>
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
  const intents = inspectionIntents(code)
  const intent = context.intent?.value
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
    <fieldset disabled={pending} className="access-inspection">
      <div className="d-grid align-items-start gap-3">
        <section className="card">
          <div className="card-header">
            <h2 className="card-title"><IconUsers className="icon me-2" />选择主体</h2>
          </div>
          <div className="card-body">
            <SubjectPicker selected={selected} intent={simulate ? Intent.SIMULATE : Intent.INSPECT} change={v => { select(v); reset('') }} />
          </div>
        </section>
        {simulate && <div className="min-w-0 space-y-4">
          <section className="card">
            <div className="card-header">
              <h2 className="card-title"><IconZoomScan className="icon me-2" />检查条件</h2>
            </div>
            <div className="card-body d-flex flex-column gap-3">
              <Result query={directory}>{permissions => <label className="d-block"><span className="form-label">检查操作</span>
                <select className="form-select" value={code} onChange={e => reset(e.target.value)}>
                  <option value="">请选择操作</option>{permissions.map(p => <option value={p.code} key={p.code}>{p.name} · {p.code}</option>)}
                </select>
              </label>}</Result>
              {(needsTarget || optionalTarget) && <label><span className="form-label">目标 ID</span>
                <input className="form-control" autoComplete="off" placeholder={action?.targetDomain || action?.scopeDomain} value={target}
                  onChange={e => { show(undefined); setTarget(e.target.value); if (!e.target.value.trim()) set({}) }} /></label>}
              {optionalTarget && <div className="form-hint">留空仅检查功能授权。</div>}
              {fields.map(f => f.name === 'intent' && intents ? <label key={f.name}>
                <span className="form-label">{f.label}</span>
                <select className="form-select" value={intent?.case === 'stringValue' ? intent.value : ''} onChange={e => {
                  show(undefined)
                  set(e.target.value ? { intent: create(ParametersSchema, { value: { case: 'stringValue', value: e.target.value } }) } : {})
                }}>
                  <option value="">{f.required ? '选择模拟意图' : '本机历史'}</option>
                  {Object.entries(intents).map(([value, label]) => <option value={value} key={value}>{label}</option>)}
                </select>
              </label> : <div key={f.name}>
                <ContextParameter field={f} value={context[f.name]}
                change={value => {
                  show(undefined)
                  const next = { ...context, [f.name]: value }
                  if (!f.required && !validParameters(f.parameterType, value)) delete next[f.name]
                  set(next)
                }} />
                {!f.required && context[f.name] && <Button variant="link" onClick={() => {
                  const next = { ...context }
                  delete next[f.name]
                  set(next)
                  show(undefined)
                }}>清除{f.label}</Button>}
              </div>)}
              <Issue error={error} />
              <Button className="w-100" disabled={!valid || pending} onClick={inspect}><IconZoomScan className="icon" />模拟检查</Button>
            </div>
          </section>
          {result && <section className="card card-body text-break" aria-live="polite">
            <h2 className="card-title">
              {result.decision === InspectionDecision.ALLOW ? <><IconCircleCheck className="icon me-2 text-success" />允许执行</> : <><IconCircleX className="icon me-2 text-danger" />拒绝执行</>}
            </h2>
            <p className="text-secondary">{dateTime(result.asOf)}（上海时间） · {result.reasonCodes.join('、')}</p>
            {result.reasonCodes.includes('FEATURE_ONLY') && <p className="alert alert-warning">仅核对功能授权，未核对具体对象。</p>}
            <p>匹配来源 {result.matchedSources.length} 项</p>
            <Sources sources={result.matchedSources} />
            {!!result.failedConditions.length && <p className="alert alert-warning">未命中条件　{result.failedConditions.join('、')}</p>}
          </section>}
        </div>}
      </div>
    </fieldset>
    {effective && subject && <Effective subject={subject} />}
  </>
}
