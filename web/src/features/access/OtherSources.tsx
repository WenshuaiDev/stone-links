import { useQuery } from '@tanstack/react-query'
import { Link } from '@tanstack/react-router'
import { timestampDate } from '@bufbuild/protobuf/wkt'
import { IconGitBranch } from '@tabler/icons-react'
import { api, useCan, useIdentityKey } from '@/app/session'
import { Problem } from '@/components/Feedback'
import { Decision, type AccessAction, type AccessSource } from '@/gen/identity/v1/authorization_pb'
import type { Grant } from '@/gen/identity/v1/grant_pb'
import { routes } from '@/lib/client'
import { dateTime } from '@/lib/utils'
import { describe, subjectKey } from './values'

export function useOtherSources(grant?: Grant) {
  const allowed = useCan('identity.grant.inspect')
  const subject = grant?.subject
  const input = { kind: subject?.kind, issuer: subject?.issuer, subjectId: subject?.id }
  const codes = [...new Set([...(grant?.bindings.map(b => b.permissionCode) ?? []), ...(grant?.missingPermissions ?? [])])]
  const enabled = allowed && !!subject && codes.length > 0
  // One snapshot for the entire subject, including dependencies and time boundaries.
  const query = useQuery({
    queryKey: [routes.getEffectivePermissions.rpc.parent.typeName, routes.getEffectivePermissions.rpc.name, ...useIdentityKey(), input],
    enabled,
    queryFn: ({ signal }) => api(routes.getEffectivePermissions, input, signal, true),
    refetchOnWindowFocus: true,
    refetchInterval: ({ state }) => {
      if (state.status !== 'success') return false
      const next = state.data?.access?.nextChangeAt
      return next ? Math.max(1000, Math.min(30000, timestampDate(next).getTime() - Date.now())) : 30000
    },
  })
  return { codes, allowed, enabled, query }
}

function Source({ source, action }: { source: AccessSource; action: AccessAction }) {
  const groups = action.groups.filter(g => g.grantId === (source.grantId ?? '') && source.groupIds.includes(g.id))
  return <li className="list-group-item">
    <div>{source.role?.name || '角色来源'} · {source.validFrom ? dateTime(source.validFrom) : '起始时间未记录'} 至 {source.validUntil ? dateTime(source.validUntil) : '长期'}（上海时间）</div>
    {source.grantId && <Link className="link-primary" to="/system/grants/$id" params={{ id: source.grantId }}>授权 {source.grantId}</Link>}
    {!groups.length && <div>{!source.groupIds.length && action.decision === Decision.ALLOW_ALL ? '范围不限，仍须满足操作限制' : '范围详情暂时无法核实'}</div>}
    {groups.map((group, i) => <div key={i}>
      <div>{group.description}</div>
      {!!group.conditions.length && <div>{group.conditions.map(describe).join(' 且 ')}</div>}
      {!!group.dependencies.length && <div>还须满足同一授权的 {group.dependencies.join('、')}</div>}
    </div>)}
  </li>
}

function Matches({ code, action, except }: { code: string; action?: AccessAction; except: string }) {
  const other = action?.sources.filter(s => s.grantId !== except) ?? []
  const unknown = action && (action.decision === Decision.UNSPECIFIED || (action.decision !== Decision.DENY && !action.sources.length))
  return <article aria-label={code} className="list-group-item">
    <h3 className="h4 mb-1">{code}</h3>
    {unknown ? <p className="alert alert-warning">其他有效来源暂时无法核实</p> :
      !action || action.decision === Decision.DENY || !other.length ? <div className="text-secondary">无其他有效来源</div> : <>
        <ul className="list-group list-group-sm">{other.map((s, i) => <Source key={i} source={s} action={action} />)}</ul>
        {action.limitations.map((text, i) => <div className="text-secondary" key={i}>{text}</div>)}
      </>}
  </article>
}

export function OtherSources({ grant, result }: { grant: Grant; result: ReturnType<typeof useOtherSources> }) {
  const simulate = useCan('identity.grant.simulate')
  const { codes, allowed, query } = result
  const access = query.data?.access
  return <section className="card text-break" aria-label="其他有效来源">
    <div className="card-header">
      <h2 className="card-title"><IconGitBranch className="icon me-2" />其他有效来源</h2>
    </div>
    {!codes.length ? <div className="card-body text-secondary">本条授权没有可比较的操作。</div> :
      !allowed ? <div className="card-body text-secondary">无权查看主体实际权限，其他来源未知。</div> :
      query.isFetching ? <div className="card-body" role="status">正在核对其他授权…</div> :
      query.isError || !grant.subject || !access?.subject || subjectKey(grant.subject) !== subjectKey(access.subject) ? <>
        <p className="alert alert-warning m-3">其他有效来源暂时无法核实</p>
        <Problem error={query.error} onRetry={() => query.refetch()} />
      </> : <>
        <div className="card-body">核对时刻 {dateTime(access.asOf)}（上海时间）。不同来源可能覆盖不同对象。
          {simulate && <Link className="link-primary ms-1" to="/system/grants/inspect">前往权限检查</Link>}
        </div>
        <div className="list-group list-group-flush">
          {codes.map(code => <Matches key={code} code={code} action={access.actions.find(a => a.code === code)} except={grant.id} />)}
        </div>
      </>}
  </section>
}
