import { Link } from '@tanstack/react-router'
import { IconArrowUpRight, IconCalendarCheck, IconClock, IconLogin } from '@tabler/icons-react'
import { Illustration } from '@/components/Brand'
import { PasswordStatus, Role, Status } from '@/components/Profile'
import { permitted } from '@/lib/navigation'
import { dateTime } from '@/lib/utils'
import { usePrivateSession } from './session'

function Breakdown({ count, total, name, other }: { count: number; total: number; name: string; other: string }) {
  if (!total) return null
  return <div className="mt-auto">
    <div className="d-flex justify-content-between flex-wrap gap-1 text-secondary">
      <span>{name} {count}</span><span>{other} {total - count}</span>
    </div>
    <div className="progress progress-sm mt-2" aria-hidden>
      <div className="progress-bar" style={{ width: (100 * count / total) + '%' }} />
    </div>
  </div>
}

export function Overview() {
  const { user, permissions } = usePrivateSession()
  const managed = user.roles.filter(role => role.systemManaged).length
  const system = permissions.filter(code => code.startsWith('identity.')).length
  return <div className="overview">
    <section className="card">
      <div className="card-body d-flex align-items-center gap-2">
        <div className="flex-fill min-w-0">
          <h2 className="mb-3">欢迎回来，{user.displayName}</h2>
          <div className="d-flex flex-wrap align-items-center gap-2">
            <Status user={user} /><PasswordStatus user={user} />
          </div>
        </div>
        <div className="welcome-art"><Illustration /></div>
      </div>
    </section>
    <section className="card">
      <div className="card-body d-flex flex-column">
        <h2 className="subheader">我的角色</h2>
        <div className="h1 mb-2">{user.roles.length}</div>
        <div className="role-tags mb-3" role="group" aria-label="我的角色列表" tabIndex={user.roles.length ? 0 : undefined}>
          <Role user={user} />
        </div>
        <Breakdown count={managed} total={user.roles.length} name="系统托管" other="其他角色" />
      </div>
    </section>
    {permitted('/account/permissions', permissions) && <Link className="card card-link" to="/account/permissions" aria-label="我的权限">
      <div className="card-body d-flex flex-column">
        <div className="d-flex justify-content-between align-items-center">
          <h2 className="subheader mb-0">我的权限</h2>
          <IconArrowUpRight className="icon text-secondary" aria-hidden />
        </div>
        <div className="h1 mb-3">{permissions.length}</div>
        <Breakdown count={system} total={permissions.length} name="系统" other="业务" />
      </div>
    </Link>}
  </div>
}

export function AccountActivity() {
  const { user } = usePrivateSession()
  const dates = [
    { label: '最近登录', time: user.lastLoginAt, icon: IconLogin },
    { label: '资料更新', time: user.updatedAt, icon: IconClock },
    { label: '账号创建', time: user.createdAt, icon: IconCalendarCheck },
  ]
  return <section className="card" aria-label="账号记录">
    <dl className="card-body datagrid mb-0">
      {dates.map(({ label, time, icon: Icon }) => <div className="datagrid-item" key={label}>
        <dt className="datagrid-title"><Icon className="icon icon-sm me-1" aria-hidden />{label}</dt>
        <dd className="datagrid-content mb-0">{dateTime(time)}</dd>
      </div>)}
    </dl>
  </section>
}
