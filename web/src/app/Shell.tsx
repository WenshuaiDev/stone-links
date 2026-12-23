import { createContext, useContext, useEffect, useState, type ReactNode } from 'react'
import { Link, Navigate, Outlet, useMatches } from '@tanstack/react-router'
import {
  ArrowRight, Blocks, CalendarDays, CircleUserRound, FileQuestion,
  House, History, KeyRound, LockKeyhole, LogOut,
  RefreshCw, ScanSearch, ShieldCheck, UsersRound,
} from 'lucide-react'
import { extensions } from './extensions'
import { landingPath, permitted, protectedPath } from '@/lib/navigation'
import { Brand, LoginBackground } from '@/components/Brand'
import { AccountActivity, Overview } from './Overview'
import { Notice, Pending, Problem } from '@/components/Feedback'
import { Avatar, Profile } from '@/components/Profile'
import { Button } from '@/components/ui'
import { AppLayout, PageHeader, type NavigationGroup } from '@/components/layout'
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
  return <p className="dev-status" data-ready={status === '已就绪'}>开发服务 · {status}</p>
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
  return <main className="access-page">
    <LoginBackground />
    <Brand />
    <section className="surface access-card">
      <div className="mb-5 space-y-2 empty:hidden"><Alerts /></div>
      <Outlet />
    </section>
    <PublicFormLink setup={setup} />
  </main>
}

const entries = [
  { to: '/', label: '工作台', icon: House },
  { to: '/system/users', label: '用户管理', icon: UsersRound },
  { to: '/system/roles', label: '角色管理', icon: ShieldCheck },
  { to: '/system/roles/new', label: '新增角色', icon: ShieldCheck },
  { to: '/system/grants/new', label: '新增授权', icon: KeyRound },
  { to: '/system/grants', label: '授权管理', icon: KeyRound },
  { to: '/system/grants/inspect', label: '权限检查', icon: ScanSearch },
  { to: '/system/audits', label: '权限审计', icon: History },
  { to: '/account', label: '个人账号', icon: CircleUserRound },
] as const

type Entry = typeof entries[number]
const Shortcuts = createContext<readonly Entry[]>([])
const businessEntries = (permissions: readonly string[]) => extensions()
  .filter(m => permitted('/extensions/' + m.namespace, permissions))

function PrivateShell({ path, children }: { path: string; children: ReactNode }) {
  const { user, permissions } = usePrivateSession()
  const available = entries.filter(({ to }) => permitted(to, permissions)
    && !(to.endsWith('/new') && permitted(to.slice(0, -4), permissions)))
  const current = available.find(({ to }) => path === to)
    ?? available.find(({ to }) => to !== '/' && path.startsWith(to + '/'))
  const system = available.filter(e => e.to.startsWith('/system/'))
  const links = (items: Entry[]): NavigationGroup['items'] => items.map(({ to, label, icon }) => ({
    id: to, label, icon, link: props => <Link {...props} to={to} activeOptions={{ exact: true }} />,
  }))
  const groups: NavigationGroup[] = [
    { label: '概览', items: links(available.filter(e => e.to === '/')) },
    { label: '系统管理', items: links(system) },
    {
      label: '业务模块', railIcon: Blocks,
      items: businessEntries(permissions).map(({ namespace, label }) => ({
        id: '/extensions/' + namespace, label, icon: Blocks,
        link: props => <Link {...props} to="/extensions/$module" params={{ module: namespace }} />,
      })),
    },
    { label: '个人中心', items: links(available.filter(e => e.to === '/account')) },
  ]
  const account = <>
    {permitted('/account', permissions) && <Link to="/account" aria-label="查看个人账号" className="account-link">
      <Avatar user={user} />
      <div>
        <p className="max-w-40 truncate font-medium">{user.displayName}</p>
        <p className="max-w-40 truncate text-xs text-muted-foreground">@{user.username}</p>
      </div>
    </Link>}
    {permissions.includes('identity.self.logout') && <Button variant="ghost" size="icon" className="text-muted-foreground hover:text-destructive"
      aria-label="退出登录" title="退出登录" onClick={logout}><LogOut /></Button>}
  </>
  return <AppLayout groups={groups} path={path} current={current?.to ?? path} brand={<Brand />} account={account}>
    <Alerts />
    <Shortcuts.Provider value={system}>{children}</Shortcuts.Provider>
  </AppLayout>
}

export function ErrorPage({ title }: { title: string }) {
  const { identity } = useIdentity()
  const destination = identity && landingPath(null, identity.permissions)
  return <section className="surface mx-auto mt-[10dvh] max-w-xl space-y-6 p-5 text-center sm:p-12">
    <FileQuestion className="mx-auto size-16 rounded-lg bg-primary/7 p-4 text-primary" />
    <h1>{title}</h1>
    {destination ? <Button asChild><Link to={destination}>{destination === '/' ? '返回工作台' : '前往可用页面'}<ArrowRight /></Link></Button>
      : <p className="hint">暂无可访问的页面。请联系授权维护人员。</p>}
  </section>
}

function Gate() {
  const { identity, checking, logoutPending, unavailable, warning, epoch } = useIdentity()
  // During navigation the URL can already be public while Outlet still
  // renders the previous private match. Authorize the match being rendered.
  const match = useMatches({ select: matches => matches.at(-1) })
  const path = match?.pathname ?? '/'
  if (checking || unavailable || logoutPending) return <main className="grid min-h-dvh place-items-center p-6">
    <div className="surface w-full max-w-md space-y-5 p-6">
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

const descriptions = {
  '/system/users': '查询和维护可管理的账号',
  '/system/roles': '配置各角色可执行的操作',
  '/system/grants/new': '为其他主体分配角色和范围',
  '/system/roles/new': '建立自定义角色',
  '/system/grants': '分配角色、范围和有效期',
  '/system/grants/inspect': '模拟操作，核对权限来源',
  '/system/audits': '查阅授权变更和安全事件',
  '/account': '查看个人资料',
  '/': '',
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
      <span className="workbench-date"><CalendarDays size={17} />{calendar.format(new Date())}</span>
      <Button asChild><Link to="/account"><CircleUserRound />个人账号</Link></Button>
    </PageHeader>
    <Overview />
    {(shortcuts.length > 0 || modules.length > 0) && <section aria-label="快捷入口" className="shortcut-grid">
      {modules.map(({ namespace, label }) =>
        <Link className="entry surface" key={namespace} to="/extensions/$module" params={{ module: namespace }}>
          <span className="entry-icon"><Blocks /></span>
          <div><h3>{label}</h3><p className="hint">进入业务模块</p></div>
        </Link>)}
      {shortcuts.map(({ to, icon: Icon, label }) =>
        <Link className="entry surface" key={to} to={to}>
          <span className="entry-icon"><Icon /></span>
          <div><h3>{label}</h3><p className="hint">{descriptions[to]}</p></div>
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
    <PageHeader title="个人账号" description={permissions.includes('identity.self.change_password') ? '查看个人资料和修改密码' : '查看个人资料'}>
      {permitted('/account/permissions', permissions) && <Button asChild variant="outline"><Link to="/account/permissions"><ShieldCheck />我的权限</Link></Button>}
      <Button variant="outline" disabled={refreshing} onClick={refresh}>
        <RefreshCw className={refreshing ? 'animate-spin' : ''} />刷新资料
      </Button>
    </PageHeader>
    <div className="account-sections">
      <Profile user={user} />
      {permissions.includes('identity.self.change_password') && <section className="surface p-(--card-padding)">
        <h2 className="flex items-center gap-2.5"><LockKeyhole size={20} className="text-primary" />修改密码</h2>
        <p className="mt-2 mb-5 text-sm leading-6 text-muted-foreground">修改成功后，所有设备均需重新登录。</p>
        <PasswordForm />
      </section>}
    </div>
  </>
}

