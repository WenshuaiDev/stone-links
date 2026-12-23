import { createContext, useContext, useEffect, useState, type ReactNode } from 'react'
import { Link, Navigate, Outlet, useMatches } from '@tanstack/react-router'
import {
  ArrowRight, ArrowUpRight, Blocks, CalendarDays, ChevronRight, CircleUserRound, FileQuestion, Fingerprint,
  Grid2X2, History, KeyRound, LockKeyhole, LogOut,
  RefreshCw, ScanSearch, ShieldCheck, UsersRound,
} from 'lucide-react'
import { extensions } from './extensions'
import { landingPath, permitted, protectedPath } from '@/lib/navigation'
import { Brand, Illustration } from '@/components/Brand'
import { Notice, Pending, Problem } from '@/components/Feedback'
import { Avatar, Profile, Role } from '@/components/Profile'
import { Button } from '@/components/ui'
import { AppLayout, PageHeader, type NavigationGroup } from '@/components/layout'
import { PasswordForm } from '@/features/auth/Forms'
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

function PublicShell({ children }: { children: ReactNode }) {
  return <main className="access-page">
    <section className="access-story">
      <Brand caption />
      <div className="access-intro">
        <div className="access-copy">
          <p className="access-kicker">IDENTITY &amp; ACCESS</p>
          <p className="access-headline">账号与权限<br />集中管理</p>
          <p className="access-description">从账号开通到权限核查，<br />在一个工作台完成。</p>
        </div>
        <div className="access-art"><Illustration /></div>
      </div>
      <div className="access-features">
        <div><UsersRound /><p>用户管理<span>维护账号与身份</span></p></div>
        <div><KeyRound /><p>角色授权<span>分配操作与范围</span></p></div>
        <div><History /><p>权限审计<span>追踪授权变更</span></p></div>
      </div>
    </section>
    <div className="access-side">
      <Brand caption />
      <section className="access-card">
        <div className="mb-5 space-y-2 empty:hidden"><Alerts /></div>
        {children}
      </section>
    </div>
  </main>
}

const entries = [
  { to: '/', label: '工作台', icon: Grid2X2 },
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
    { items: links(available.filter(e => e.to === '/')) },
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
    {permitted('/account', permissions) && <Link to="/account" aria-label="查看个人账号" className="top-account">
      <Avatar user={user} />
      <div className="hidden sm:block">
        <p className="max-w-40 truncate font-medium">{user.displayName}</p>
        <p className="max-w-40 truncate text-xs text-muted-foreground">@{user.username}</p>
      </div>
    </Link>}
    {permissions.includes('identity.self.logout') && <Button variant="ghost" size="icon" className="text-muted-foreground hover:text-destructive"
      aria-label="退出登录" title="退出登录" onClick={logout}><LogOut /></Button>}
  </>
  return <AppLayout groups={groups} path={path} current={current?.to ?? path} brand={<Brand caption />} account={account}>
    <Alerts />
    <Shortcuts.Provider value={system}>{children}</Shortcuts.Provider>
  </AppLayout>
}

export function ErrorPage({ title }: { title: string }) {
  const { identity } = useIdentity()
  const destination = identity && landingPath(null, identity.permissions)
  return <section className="surface mx-auto mt-[10dvh] max-w-xl space-y-6 p-5 text-center sm:p-12">
    <FileQuestion className="mx-auto size-16 rounded-2xl bg-primary/7 p-4 text-primary" />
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
  if (match?.routeId === '/login' || match?.routeId === '/set-password') return <PublicShell key={epoch}><Outlet /></PublicShell>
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
  '/account': '查看个人资料和修改密码',
  '/': '',
}
const calendar = new Intl.DateTimeFormat('zh-CN', {
  timeZone: 'Asia/Shanghai', year: 'numeric', month: 'long', day: 'numeric', weekday: 'long',
})

export function Workbench() {
  const { user, permissions } = usePrivateSession()
  const shortcuts = useContext(Shortcuts)
  const modules = businessEntries(permissions)
  return <>
    <PageHeader title="工作台">
      <p className="hint flex items-center gap-2"><CalendarDays size={17} />{calendar.format(new Date())}</p>
    </PageHeader>
    <div className="overview">
      <section className="surface welcome">
        <svg className="absolute inset-0 size-full" aria-hidden="true">
          <radialGradient id="welcome-light" cx="3%" cy="0%" r="103%">
            <stop stopColor="#dbf8b5" />
            <stop offset="1" stopColor="#f9fbfa" stopOpacity="0" />
          </radialGradient>
          <rect width="100%" height="100%" fill="url(#welcome-light)" />
        </svg>
        <div className="welcome-art"><Illustration light /></div>
        <div className="relative">
          <h2 className="text-[26px] sm:text-[32px]">你好，{user.displayName}</h2>
          <div className="mt-4 flex flex-wrap items-center gap-x-4 gap-y-2">
            <span className="break-all text-muted-foreground">@{user.username}</span>
            <Role user={user} />
          </div>
          <Link className="account-link" to="/account" title={descriptions['/account']}>
            <CircleUserRound size={18} />个人账号<ArrowRight size={17} />
          </Link>
        </div>
      </section>
      {permitted('/account/permissions', permissions) && <Link className="surface permission-summary" to="/account/permissions">
        <Fingerprint aria-hidden="true" className="absolute right-8 top-1/2 size-24 -translate-y-1/2 text-primary/15" strokeWidth={1.15} />
        <div className="flex items-center justify-between gap-3">
          <h2>我的权限</h2>
          <ArrowUpRight className="text-muted-foreground" size={21} />
        </div>
        <div className="my-5 flex items-baseline gap-2">
          <span className="text-5xl font-medium tabular-nums">{permissions.length}</span>项
        </div>
        <p className="hint">查看可用操作和授权来源</p>
      </Link>}
    </div>
    {(shortcuts.length > 0 || modules.length > 0) && <section className="pt-2">
      <h2 className="mb-4">快捷入口</h2>
      <div className="shortcut-grid">
        {modules.map(({ namespace, label }) =>
          <Link className="entry surface" key={namespace} to="/extensions/$module" params={{ module: namespace }}>
            <span className="entry-icon"><Blocks /></span>
            <h3>{label}</h3><ChevronRight className="entry-arrow" />
          </Link>)}
        {shortcuts.map(({ to, icon: Icon, label }) =>
          <Link className="entry surface" key={to} to={to}>
            <span className="entry-icon"><Icon /></span>
            <div><h3>{label}</h3><p className="hint mt-1">{descriptions[to]}</p></div>
            <ChevronRight className="entry-arrow" />
          </Link>)}
      </div>
    </section>}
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
      {permissions.includes('identity.self.change_password') && <section className="surface p-5 sm:p-7">
        <h2 className="flex items-center gap-2.5"><LockKeyhole size={20} className="text-primary" />修改密码</h2>
        <p className="mt-2 mb-5 text-sm leading-6 text-muted-foreground">修改成功后，所有设备均需重新登录。</p>
        <PasswordForm />
      </section>}
    </div>
  </>
}

