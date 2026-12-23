import { Link } from '@tanstack/react-router'
import { ArrowUpRight, CalendarCheck, Clock3, LogIn } from 'lucide-react'
import { Illustration } from '@/components/Brand'
import { PasswordStatus, Role, Status } from '@/components/Profile'
import { permitted } from '@/lib/navigation'
import { dateTime } from '@/lib/utils'
import { usePrivateSession } from './session'

function PermissionSummary({ permissions }: { permissions: readonly string[] }) {
  const total = permissions.length
  const system = permissions.filter(code => code.startsWith('identity.')).length
  const share = system * 100 / total
  return <Link className="surface permission-summary" to="/account/permissions" aria-label="我的权限">
    <div className="toolbar">
      <h2 className="subheader">我的权限</h2>
      <ArrowUpRight size={18} aria-hidden="true" />
    </div>
    <div className="permission-chart">
      <svg viewBox="0 0 180 132" aria-hidden="true" fill="none" strokeWidth="9" strokeLinecap="round">
        <path d="M18 122 A80 80 0 1 1 162 122" stroke="var(--color-border)" />
        {system > 0 && <path d="M18 122 A80 80 0 1 1 162 122" pathLength="100"
          stroke="var(--color-primary)" strokeDasharray={share + ' 100'} />}
      </svg>
      <div><span>可用操作</span><strong>{total}</strong></div>
    </div>
    <div className="permission-legend">
      <span>系统 {system}</span><span>业务 {total - system}</span>
    </div>
  </Link>
}

export function Overview() {
  const { user, permissions } = usePrivateSession()
  const managed = user.roles.filter(role => role.systemManaged).length
  return <div className="overview">
    <section className="surface welcome">
      <div className="welcome-copy">
        <h2>欢迎回来，{user.displayName}</h2>
        <p className="hint mt-2 break-all">@{user.username}</p>
        <dl>
          <div><dt className="subheader">账号状态</dt><dd><Status user={user} /></dd></div>
          <div><dt className="subheader">设密状态</dt><dd><PasswordStatus user={user} /></dd></div>
        </dl>
      </div>
      <div className="welcome-art"><Illustration /></div>
    </section>
    <section className="surface role-summary">
      <h2 className="subheader">我的角色</h2>
      <p className="mt-1 text-2xl tabular-nums">{user.roles.length}</p>
      <div className="role-tags my-4" role="group" aria-label="我的角色列表" tabIndex={user.roles.length ? 0 : undefined}>
        <Role user={user} />
      </div>
      {!!user.roles.length && <div className="mt-auto">
        <div className="toolbar text-xs text-muted-foreground">
          <span>系统托管 {managed}</span><span>其他角色 {user.roles.length - managed}</span>
        </div>
        <div className="mt-2 h-1 overflow-hidden rounded bg-border" aria-hidden="true">
          <div className="h-full bg-primary" style={{ width: (100 * managed / user.roles.length) + '%' }} />
        </div>
      </div>}
    </section>
    {permitted('/account/permissions', permissions) && <PermissionSummary permissions={permissions} />}
  </div>
}

export function AccountActivity() {
  const { user } = usePrivateSession()
  const dates = [
    { label: '最近登录', time: user.lastLoginAt, icon: LogIn },
    { label: '资料更新', time: user.updatedAt, icon: Clock3 },
    { label: '账号创建', time: user.createdAt, icon: CalendarCheck },
  ]
  return <section className="surface">
    <div className="table-title"><h2>账号记录</h2><span className="hint">北京时间</span></div>
    <dl className="account-dates">
      {dates.map(({ label, time, icon: Icon }) => <div key={label}>
        <dt><Icon size={16} aria-hidden="true" />{label}</dt>
        <dd>{dateTime(time)}</dd>
      </div>)}
    </dl>
  </section>
}
