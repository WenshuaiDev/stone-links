import { IconChecks, IconClock, IconShieldCheck } from '@tabler/icons-react'
import { UserStatus, type User } from '@/gen/identity/v1/user_pb'
import { dateTime } from '@/lib/utils'
import { cn } from '@/lib/cn'
import { DetailGrid } from './layout'
import { StateTag } from './ui'

const colors = [
  'bg-blue-lt', 'bg-indigo-lt', 'bg-teal-lt',
  'bg-orange-lt', 'bg-purple-lt', 'bg-green-lt',
]

export function Avatar({ user, large }: { user: User; large?: boolean }) {
  const initial = Array.from(user.displayName)[0]
  const color = colors[(initial?.codePointAt(0) ?? 0) % colors.length]
  return <span aria-hidden="true" className={cn('avatar rounded-circle', color,
    large ? 'avatar-lg' : 'avatar-sm')}>
    {initial}
  </span>
}

export function Status({ user }: { user: User }) {
  const active = user.status === UserStatus.ENABLED
  return <StateTag tone={active ? 'green' : 'red'}>{active ? '已启用' : '已禁用'}</StateTag>
}

export function PasswordStatus({ user }: { user: User }) {
  return user.passwordSet ? <span className="d-inline-flex align-items-center gap-1 text-secondary"><IconChecks className="icon icon-sm" />已设密</span>
    : <span className="d-inline-flex align-items-center gap-1 text-warning"><IconClock className="icon icon-sm" />待设密</span>
}

export function Role({ user }: { user: User }) {
  if (!user.roles.length) return <span className="text-secondary">暂无有效角色</span>
  return <span className="inline-flex max-w-full flex-wrap items-center gap-1.5">
    {user.roles.map(role => <span key={role.id} className="badge bg-primary-lt text-wrap text-break max-w-full">
      <IconShieldCheck className="icon" />{role.name}
    </span>)}
  </span>
}

export function Profile({ user, roles = true }: { user: User; roles?: boolean }) {
  const fields = [
    ['姓名', user.displayName], ['用户名', user.username], ['角色', <Role user={user} />],
    ['账号状态', <Status user={user} />], ['设密状态', <PasswordStatus user={user} />],
    ['最后登录', dateTime(user.lastLoginAt)], ['邮箱', user.email || '未填写'], ['手机号', user.phone || '未填写'],
    ['创建时间', dateTime(user.createdAt)], ['更新时间', dateTime(user.updatedAt)],
    ['用户 ID', user.id], ['资料版本', String(user.version)],
  ] as const
  return <section className="card" aria-label="账号资料">
    <div className="card-header gap-3">
      <Avatar user={user} large />
      <div className="min-w-0">
        <h2 className="card-title text-break">{user.displayName}</h2>
        <p className="text-secondary text-break mb-0">@{user.username}</p>
      </div>
    </div>
    <DetailGrid className="card-body mb-0">
      {fields.filter(([label]) => roles || label !== '角色').map(([label, value]) => <div key={label} className="datagrid-item min-w-0">
        <dt className="datagrid-title">{label}</dt><dd className="datagrid-content text-break mb-0">{value}</dd>
      </div>)}
    </DetailGrid>
  </section>
}
