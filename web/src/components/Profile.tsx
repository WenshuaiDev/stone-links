import { CheckCheck, Clock3, ShieldCheck } from 'lucide-react'
import { UserStatus, type User } from '@/gen/identity/v1/user_pb'
import { dateTime } from '@/lib/utils'
import { cn } from '@/lib/cn'
import { DetailGrid } from './layout'
import { StateTag } from './ui'

const colors = [
  'bg-blue-100 text-blue-700', 'bg-indigo-100 text-indigo-700', 'bg-teal-100 text-teal-700',
  'bg-orange-100 text-orange-700', 'bg-purple-100 text-purple-700', 'bg-green-100 text-green-700',
]

export function Avatar({ user, large }: { user: User; large?: boolean }) {
  const initial = Array.from(user.displayName)[0]
  const color = colors[(initial?.codePointAt(0) ?? 0) % colors.length]
  return <span aria-hidden="true" className={cn('grid shrink-0 place-items-center rounded-full font-medium ring-1 ring-black/5 ring-inset', color,
    large ? 'size-14 text-xl' : 'size-8 text-sm')}>
    {initial}
  </span>
}

export function Status({ user }: { user: User }) {
  const active = user.status === UserStatus.ENABLED
  return <StateTag tone={active ? 'green' : 'red'}>{active ? '已启用' : '已禁用'}</StateTag>
}

export function PasswordStatus({ user }: { user: User }) {
  return user.passwordSet ? <span className="inline-flex items-center gap-1.5 text-muted-foreground"><CheckCheck size={16} />已设密</span>
    : <span className="inline-flex items-center gap-1.5 text-warning"><Clock3 size={16} />待设密</span>
}

export function Role({ user }: { user: User }) {
  if (!user.roles.length) return <span className="hint">暂无有效角色</span>
  return <span className="inline-flex max-w-full flex-wrap items-center gap-1.5">
    {user.roles.map(role => <span key={role.id} className="tag max-w-full break-all bg-primary/8 text-primary">
      <ShieldCheck className="shrink-0" size={14} />{role.name}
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
  return <section className="surface overflow-hidden" aria-label="账号资料">
    <div className="flex items-center gap-4 border-b p-(--card-padding)">
      <Avatar user={user} large />
      <div className="min-w-0">
        <h2 className="text-lg break-all">{user.displayName}</h2>
        <p className="mt-1 break-all text-sm text-muted-foreground">@{user.username}</p>
      </div>
    </div>
    <DetailGrid className="p-(--card-padding)">
      {fields.filter(([label]) => roles || label !== '角色').map(([label, value]) => <div key={label} className="min-w-0">
        <dt className="subheader mb-1">{label}</dt><dd className="break-all tabular-nums">{value}</dd>
      </div>)}
    </DetailGrid>
  </section>
}
