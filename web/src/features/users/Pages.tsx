import { useEffect, useState } from 'react'
import { Link } from '@tanstack/react-router'
import { IconArrowLeft, IconPencil, IconPlus, IconUserCog } from '@tabler/icons-react'
import { saveFilters, useListDraft, usePrivateSession } from '@/app/session'
import { Button } from '@/components/ui'
import { PageHeader, Refresh } from '@/components/layout'
import {
  DataList, Empty, FilterBar, ListState, Pagination, RecordActions, usePageCorrection,
  type ActiveFilter, type ListField,
} from '@/components/list'
import { Pending, Problem } from '@/components/Feedback'
import { Avatar, PasswordStatus, Profile, Role, Status } from '@/components/Profile'
import type { User } from '@/gen/identity/v1/user_pb'
import { dateTime } from '@/lib/utils'
import { keywordSchema } from '@/lib/validation'
import { allowed, hasOperations } from './actions'
import { useRoles } from '../access/Shared'
import { UserAccess } from '../access/Inspection'
import { usePanels } from './Panels'
import { initial, loadFilters, useDetails, useUsers, type Filters } from './queries'

function roleSummary(user: User) {
  return user.roles.map(r => r.name).join('、') || '暂无有效角色'
}

function fieldsFor(owner: User, canReadRoles: boolean): ListField<User>[] {
  const fields: ListField<User>[] = [
    { key: 'username', label: '用户名', group: '账号', kind: 'subtitle', width: 166, render: user =>
      <div className="d-flex flex-wrap align-items-center gap-2">
        <Avatar user={user} />
        <Link to="/system/users/$id" params={{ id: user.id }} className="link-primary text-break">
          {user.username}
        </Link>
        {user.id === owner.id && <span className="badge bg-primary-lt">本人</span>}
      </div> },
    { key: 'name', label: '姓名', group: '账号', kind: 'identity', width: 106, render: user => user.displayName },
  ]
  if (canReadRoles) fields.push({
    key: 'roles', label: '角色', width: 140, render: user => <Role user={user} />, summary: roleSummary,
  })
  fields.push(
    { key: 'status', label: '账号状态', kind: 'status', group: '状态', width: 110, render: user => <Status user={user} /> },
    { key: 'password', label: '设密状态', kind: 'status', group: '状态', width: 100, render: user => <PasswordStatus user={user} /> },
    { key: 'login', label: '最后登录', kind: 'secondary', width: 148, render: user => dateTime(user.lastLoginAt) },
  )
  return fields
}

export function Users() {
  const { epoch, user: owner, permissions } = usePrivateSession()
  const canReadRoles = permissions.includes('identity.role.read')
  const roles = useRoles(canReadRoles)
  const [filters, setFilters] = useState(() => {
    const saved = loadFilters()
    return canReadRoles ? saved : { ...saved, role: '' }
  })
  const [keyword, setKeyword] = useListDraft('identity.users.list.keyword', filters.keyword)
  const [error, setError] = useState('')
  const { show, panel } = usePanels()
  const query = useUsers(filters)
  const { data, isFetching, isPending } = query
  const { pageSize, page, role, status } = filters

  useEffect(() => { saveFilters(epoch, filters) }, [filters, epoch])
  usePageCorrection(page, pageSize, !isFetching && query.isSuccess ? query.data.total : undefined, change)

  function change(fields: Partial<Filters>) {
    const next = { ...filters, page: 1, ...fields }
    setFilters(next)
    if (JSON.stringify(filters) === JSON.stringify(next)) void query.refetch()
  }
  function apply() {
    const result = keywordSchema.safeParse(keyword)
    if (!result.success) return setError(result.error.issues[0]!.message)
    setError('')
    setKeyword(result.data)
    change({ keyword: result.data })
  }
  const active: ActiveFilter[] = []
  if (filters.keyword) active.push({ label: '关键词 ' + filters.keyword, clear: () => {
    setKeyword(''); setError(''); change({ keyword: '' })
  } })
  if (status) active.push({ label: status === 'enabled' ? '已启用' : '已禁用', clear: () => change({ status: '' }) })
  if (canReadRoles && role) active.push({
    label: roles.data?.find(r => r.id === role)?.name ?? role,
    clear: () => change({ role: '' }),
  })
  return <>
    <PageHeader title="用户管理">
      <Refresh query={query} />
      {permissions.includes('identity.user.create') && <Button onClick={() => show({ type: 'edit' })}><IconPlus className="icon" />新增用户</Button>}
    </PageHeader>
    <section className="card" aria-label="用户列表">
      <FilterBar active={active} pending={keyword !== filters.keyword} error={error}
        onApply={apply} onReset={() => { setKeyword(''); setError(''); change(initial) }}
        search={<label><span className="form-label">关键词</span>
          <input className={error ? 'form-control is-invalid' : 'form-control'} type="search" autoComplete="off" placeholder="搜索用户名或姓名"
            value={keyword} onChange={e => { setKeyword(e.target.value); setError('') }} aria-invalid={!!error} /></label>}>
        <label><span className="form-label">账号状态</span>
          <select className="form-select" aria-label="账号状态" value={status} onChange={e => change({ status: e.target.value as Filters['status'] })}>
            <option value="">全部状态</option><option value="enabled">已启用</option><option value="disabled">已禁用</option>
          </select>
        </label>
        {canReadRoles && <label><span className="form-label">角色</span>
          <select className="form-select" aria-label="角色" value={role} onChange={e => change({ role: e.target.value })}>
            <option value="">全部角色</option>
            {roles.data?.map(r => <option key={r.id} value={r.id}>{r.name}（有效角色）</option>)}
          </select>
        </label>}
      </FilterBar>
      <Problem error={roles.error} onRetry={() => roles.refetch()} />
      <ListState pending={isPending} refreshing={isFetching} error={query.isError &&
        <Problem error={query.error} onRetry={() => query.refetch()}>{data && '刷新失败，请重新查询。'}</Problem>}>
        {data && <>
          <DataList label="用户列表" records={data.users} recordKey={user => user.id} fields={fieldsFor(owner, canReadRoles)}
            empty={<Empty total={data.total} filtered={!!active.length} noun="用户" />}
            actions={user => <RecordActions label={user.username}
              detail={<Link className="link-primary" aria-label={'详情 ' + user.username} to="/system/users/$id" params={{ id: user.id }}>详情</Link>}
              primary={allowed(user, 'update') && <Button size="sm" variant="link" aria-label={'编辑 ' + user.username}
                onClick={() => show({ type: 'edit', user })}>编辑</Button>}
              onMore={hasOperations(user) ? () => show({ type: 'menu', user }) : undefined} />}
          />
          <Pagination page={page} pageSize={pageSize} total={data.total} change={patch => change({
            ...patch, pageSize: (patch.pageSize ?? pageSize) as Filters['pageSize'],
          })} />
        </>}
      </ListState>
    </section>
    {panel}
  </>
}

export function UserDetail({ id }: { id: string }) {
  const { show, panel } = usePanels()
  const details = useDetails(id)
  const user = details.isError ? undefined : details.data
  const { user: owner, permissions } = usePrivateSession()
  const canReadRoles = permissions.includes('identity.role.read')
  return <>
    <Link className="link-primary d-inline-flex align-items-center gap-2" to="/system/users"><IconArrowLeft className="icon" />返回用户列表</Link>
    <PageHeader title="用户详情">
      {user && <>
        <Refresh query={details} />
        {allowed(user, 'update') && <Button variant="outline" onClick={() => show({ type: 'edit', user })}><IconPencil className="icon" />编辑资料</Button>}
        {hasOperations(user) && <Button onClick={() => show({ type: 'menu', user })}><IconUserCog className="icon" />账号操作</Button>}
      </>}
    </PageHeader>
    {details.isPending && <Pending>正在读取用户资料…</Pending>}
    <Problem error={details.error} onRetry={() => details.refetch()} />
    {user && <Profile user={user} roles={canReadRoles || user.id === owner.id} />}
    {user && <UserAccess user={user} />}
    {panel}
  </>
}
