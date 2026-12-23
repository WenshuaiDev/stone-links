import { useRef, useState, type ReactNode } from 'react'
import { Link, useBlocker } from '@tanstack/react-router'
import { useQuery, type UseQueryResult } from '@tanstack/react-query'
import { create, toJson, type DescMessage, type MessageInitShape } from '@bufbuild/protobuf'
import { ListState } from '@/components/list'
import { api, listMemory, useCan, useIdentityKey } from '@/app/session'
import { Problem } from '@/components/Feedback'
import { Button, Panel } from '@/components/ui'
import { FormActions } from '@/components/layout'
import { ApiFailure, type Endpoint, routes } from '@/lib/client'
import type { Permission } from '@/gen/identity/v1/permission_pb'
import type { Role } from '@/gen/identity/v1/role_pb'
import './access.css'

export function useRead<I extends DescMessage, O extends DescMessage>(
  route: Endpoint<I, O>, input: MessageInitShape<I>, enabled = true,
) {
  const key = useIdentityKey()
  const params = toJson(route.rpc.input, create(route.rpc.input, input), { alwaysEmitImplicit: true })
  return useQuery({
    queryKey: [route.rpc.parent.typeName, route.rpc.name, ...key, params], enabled,
    queryFn: ({ signal }) => api(route, input, signal),
  })
}

// Resolve dependencies against the complete directory. A single page would
// silently drop selected operations when more modules are installed.
export async function collect<T>(fetchPage: (page: number) => Promise<{ items: T[]; total: bigint }>) {
  const result: T[] = []
  for (let page = 1; page <= 1_000_000; page++) {
    const next = await fetchPage(page)
    result.push(...next.items)
    if (BigInt(result.length) >= next.total) return result
    if (!next.items.length) break
  }
  throw new ApiFailure({})
}

export function useDirectory() {
  return useQuery({
    queryKey: ['directory', ...useIdentityKey()],
    queryFn: ({ signal }) => collect<Permission>(async page => {
      const data = await api(routes.listPermissions, { page, pageSize: 100 }, signal, true)
      return { items: data.permissions, total: data.total }
    }),
  })
}

export function useRoles(enabled = true) {
  return useQuery({
    queryKey: ['roleOptions', ...useIdentityKey()], enabled,
    queryFn: ({ signal }) => collect<Role>(async page => {
      const data = await api(routes.listRoles, { page, pageSize: 100 }, signal, true)
      return { items: data.roles, total: data.total }
    }),
  })
}

export function Result<T>({ query, children }: { query: UseQueryResult<T>; children(value: T): ReactNode }) {
  return <ListState pending={query.isPending} refreshing={query.isFetching}
    error={query.isError && <Problem error={query.error} onRetry={() => query.refetch()} />}>
    {query.isSuccess && children(query.data)}
  </ListState>
}

export function AccessTabs({ tabs, active, choose }: { tabs: string[]; active: string; choose(name: string): void }) {
  if (!tabs.length) return null
  return <ul className="nav nav-tabs">
    {tabs.map(name => <li key={name} className="nav-item">
      <button type="button" className={name === active ? 'nav-link active' : 'nav-link'}
        aria-pressed={name === active} onClick={() => choose(name)}>{name}</button>
    </li>)}
  </ul>
}

export const firstPage = { page: 1, pageSize: 20 }
export type Page = typeof firstPage
export function useFilters<T extends Page>(key: string, initial: T) {
  const [value, set] = useState(() => (listMemory.get(key) as T | undefined) ?? initial)
  const change = (patch: Partial<T>) => {
    const next = { ...value, page: 1, ...patch }
    listMemory.set(key, next)
    set(next)
  }
  return [value, change] as const
}

// Draft searches never include pagination. Only applied filters enter listMemory.
export function hasDraft<T extends Page>(applied: T, draft: T) {
  return (Object.keys(applied) as (keyof T)[]).some(k =>
    k !== 'page' && k !== 'pageSize' && applied[k] !== draft[k])
}

export function DraftGuard({ dirty }: { dirty: boolean }) {
  const blocker = useBlocker({ shouldBlockFn: () => dirty, withResolver: true, enableBeforeUnload: dirty })
  if (blocker.status !== 'blocked') return null
  return <Panel title="放弃未保存的修改？" onClose={blocker.reset}>
    <FormActions>
      <Button variant="outline" onClick={blocker.reset}>继续编辑</Button>
      <Button variant="destructive" onClick={blocker.proceed}>放弃修改</Button>
    </FormActions>
  </Panel>
}

export function useSubmission() {
  const busy = useRef(false)
  const [pending, setPending] = useState(false)
  const [error, setError] = useState<unknown>()
  const unknown = error instanceof ApiFailure && error.uncertain
  const run = async (operation: () => Promise<void>) => {
    if (busy.current || unknown) return
    busy.current = true
    setPending(true)
    setError(undefined)
    try { await operation() }
    catch (e) { setError(e) }
    finally { setPending(false); busy.current = false }
  }
  return { pending, run, error, unknown }
}

export function Issue({ error }: { error: unknown }) {
  const audit = useCan('identity.audit.authorization.read')
  if (!error) return null
  const apiError = error instanceof ApiFailure ? error : undefined
  return <Problem error={error}>
    {apiError?.issue?.violations.map((v, i) => <p key={i}>{v.field} {v.message}</p>)}
    {apiError?.issue?.code === 409 && <p>草稿保留。请重读最新记录，核对差异后重新确认。</p>}
    {apiError?.uncertain && <>
      <p>请保存编号，核对操作者、对象、内容和版本。没有唯一匹配记录时结果仍待核对。</p>
      {audit && <Link className="link-primary" to="/system/audits" target="_blank" rel="noopener noreferrer" search={{ clientRequestId: apiError.operationId }}>按操作编号查询审计</Link>}
    </>}
  </Problem>
}
