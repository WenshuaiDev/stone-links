import { useQuery } from '@tanstack/react-query'
import { Link } from '@tanstack/react-router'
import { timestampDate } from '@bufbuild/protobuf/wkt'
import { GitBranch } from 'lucide-react'
import { api, useCan, useIdentityKey } from '@/app/session'
import { Problem } from '@/components/Feedback'
import { Decision, type AccessAction, type AccessSource } from '@/gen/identity/v1/authorization_pb'
import { GrantKind, type Grant } from '@/gen/identity/v1/grant_pb'
import { routes } from '@/lib/client'
import { dateTime } from '@/lib/utils'
import { describe, subjectKey } from './values'

export function useOtherSources(grant?: Grant) {
  const allowed = useCan('identity.grant.inspect')
  const subject = grant?.subject
  const input = { kind: subject?.kind, issuer: subject?.issuer, subjectId: subject?.id }
  const codes = [...new Set([...(grant?.bindings.map(b => b.permissionCode) ?? []), ...(grant?.missingPermissions ?? [])])]
  const enabled = allowed && !!subject && grant?.kind === GrantKind.CUSTOM && codes.length > 0
  // One snapshot for the entire subject, including dependencies and time boundaries.
  const query = useQuery({
    queryKey: [routes.getEffectivePermissions.rpc.name, ...useIdentityKey(), input],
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
  return <li className="space-y-1 rounded-xl bg-muted/70 p-4 text-sm leading-6">
    <p>{source.role?.name || '系统来源'} · {source.validFrom ? dateTime(source.validFrom) : '随身份生效'} 至 {source.validUntil ? dateTime(source.validUntil) : '长期'}（上海时间）</p>
    {source.grantId && <Link className="subtle-link" to="/system/grants/$id" params={{ id: source.grantId }}>授权 {source.grantId}</Link>}
    {!groups.length && <p>{!source.groupIds.length && action.decision === Decision.ALLOW_ALL ? '范围不限，仍须满足操作限制' : '范围详情暂时无法核实'}</p>}
    {groups.map((group, i) => <div key={i}>
      <p>{group.description}</p>
      {!!group.conditions.length && <p>{group.conditions.map(describe).join(' 且 ')}</p>}
      {!!group.dependencies.length && <p>还须满足同一授权的 {group.dependencies.join('、')}</p>}
    </div>)}
  </li>
}

function Matches({ code, action, except }: { code: string; action?: AccessAction; except: string }) {
  const other = action?.sources.filter(s => s.grantId !== except) ?? []
  const unknown = action && (action.decision === Decision.UNSPECIFIED || (action.decision !== Decision.DENY && !action.sources.length))
  return <article aria-label={code} className="space-y-2 border-t pt-4">
    <h3>{code}</h3>
    {unknown ? <p className="note">其他有效来源暂时无法核实</p> :
      !action || action.decision === Decision.DENY || !other.length ? <p className="hint">无其他有效来源</p> : <>
        <ul className="space-y-2">{other.map((s, i) => <Source key={i} source={s} action={action} />)}</ul>
        {action.limitations.map((text, i) => <p className="hint" key={i}>{text}</p>)}
      </>}
  </article>
}

export function OtherSources({ grant, result }: { grant: Grant; result: ReturnType<typeof useOtherSources> }) {
  const simulate = useCan('identity.grant.simulate')
  const { codes, allowed, query } = result
  const access = query.data?.access
  if (grant.kind !== GrantKind.CUSTOM) return null
  return <section className="box space-y-3 break-all" aria-label="其他有效来源">
    <h2 className="flex items-center gap-2"><GitBranch size={20} className="text-primary" />其他有效来源</h2>
    {!codes.length ? <p className="hint">本条授权没有可比较的操作。</p> :
      !allowed ? <p className="hint">没有查看主体实际权限的资格，其他来源未知。</p> :
      query.isFetching ? <p role="status">正在核对同一主体的其他授权…</p> :
      query.isError || !grant.subject || !access?.subject || subjectKey(grant.subject) !== subjectKey(access.subject) ? <>
        <p className="note">其他有效来源暂时无法核实</p>
        <Problem error={query.error} onRetry={() => query.refetch()} />
      </> : <>
        <p className="hint">核对时刻 {dateTime(access.asOf)}（上海时间）。以下仅列出该主体同一操作的其他来源。</p>
        <p>不同来源可能覆盖不同对象。请结合每条授权的范围和依赖，核实特定对象能否访问。
          {simulate && <Link className="subtle-link ml-1" to="/system/grants/inspect">前往权限检查</Link>}</p>
        {codes.map(code => <Matches key={code} code={code} action={access.actions.find(a => a.code === code)} except={grant.id} />)}
      </>}
  </section>
}
