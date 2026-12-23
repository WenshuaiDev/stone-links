import { createContext, useContext, useEffect, useState, type ReactNode } from 'react'
import { Link, Navigate, Outlet, useMatches } from '@tanstack/react-router'
import {
  IconArrowRight, IconCalendar, IconDevices2, IconFileUnknown, IconHistory, IconHome, IconKey, IconLock,
  IconLogout, IconRefresh, IconShieldCheck, IconShieldLock, IconShieldSearch, IconUserCircle, IconUsers, IconUsersGroup,
} from '@tabler/icons-react'
import { extensions } from './extensions'
import { landingPath, permitted, protectedPath } from '@/lib/navigation'
import { Brand, LoginBackground } from '@/components/Brand'
import { AccountActivity, Overview } from './Overview'
import { Notice, Pending, Problem } from '@/components/Feedback'
import { Avatar, Profile } from '@/components/Profile'
import { Button } from '@/components/ui'
import { AppLayout, PageHeader, type NavigationGroup, type NavigationLink } from '@/components/layout'
import { PasswordForm, PublicFormLink } from '@/features/auth/Forms'
import { clearNotice, logout, PrivateSession, recheck, useIdentity, usePrivateSession } from './session'

function DevReadiness() {
  const [status, setStatus] = useState('检查中')
  useEffect(() => {
    let disposed = false
    async function read() {
      try {
        const response = await fetch('/readyz', { credentials: 'omit', cache: 'no-store', signal: AbortSignal.timeout(4500) })
        if (!disposed) setStatus(response.status === 200 ? '已就绪' : '未就绪')
      } catch {
        if (!disposed) setStatus('不可用')
      }
    }
    void read()
    const timer = setInterval(read, 5000)
    return () => { disposed = true; clearInterval(timer) }
  }, [])
  return <p className={'dev-status status status-sm ' + (status === '已就绪' ? 'status-green' : 'status-orange')} data-ready={status === '已就绪'}>开发服务 · {status}</p>
}

function Alerts() {
  const { notice, warning } = useIdentity()
  return <>
    {notice && <Notice text={notice} onClose={clearNotice} />}
    {!!warning && <Problem error={warning}>
      <Button size="sm" variant="link" onClick={clearNotice}>关闭提示</Button>
    </Problem>}
  </>
}

function PublicShell({ setup }: { setup: boolean }) {
  return <main className="page page-center access-page">
    <LoginBackground />
    <Brand />
    <section className="card card-md access-card">
      <div className="card-body">
        <Alerts />
        <Outlet />
      </div>
    </section>
    <PublicFormLink setup={setup} />
  </main>
}

const entries = [
  { to: '/', label: '工作台', icon: IconHome },
  { to: '/system/users', label: '用户管理', icon: IconUsers },
  { to: '/system/roles', label: '角色管理', icon: IconShieldCheck },
  { to: '/system/roles/new', label: '新增角色', icon: IconShieldCheck },
  { to: '/system/grants/new', label: '新增授权', icon: IconKey },
  { to: '/system/grants', label: '授权管理', icon: IconKey },
  { to: '/system/grants/inspect', label: '权限检查', icon: IconShieldSearch },
  { to: '/system/audits', label: '权限审计', icon: IconHistory },
  { to: '/account', label: '个人账号', icon: IconUserCircle },
] as const

type Entry = typeof entries[number]
const Shortcuts = createContext<readonly Entry[]>([])
const businessEntries = (permissions: readonly string[]) => extensions()
  .filter(m => permitted('/extensions/' + m.namespace, permissions))

function PrivateShell({ path, children }: { path: string; children: ReactNode }) {
  const { user, permissions } = usePrivateSession()
  const available = entries.filter(({ to }) => permitted(to, permissions)
    && !(to.endsWith('/new') && permitted(to.slice(0, -4), permissions)))
  const selected = available.find(({ to }) => path === to)
    ?? available.find(({ to }) => to !== '/' && path.startsWith(to + '/'))
  const system = available.filter(e => e.to.startsWith('/system/'))
  const links = (items: Entry[]): NavigationLink[] => items.map(({ to, label, icon }) => ({
    id: to, label, icon, link: props => <Link {...props} to={to} activeOptions={{ exact: true }} />,
  }))
  const users = system.filter(e => e.to.startsWith('/system/users') || e.to.startsWith('/system/roles'))
  const security = system.filter(e => !users.includes(e))
  let current: string | undefined = selected?.to
  const modules: NavigationGroup['items'] = businessEntries(permissions).map(({ namespace, label, sections }) => {
    const id = '/extensions/' + namespace
    if (!sections) return {
      id, label, icon: IconDevices2,
      link: props => <Link {...props} to="/extensions/$module" params={{ module: namespace }} />,
    }
    const items = sections.filter(s => permitted(id + '/' + s.id, permissions))
    if (path === id && items[0]) current = id + '/' + items[0].id
    return {
      label, icon: IconDevices2,
      items: items.map(section => ({
        id: id + '/' + section.id, label: section.label,
        link: props => <Link {...props} to="/extensions/$module/$section" params={{ module: namespace, section: section.id }} />,
      })),
    }
  })
  const groups: NavigationGroup[] = [
    { label: '概览', items: links(available.filter(e => e.to === '/')) },
    { label: '业务模块', items: modules, railIcon: IconDevices2 },
    { label: '系统管理', items: [
      { label: '用户与角色', icon: IconUsersGroup, items: links(users) },
      { label: '权限管理', icon: IconShieldLock, items: links(security) },
    ].filter(group => group.items.length) },
    { label: '个人中心', items: links(available.filter(e => e.to === '/account')) },
  ]
  const account = <>
    {permitted('/account', permissions) && <Link to="/account" aria-label="查看个人账号" className="nav-link account-link">
      <Avatar user={user} />
      <div className="nav-link-title">{user.displayName}</div>
    </Link>}
    {permissions.includes('identity.self.logout') && <Button variant="ghost" size="icon"
      aria-label="退出登录" title="退出登录" onClick={logout}><IconLogout className="icon" /></Button>}
  </>
  return <AppLayout groups={groups} path={path} current={current ?? path} brand={<Brand />} account={account}>
    <Alerts />
    <Shortcuts.Provider value={system}>{children}</Shortcuts.Provider>
  </AppLayout>
}

export function ErrorPage({ title }: { title: string }) {
  const { identity } = useIdentity()
  const destination = identity && landingPath(null, identity.permissions)
  return <section className="empty">
    <div className="empty-icon"><IconFileUnknown className="icon" /></div>
    <h1 className="empty-title">{title}</h1>
    {destination ? <Button asChild><Link to={destination}>{destination === '/' ? '返回工作台' : '前往可用页面'}<IconArrowRight className="icon icon-end" /></Link></Button>
      : <p className="empty-subtitle">暂无可访问的页面。</p>}
  </section>
}

function Gate() {
  const { identity, checking, logoutPending, unavailable, warning, epoch } = useIdentity()
  // During navigation the URL can already be public while Outlet still
  // renders the previous private match. Authorize the match being rendered.
  const match = useMatches({ select: matches => matches.at(-1) })
  const path = match?.pathname ?? '/'
  if (checking || unavailable || logoutPending) return <main className="page page-center align-items-center p-3">
    <div className="card card-body flex-grow-0 w-full max-w-md space-y-4">
      <Brand />
      {checking ? <Pending>{logoutPending ? '正在退出…' : '正在确认登录状态…'}</Pending> : <>
        <h1>{logoutPending ? '退出结果未确认' : '暂时无法确认登录状态'}</h1>
        <Problem error={warning} />
        <Problem error={unavailable} />
        <div className="flex flex-wrap gap-3">
          <Button variant="outline" onClick={() => recheck({ protect: true })}>重新查询</Button>
          {logoutPending && !unavailable && <Button onClick={logout}>重新退出</Button>}
        </div>
      </>}
    </div>
  </main>
  if (match?.routeId === '/login' || match?.routeId === '/set-password') return <PublicShell key={epoch} setup={match.routeId === '/set-password'} />
  const user = identity?.user
  if (!user || !identity) return <Navigate to="/login" replace search={{ returnTo: protectedPath(path) && path !== '/' ? path : undefined }} />
  const known = protectedPath(path)
  const allowed = permitted(path, identity.permissions)
  return <PrivateSession.Provider key={epoch} value={{ epoch, user, permissions: identity.permissions, revision: identity.accessRevision }}>
    <PrivateShell path={path}>{!known ? <ErrorPage title="404 · 未找到页面" /> :
      !allowed ? <ErrorPage title="403 · 无权访问此页面" /> : <Outlet />}</PrivateShell>
  </PrivateSession.Provider>
}

export function Shell() {
  return <><Gate />{import.meta.env.DEV && <DevReadiness />}</>
}

const calendar = new Intl.DateTimeFormat('zh-CN', {
  timeZone: 'Asia/Shanghai', year: 'numeric', month: 'long', day: 'numeric', weekday: 'long',
})

export function Workbench() {
  const { permissions } = usePrivateSession()
  const shortcuts = useContext(Shortcuts)
  const modules = businessEntries(permissions)
  return <>
    <PageHeader title="工作台">
      <span className="workbench-date text-secondary"><IconCalendar className="icon me-2" />{calendar.format(new Date())}</span>
      <Button asChild><Link to="/account"><IconUserCircle className="icon" />个人账号</Link></Button>
    </PageHeader>
    <Overview />
    {(shortcuts.length > 0 || modules.length > 0) && <section aria-label="快捷入口" className="shortcut-grid">
      {modules.map(({ namespace, label }) =>
        <Link className="entry card card-link" key={namespace} to="/extensions/$module" params={{ module: namespace }}>
          <span className="avatar bg-primary text-white"><IconDevices2 className="icon" /></span>{label}
        </Link>)}
      {shortcuts.map(({ to, icon: Icon, label }, index) =>
        <Link className="entry card card-link" key={to} to={to}>
          <span className={'avatar text-white ' + ['bg-green', 'bg-dark', 'bg-indigo', 'bg-orange', 'bg-purple'][index % 5]}>
            <Icon className="icon" />
          </span>{label}
        </Link>)}
    </section>}
    <AccountActivity />
  </>
}

export function Account() {
  const { user, permissions } = usePrivateSession()
  const [refreshing, setRefreshing] = useState(false)
  const refresh = async () => {
    if (refreshing) return
    setRefreshing(true)
    try { await recheck() } finally { setRefreshing(false) }
  }
  return <>
    <PageHeader title="个人账号">
      {permitted('/account/permissions', permissions) && <Button asChild variant="outline"><Link to="/account/permissions"><IconShieldCheck className="icon" />我的权限</Link></Button>}
      <Button variant="outline" disabled={refreshing} onClick={refresh}>
        <IconRefresh className={refreshing ? 'icon animate-spin' : 'icon'} />刷新资料
      </Button>
    </PageHeader>
    <div className="account-sections">
      <Profile user={user} />
      {permissions.includes('identity.self.change_password') && <section className="card card-body">
        <h2 className="card-title"><IconLock className="icon me-2" />修改密码</h2>
        <p className="text-secondary">修改后所有设备需重新登录。</p>
        <PasswordForm />
      </section>}
    </div>
  </>
}

