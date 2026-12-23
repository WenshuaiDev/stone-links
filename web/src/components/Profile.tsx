import { CheckCheck, Clock3, ShieldCheck, UserRound } from 'lucide-react'
import { UserStatus, type User } from '@/gen/identity/v1/user_pb'
import { dateTime, roleName } from '@/lib/utils'
import { cn } from '@/lib/cn'
import { DetailGrid } from './layout'

const colors = ['bg-[#5e6dc1]', 'bg-[#4278ae]', 'bg-[#317e76]', 'bg-[#9e654d]', 'bg-[#8160bb]', 'bg-[#607d45]']

export function Avatar({ user, large }: { user: User; large?: boolean }) {
  const initial = Array.from(user.displayName)[0]
  const color = colors[(initial?.codePointAt(0) ?? 0) % colors.length]
  return <span aria-hidden="true" className={cn('grid shrink-0 place-items-center rounded-full font-medium text-white', color,
    large ? 'size-16 text-2xl shadow-sm ring-4 ring-white' : 'size-9 text-sm')}>
    {initial}
  </span>
}

export function Status({ user }: { user: User }) {
  const active = user.status === UserStatus.ENABLED
  return <span className={cn('tag whitespace-nowrap', active ? 'bg-[#eaf7e7] text-[#27743c]' : 'bg-[#ffebee] text-[#ab3148]')}>
    <span className="size-1.5 rounded-full bg-current" />{active ? '已启用' : '已禁用'}
  </span>
}

export function PasswordStatus({ user }: { user: User }) {
  return user.passwordSet ? <span className="inline-flex items-center gap-1.5 text-muted-foreground"><CheckCheck size={16} />已设密</span>
    : <span className="inline-flex items-center gap-1.5 text-[#925411]"><Clock3 size={16} />待设密</span>
}

export function Role({ user }: { user: User }) {
  const Icon = user.platformAdmin ? ShieldCheck : UserRound
  return <span className="inline-flex max-w-full flex-wrap items-center gap-1.5">
    <span className={cn('inline-flex max-w-full items-center gap-1.5 rounded-lg px-2 py-1 text-sm leading-5',
      user.platformAdmin ? 'bg-[#f1ebff] text-[#6b46b2]' : 'bg-[#eef3fb] text-[#426290]')}>
      <Icon className="shrink-0" size={16} />{roleName(user.platformAdmin)}
    </span>
    {user.roles.filter(r => !r.code.startsWith('identity.')).map(r => <span key={r.id} className="tag">{r.name}</span>)}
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
    <div className="flex items-center gap-5 border-b bg-linear-to-r from-[#eef6fc] via-[#f6f9fb] to-[#edf9e0] p-5 sm:px-7 sm:py-6">
      <Avatar user={user} large />
      <div className="min-w-0">
        <h2 className="text-[22px] break-all">{user.displayName}</h2>
        <p className="mt-1 break-all text-sm text-muted-foreground">@{user.username}</p>
      </div>
    </div>
    <DetailGrid className="p-5 sm:p-7">
      {fields.filter(([label]) => roles || label !== '角色').map(([label, value]) => <div key={label} className="min-w-0">
        <dt className="hint mb-1.5">{label}</dt><dd className="break-all font-medium tabular-nums">{value}</dd>
      </div>)}
    </DetailGrid>
  </section>
}
