import { useState } from 'react'
import { Link } from '@tanstack/react-router'
import { IconArrowLeft, IconFileTime } from '@tabler/icons-react'
import { issuers } from '@/app/extensions'
import { useListDraft, usePrivateSession } from '@/app/session'
import { AuditCategory as Category, AuditResult, type AuditEvent } from '@/gen/identity/v1/audit_pb'
import { SubjectKind, type SubjectRef } from '@/gen/identity/v1/permission_pb'
import { routes } from '@/lib/client'
import { dateTime } from '@/lib/utils'
import { keywordSchema } from '@/lib/validation'
import { DetailGrid, PageHeader, Refresh } from '@/components/layout'
import { AccordionItem, StateTag } from '@/components/ui'
import { DataList, Empty, FilterBar, Pagination, usePageCorrection } from '@/components/list'
import { firstPage, hasDraft, Result, useFilters, useRead } from './Shared'
import { instant } from './values'

const labels: Record<AuditResult, string> = {
  [AuditResult.UNSPECIFIED]: '未知', [AuditResult.SUCCESS]: '成功', [AuditResult.FAILURE]: '失败', [AuditResult.UNKNOWN]: '待核对',
}
const who = (item?: SubjectRef) => item ? item.issuer + ' / ' + item.id : '未记录'
const party = (issuer: string) => issuer === 'identity' ? SubjectKind.USER : SubjectKind.APPLICATION
const categoryLabel = (category: Category) => category === Category.SECURITY ? '安全事件' : '授权变更'
const actionLabel = (action: string) => action === 'TransferAdmin' ? '超级管理员交接 · TransferAdmin' : action
const initial = { ...firstPage, keyword: '', category: Category.AUTHORIZATION as Category, action: '', result: '' as '' | keyof typeof AuditResult,
  actorId: '', actorIssuer: 'identity', subjectId: '', subjectIssuer: 'identity', targetType: '', targetId: '',
  requestId: '', clientRequestId: '', batchId: '', operationId: '', itemId: '', from: '', until: '' }
export type AuditFilter = { clientRequestId?: string; batchId?: string; targetId?: string; targetType?: 'ROLE' | 'GRANT'; subjectId?: string }

const identifiers = [
  ['actorId', '操作者 ID'], ['subjectId', '接收方 ID'], ['targetType', '目标类型'], ['targetId', '目标 ID'],
  ['requestId', '请求编号'], ['clientRequestId', '操作编号'], ['batchId', '批次编号'],
  ['operationId', '业务操作编号'], ['itemId', '批次项编号'],
] as const

export function AuditTrail(filter: AuditFilter) {
  return <Audits key={JSON.stringify(filter)} filter={filter} embedded />
}

export function Audits({ filter = {}, embedded = false }: { filter?: AuditFilter; embedded?: boolean }) {
  const { permissions } = usePrivateSession()
  const categories = [
    ...(permissions.includes('identity.audit.authorization.read') ? [Category.AUTHORIZATION] : []),
    ...(permissions.includes('identity.audit.security.read') ? [Category.SECURITY] : []),
  ]
  const defaults = { ...initial, category: categories[0] ?? Category.AUTHORIZATION }
  const start = { ...defaults, ...filter }
  const context = JSON.stringify(['identity.audits', categories, embedded ? 'embedded' : 'list', filter.targetType, filter.targetId,
    filter.subjectId, filter.batchId, filter.clientRequestId])
  const [v, change] = useFilters(context, start)
  const [draft, set] = useListDraft(context + '.filters', v)
  const [expanded, setExpanded] = useState(() => new Set<string>())
  const toggleSummary = (id: string) => setExpanded(current => {
    const next = new Set(current)
    if (next.has(id)) next.delete(id)
    else next.add(id)
    return next
  })
  const [error, setError] = useState<{ field: 'keyword' | 'until'; message: string }>()
  const { page, pageSize, category, result } = v
  const query = useRead(routes.listAuthorizationAudits, {
    page, pageSize, keyword: v.keyword || undefined, category, action: v.action || undefined,
    actorId: v.actorId || undefined, actorKind: v.actorId ? party(v.actorIssuer) : undefined, actorIssuer: v.actorId ? v.actorIssuer : undefined,
    subjectId: v.subjectId || undefined, subjectKind: v.subjectId ? party(v.subjectIssuer) : undefined, subjectIssuer: v.subjectId ? v.subjectIssuer : undefined,
    targetType: v.targetType || undefined, targetId: v.targetId || undefined, result: result ? AuditResult[result] : undefined,
    requestId: v.requestId || undefined, clientRequestId: v.clientRequestId || undefined, batchId: v.batchId || undefined,
    operationId: v.operationId || undefined, itemId: v.itemId || undefined,
    from: instant(v.from), until: instant(v.until),
  })
  usePageCorrection(page, pageSize, !query.isFetching && query.isSuccess ? query.data.total : undefined, change)
  const apply = (next: typeof v) => {
    const keyword = keywordSchema.safeParse(next.keyword)
    if (!keyword.success) { setError({ field: 'keyword', message: keyword.error.issues[0]!.message }); return }
    const from = instant(next.from), until = instant(next.until)
    if (from && until && (until.seconds <= from.seconds || until.seconds - from.seconds > 7776000n)) {
      setError({ field: 'until', message: '截止须晚于开始，每次最多查询 90 日。' })
      return
    }
    const applied = { ...next, keyword: keyword.data, page: 1, pageSize }
    setError(undefined); set(applied); change(applied)
  }
  const remove = (patch: Partial<typeof v>) => () => {
    setError(undefined)
    set({ ...draft, ...patch })
    change(patch)
  }
  const locked = (key: string) => embedded && !!filter[key as keyof AuditFilter]
  const active = [
    ...(category !== start.category ? [{ label: categoryLabel(category), clear: remove({ category: start.category }) }] : []),
    ...(v.keyword ? [{ label: '关键词 ' + v.keyword, clear: remove({ keyword: '' }) }] : []),
    ...(v.action ? [{ label: '操作 ' + v.action, clear: remove({ action: '' }) }] : []),
    ...(result ? [{ label: labels[AuditResult[result]], clear: remove({ result: '' }) }] : []),
    ...identifiers.flatMap(([key, label]) => {
      const issuer = key === 'actorId' ? 'actorIssuer' : key === 'subjectId' ? 'subjectIssuer' : undefined
      const value = issuer ? v[issuer] + ' / ' + v[key] : v[key]
      return v[key] ? [{ label: label + ' ' + value, clear: locked(key) ? undefined
        : remove(issuer ? { [key]: '', [issuer]: 'identity' } : { [key]: '' }) }] : []
    }),
    ...(v.from ? [{ label: '开始 ' + v.from.replace('T', ' '), clear: remove({ from: '' }) }] : []),
    ...(v.until ? [{ label: '截止 ' + v.until.replace('T', ' '), clear: remove({ until: '' }) }] : []),
  ]
  return <section className="space-y-4" aria-label="审计事件">
    {!embedded && <PageHeader title="权限审计"><Refresh query={query} /></PageHeader>}
    <div className="card">
      {embedded && <PageHeader title="变更记录" embedded><Refresh query={query} /></PageHeader>}
      <FilterBar onApply={() => apply(draft)} onReset={() => apply(embedded ? start : defaults)} active={active}
        pending={hasDraft(v, draft)} error={error?.message}
        search={<label><span className="form-label">关键词</span>
          <input className={error?.field === 'keyword' ? 'form-control is-invalid' : 'form-control'} type="search" autoComplete="off" placeholder="搜索审计事件" value={draft.keyword}
            aria-invalid={error?.field === 'keyword'} onChange={e => { setError(undefined); set({ ...draft, keyword: e.target.value }) }} /></label>}
        extra={<>
          <label><span className="form-label">操作名称</span>
            <input className="form-control" autoComplete="off" value={draft.action} onChange={e => set({ ...draft, action: e.target.value })} /></label>
          {issuers().length > 0 && (['actorIssuer', 'subjectIssuer'] as const).map(key =>
            <label key={key}><span className="form-label">{key === 'actorIssuer' ? '操作者' : '接收方'}提供方</span>
              <select className="form-select" value={draft[key]} disabled={key === 'subjectIssuer' && locked('subjectId')}
                onChange={e => set({ ...draft, [key]: e.target.value })}>
                <option value="identity">用户</option>{issuers().map(x => <option key={x}>{x}</option>)}
              </select>
            </label>)}
          {identifiers.map(([key, label]) =>
            <label key={key}><span className="form-label">{label}</span>
              <input className="form-control" autoComplete="off" readOnly={locked(key)}
                value={draft[key]} onChange={e => set({ ...draft, [key]: e.target.value })} /></label>)}
          {(['from', 'until'] as const).map(key => <label key={key}><span className="form-label">{key === 'from' ? '开始' : '截止'}（上海时间）</span>
            <input className={error?.field === key ? 'form-control is-invalid' : 'form-control'} type="datetime-local" step="1" value={draft[key]} aria-invalid={error?.field === key}
              onChange={e => { setError(undefined); set({ ...draft, [key]: e.target.value }) }} /></label>)}
          <span className="form-hint col-span-full">默认最近 7 日，每次最多 90 日。</span>
        </>}>
        <label><span className="form-label">事件类别</span>
          <select className="form-select" value={draft.category}
            onChange={e => apply({ ...draft, category: e.target.value === String(Category.SECURITY) ? Category.SECURITY : Category.AUTHORIZATION })}>
            {categories.map(c => <option key={c} value={c}>{categoryLabel(c)}</option>)}
          </select>
        </label>
        <label><span className="form-label">结果</span>
          <select className="form-select" value={draft.result} onChange={e => set({ ...draft, result: e.target.value as typeof result })}>
            <option value="">全部结果</option>{Object.entries(AuditResult).filter(([, n]) => n).map(([key, n]) => <option key={key} value={key}>{labels[n]}</option>)}
          </select>
        </label>
      </FilterBar>
      <Result query={query}>{data => <>
        <DataList label="审计事件" records={data.events} recordKey={e => e.id} fullWidth={960}
          empty={<Empty total={data.total} noun="审计事件" filtered={active.some(f => f.clear)} />}
          fields={[
            { key: 'time', label: '时间（上海时间）', kind: 'subtitle', width: 136, render: e => dateTime(e.occurredAt) },
            { key: 'action', label: '操作', kind: 'identity', width: 162, render: e =>
              <Link className="link-primary" to="/system/audits/$id" params={{ id: e.id }}
                search={{ batchId: filter.batchId, clientRequestId: filter.clientRequestId }}>{actionLabel(e.action)}</Link> },
            { key: 'actor', label: '操作者', width: 134, compactDetail: true, render: e => who(e.actor) },
            { key: 'subject', label: '接收方', kind: 'secondary', width: 134, render: e => who(e.subject) },
            { key: 'target', label: '目标', width: 144, render: e => [e.targetType, e.targetId].filter(Boolean).join(' ') || '未记录' },
            { key: 'result', label: '结果', kind: 'status', width: 96, render: e =>
              <StateTag tone={e.result === AuditResult.SUCCESS ? 'green' : e.result === AuditResult.FAILURE ? 'red' : 'amber'}>{labels[e.result]}</StateTag> },
            { key: 'request', label: '请求编号', kind: 'secondary', width: 154, render: e => <>
              <span className="text-secondary">{e.requestId || '未记录'}</span>
              <AccordionItem title="编号与差异" label={'编号与差异 ' + e.id} open={expanded.has(e.id)} onOpenChange={() => toggleSummary(e.id)}>
                {e.clientRequestId && <p>操作编号　{e.clientRequestId}</p>}
                {e.operationId && <p>业务操作编号　{e.operationId}</p>}
                {e.itemId && <p>批次项编号　{e.itemId}</p>}
                {e.batchId && <p>批次编号　{e.batchId}</p>}
                <p className="whitespace-pre-wrap">{e.changeSummary || '无变更摘要'}</p>
              </AccordionItem>
            </> },
          ]} />
        <Pagination page={page} pageSize={pageSize} total={data.total} change={change} />
      </>}</Result>
    </div>
  </section>
}

function EventDetails({ event }: { event: AuditEvent }) {
  const fields = [
    ['事件类别', categoryLabel(event.category)], ['发生时间（上海时间）', dateTime(event.occurredAt)], ['操作', actionLabel(event.action)],
    ['操作者', who(event.actor)], ['接收方', who(event.subject)], ['目标', [event.targetType, event.targetId].join(' ')],
    ['结果', labels[event.result]], ['原因', event.reason], ['来源', event.source],
    ['变更前版本', event.versionBefore?.toString()], ['变更后版本', event.versionAfter?.toString()], ['批次编号', event.batchId],
    ['请求编号', event.requestId], ['操作编号', event.clientRequestId], ['事件 ID', event.id],
    ['业务操作编号', event.operationId], ['批次项编号', event.itemId],
  ] as const
  let summary = event.changeSummary
  try { summary = JSON.stringify(JSON.parse(summary), null, 2) } catch { /* Older events can use plain text. */ }
  return <>
    <section className="card">
      <div className="card-body">
        <DetailGrid>{fields.map(([key, value]) => <div key={key} className="datagrid-item">
          <dt className="datagrid-title">{key}</dt><dd className="datagrid-content text-break">{value || '未记录'}</dd>
        </div>)}</DetailGrid>
      </div>
      <div className="card-body">
        <h2 className="card-title"><IconFileTime className="icon me-2" />变更摘要</h2>
        <pre className="max-h-96 overflow-auto text-break whitespace-pre-wrap mb-0">{summary || '无'}</pre>
      </div>
    </section>
    {event.batchId && <AuditTrail batchId={event.batchId} />}
  </>
}

export function AuditDetail({ id, filter }: { id: string; filter: AuditFilter }) {
  const query = useRead(routes.getAuthorizationAudit, { id })
  return <>
    <Link className="link-primary d-inline-flex align-items-center gap-2" to="/system/audits" search={filter}><IconArrowLeft className="icon" />返回审计列表</Link>
    <PageHeader title="审计详情" />
    <Result query={query}>{data => <EventDetails event={data.event!} />}</Result>
  </>
}
