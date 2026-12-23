import { useEffect, useState } from 'react'
import { Link } from '@tanstack/react-router'
import { ArrowLeft, PencilLine, Plus, UserCog } from 'lucide-react'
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
import { dateTime, roleName } from '@/lib/utils'
import { keywordSchema } from '@/lib/validation'
import { allowed, hasOperations } from './actions'
import { useRoles } from '../access/Shared'
import { UserAccess } from '../access/Inspection'
import { usePanels } from './Panels'
import { initial, loadFilters, useDetails, useUsers, type Filters } from './queries'

function roleSummary(user: User) {
  const custom = user.roles.filter(r => !r.code.startsWith('identity.'))
  return custom.length ? roleName(user.platformAdmin) + '、' + custom[0]!.name + '（共 ' + (custom.length + 1) + ' 项）'
    : roleName(user.platformAdmin)
}

function fieldsFor(owner: User): ListField<User>[] {
  const fields: ListField<User>[] = [
    { key: 'username', label: '用户名', group: '账号', kind: 'subtitle', width: 166, render: user =>
      <div className="flex min-w-0 flex-wrap items-center gap-1.5">
        <Avatar user={user} />
        <Link to="/system/users/$id" params={{ id: user.id }} className="font-medium break-all text-primary hover:underline">
          {user.username}
        </Link>
        {user.id === owner.id && <span className="rounded-md bg-primary/8 px-1.5 py-0.5 text-sm text-primary">本人</span>}
      </div> },
    { key: 'name', label: '姓名', group: '账号', kind: 'identity', width: 106, render: user => user.displayName },
  ]
  if (owner.platformAdmin) fields.push({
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
  const roles = useRoles(owner.platformAdmin)
  const [filters, setFilters] = useState(() => {
    const saved = loadFilters()
    return owner.platformAdmin ? saved : { ...saved, role: '' }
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
  if (owner.platformAdmin && role) active.push({
    label: role === 'admin' ? '平台管理员' : role === 'member' ? '非管理员' : roles.data?.find(r => r.id === role)?.name ?? role,
    clear: () => change({ role: '' }),
  })
  return <>
    <PageHeader title="用户管理" description="查看账号资料、设密状态和最近登录时间。">
      <Refresh query={query} />
      {permissions.includes('identity.user.create') && <Button onClick={() => show({ type: 'edit' })}><Plus />新增用户</Button>}
    </PageHeader>
    <FilterBar active={active} pending={keyword !== filters.keyword} error={error}
      onApply={apply} onReset={() => { setKeyword(''); setError(''); change(initial) }}
      search={<label>关键词<input type="search" autoComplete="off" placeholder="搜索用户名或姓名"
        value={keyword} onChange={e => { setKeyword(e.target.value); setError('') }} aria-invalid={!!error} /></label>}>
      <label>账号状态
        <select aria-label="账号状态" value={status} onChange={e => change({ status: e.target.value as Filters['status'] })}>
          <option value="">全部状态</option><option value="enabled">已启用</option><option value="disabled">已禁用</option>
        </select>
      </label>
      {owner.platformAdmin && <label>角色
        <select aria-label="角色" value={role} onChange={e => change({ role: e.target.value })}>
          <option value="">全部角色</option><option value="admin">平台管理员</option><option value="member">非管理员</option>
          {roles.data?.map(r => <option key={r.id} value={r.id}>{r.name}（有效角色）</option>)}
        </select>
      </label>}
    </FilterBar>
    <Problem error={roles.error} onRetry={() => roles.refetch()} />
    <section className="surface" aria-label="用户列表">
      <div className="table-title"><h2>用户列表</h2></div>
      <ListState pending={isPending} refreshing={isFetching} error={query.isError &&
        <Problem error={query.error} onRetry={() => query.refetch()}>{data && '刷新失败，请重新查询。'}</Problem>}>
        {data && <>
          <DataList label="用户列表" records={data.users} recordKey={user => user.id} fields={fieldsFor(owner)}
            empty={<Empty total={data.total} filtered={!!active.length} noun="用户" />}
            actions={user => <RecordActions label={user.username}
              detail={<Link className="subtle-link" aria-label={'详情 ' + user.username} to="/system/users/$id" params={{ id: user.id }}>详情</Link>}
              primary={allowed(user, 'update') && <Button size="sm" variant="link" aria-label={'编辑 ' + user.username}
                onClick={() => show({ type: 'edit', user })}>编辑</Button>}
              onMore={owner.platformAdmin || hasOperations(user) ? () => show({ type: 'menu', user }) : undefined} />}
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
  const { user: owner } = usePrivateSession()
  return <>
    <Link className="subtle-link inline-flex min-h-11 items-center gap-2" to="/system/users"><ArrowLeft size={18} />返回用户列表</Link>
    <PageHeader title="用户详情">
      {user && <>
        <Refresh query={details} />
        {allowed(user, 'update') && <Button variant="outline" onClick={() => show({ type: 'edit', user })}><PencilLine />编辑资料</Button>}
        {(owner.platformAdmin || hasOperations(user)) && <Button onClick={() => show({ type: 'menu', user })}><UserCog />账号操作</Button>}
      </>}
    </PageHeader>
    {details.isPending && <Pending>正在读取用户资料…</Pending>}
    <Problem error={details.error} onRetry={() => details.refetch()} />
    {user && <Profile user={user} roles={owner.platformAdmin} />}
    {user && owner.platformAdmin && <UserAccess user={user} />}
    {panel}
  </>
}
