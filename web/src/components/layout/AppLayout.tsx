import { useEffect, useId, useLayoutEffect, useRef, useState, useSyncExternalStore, type MouseEvent, type ReactNode } from 'react'
import * as Dialog from '@radix-ui/react-dialog'
import { ChevronDown, Menu, Pin, PinOff, X, type LucideIcon } from 'lucide-react'
import { Button } from '../ui'
import { PageSection } from './Sections'

type LinkProps = {
  className: string
  title: string
  'aria-label': string
  'aria-current'?: 'page'
  children: ReactNode
}

export type NavigationGroup = {
  label?: string
  /** Use a single group control on the icon rail for entries sharing an icon. */
  railIcon?: LucideIcon
  items: readonly {
    id: string
    label: string
    icon: LucideIcon
    link(props: LinkProps): ReactNode
  }[]
}

// Only the frame observes window breakpoints. The page subtree never moves.
const desktop = '(min-width: 1280px)'
const rail = '(min-width: 1024px)'
function subscribe(change: () => void) {
  const queries = [matchMedia(desktop), matchMedia(rail)]
  queries.forEach(query => query.addEventListener('change', change))
  return () => queries.forEach(query => query.removeEventListener('change', change))
}
function mode() {
  return matchMedia(desktop).matches ? 'desktop' : matchMedia(rail).matches ? 'rail' : 'drawer'
}

function NavSection({ label, active, children }: { label?: string; active: boolean; children: ReactNode }) {
  const id = useId()
  const [open, setOpen] = useState(true)
  useEffect(() => { if (active) setOpen(true) }, [active])
  if (!label) return <div>{children}</div>
  return <div>
    <button className="nav-section" type="button" aria-expanded={open} aria-controls={id}
      onClick={() => setOpen(!open)}>
      {label}<ChevronDown aria-hidden="true" size={14} />
    </button>
    <div hidden={!open} id={id}>{children}</div>
  </div>
}

function Navigation({ groups, current, expand, dismiss }: {
  groups: readonly NavigationGroup[]
  current?: string
  expand?: (button: HTMLButtonElement) => void
  dismiss?: () => void
}) {
  const follow = (event: MouseEvent) => {
    if (event.target instanceof Element && event.target.closest('a') && !event.button
      && !event.ctrlKey && !event.metaKey && !event.altKey && !event.shiftKey) dismiss?.()
  }
  return <nav aria-label="主导航" onClick={follow}>
    {groups.map(({ label, railIcon: GroupIcon, items }) => {
      if (!items.length) return null
      if (expand && GroupIcon && label) {
        return <button key={label} className={'nav-link' + (items.some(i => i.id === current) ? ' selected' : '')}
          type="button" title={label} aria-label={label} aria-haspopup="dialog" onClick={e => expand(e.currentTarget)}>
          <GroupIcon aria-hidden="true" />
        </button>
      }
      return <NavSection key={label ?? items[0]!.id} label={expand ? undefined : label}
        active={items.some(item => item.id === current)}>
        {items.map(({ id, label: name, icon: Icon, link }) =>
          <div key={id}>{link({
            className: 'nav-link' + (id === current ? ' selected' : ''),
            title: name, 'aria-label': name, 'aria-current': id === current ? 'page' : undefined,
            children: <><Icon aria-hidden="true" />{!expand && <span>{name}</span>}</>,
          })}</div>)}
      </NavSection>
    })}
  </nav>
}

function usePageFocus(path: string) {
  const main = useRef<HTMLElement>(null)
  const previous = useRef(path)
  useEffect(() => {
    const page = main.current
    if (!page || previous.current === path) return
    previous.current = path
    const focusTitle = () => {
      const title = page.querySelector('h1')
      if (!title) return false
      title.tabIndex = -1
      title.focus()
      return true
    }
    // Let modal focus traps finish closing first. Some pages wait for a
    // read before rendering their heading. Never steal focus after user input.
    let observer: MutationObserver | undefined
    const frame = requestAnimationFrame(() => {
      if (!page.isConnected || document.querySelector('[role="dialog"]')) return
      const active = document.activeElement
      if (active !== page && page.contains(active)) return
      if (focusTitle()) return
      page.focus()
      observer = new MutationObserver(() => {
        if (document.activeElement !== page || focusTitle()) observer?.disconnect()
      })
      observer.observe(page, { childList: true, subtree: true })
    })
    return () => { cancelAnimationFrame(frame); observer?.disconnect() }
  }, [path])
  return main
}

export function AppLayout({ path, groups, current, brand, account, children }: {
  path: string
  groups: readonly NavigationGroup[]
  current?: string
  brand: ReactNode
  account: ReactNode
  children: ReactNode
}) {
  const frame = useSyncExternalStore(subscribe, mode)
  const [collapsed, setCollapsed] = useState(false)
  const [opener, setOpener] = useState<HTMLButtonElement>()
  const toggle = useRef<HTMLButtonElement>(null)
  const main = usePageFocus(path)
  const section = groups.find(group => group.items.some(item => item.id === current))
  const compact = frame === 'rail' || frame === 'desktop' && collapsed
  const toggleName = frame !== 'desktop' ? '打开导航菜单' : collapsed ? '展开侧边栏' : '收起侧边栏'
  useLayoutEffect(() => { setOpener(undefined) }, [frame, path])

  const control = <Button ref={toggle} variant="ghost" size="icon" title={toggleName} aria-label={toggleName}
    aria-expanded={frame === 'desktop' ? !collapsed : !!opener}
    aria-haspopup={frame === 'desktop' ? undefined : 'dialog'}
    aria-controls={frame === 'desktop' ? 'primary-nav' : undefined}
    onClick={e => frame === 'desktop' ? setCollapsed(!collapsed) : setOpener(e.currentTarget)}>
    {frame !== 'desktop' ? <Menu /> : collapsed ? <PinOff /> : <Pin />}
  </Button>
  return <div className="workspace" data-navigation={frame} data-compact={compact}>
    {frame !== 'drawer' ? <aside className="sidebar" id="primary-nav" inert={!!opener}>
      <div className="sidebar-heading">{brand}{control}</div>
      <Navigation groups={groups} current={current} expand={compact ? setOpener : undefined} />
      <div className="frame-account">{account}</div>
    </aside> : <header className="topbar">
      {control}{brand}
      <div className="frame-account">{account}</div>
    </header>}
    <main className="page" tabIndex={-1} data-path={path} ref={main}>
      <PageSection.Provider value={section?.label}>{children}</PageSection.Provider>
    </main>
    {opener && <Dialog.Root open onOpenChange={open => { if (!open) setOpener(undefined) }}>
      <Dialog.Portal>
        <Dialog.Overlay className="fixed inset-0 z-40 bg-black/40" />
        <Dialog.Content className="sidebar navigation-drawer" aria-describedby={undefined}
          onCloseAutoFocus={event => {
            event.preventDefault()
            if (main.current?.dataset.path === path && !document.querySelector('[role="dialog"]')) {
              (opener.isConnected ? opener : toggle.current)?.focus()
            }
          }}>
          <Dialog.Title className="sr-only">导航菜单</Dialog.Title>
          <div className="drawer-heading">
            {brand}
            <Dialog.Close asChild><Button variant="ghost" size="icon" aria-label="关闭导航菜单"><X /></Button></Dialog.Close>
          </div>
          <Navigation groups={groups} current={current} dismiss={() => setOpener(undefined)} />
        </Dialog.Content>
      </Dialog.Portal>
    </Dialog.Root>}
  </div>
}
