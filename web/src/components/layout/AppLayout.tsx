import { Fragment, useEffect, useId, useLayoutEffect, useRef, useState, useSyncExternalStore, type MouseEvent, type ReactNode } from 'react'
import * as Dialog from '@radix-ui/react-dialog'
import { IconLayoutSidebarLeftExpand, IconMenu2, IconPin, type TablerIcon } from '@tabler/icons-react'

type LinkProps = {
  className: string
  title: string
  'aria-label'?: string
  'aria-current'?: 'page'
  children: ReactNode
}

type Leaf = { id: string; label: string; link(props: LinkProps): ReactNode }
export type NavigationLink = Leaf & { icon: TablerIcon }
type Item = ({ label: string; items: readonly Leaf[] } | Leaf) & { icon: TablerIcon }
export type NavigationGroup = {
  label: string
  items: readonly Item[]
  railIcon?: TablerIcon
}

// Match Tabler's navbar-expand-lg breakpoint without remounting the page.
const desktop = '(min-width: 992px)'
function subscribe(change: () => void) {
  const query = matchMedia(desktop)
  query.addEventListener('change', change)
  return () => query.removeEventListener('change', change)
}
const isDesktop = () => matchMedia(desktop).matches

function iconTitle(Icon: TablerIcon, title: string) {
  return <>
    <span className="nav-link-icon"><Icon className="icon" aria-hidden /></span>
    <span className="nav-link-title">{title}</span>
  </>
}

function entry(item: Leaf, current?: string, icon?: TablerIcon) {
  return item.link({
    className: icon ? 'nav-link' : 'dropdown-item' + (current === item.id ? ' active' : ''),
    title: item.label, 'aria-label': icon ? item.label : undefined, 'aria-current': current === item.id ? 'page' : undefined,
    children: icon ? iconTitle(icon, item.label) : item.label,
  })
}

function Submenu({ item, current, expand, initiallyOpen }: {
  item: Extract<Item, { items: readonly Leaf[] }>
  current?: string
  expand?: (opener: HTMLButtonElement, label: string) => void
  initiallyOpen?: string
}) {
  const id = useId()
  const selected = item.items.find(child => child.id === current)?.id
  const [open, setOpen] = useState(!!selected || initiallyOpen === item.label)
  const toggle = useRef<HTMLButtonElement>(null)
  useEffect(() => { if (selected) setOpen(true) }, [selected])
  if (!item.items.length) return null
  return <li className={'nav-item dropdown' + (selected ? ' active' : '')}
    onKeyDown={e => {
      if (!expand && open && e.key === 'Escape' && !e.currentTarget.closest('[role="dialog"]')) {
        setOpen(false)
        toggle.current?.focus()
      }
    }}>
    <button type="button" ref={toggle} className={'nav-link dropdown-toggle' + (open && !expand ? ' show' : '')}
      title={item.label} aria-label={item.label} aria-expanded={!expand && open}
      aria-controls={expand ? undefined : id} aria-haspopup={expand ? 'dialog' : undefined}
      onClick={e => expand ? expand(e.currentTarget, item.label) : setOpen(!open)}>
      {iconTitle(item.icon, item.label)}
    </button>
    {!expand && <div className={'dropdown-menu' + (open ? ' show' : '')} id={id} hidden={!open}>
      {item.items.map(child => <Fragment key={child.id}>{entry(child, current)}</Fragment>)}
    </div>}
  </li>
}

function Navigation({ groups, current, expand, dismiss, initiallyOpen }: {
  groups: readonly NavigationGroup[]
  current?: string
  expand?: (button: HTMLButtonElement, label: string) => void
  dismiss?: () => void
  initiallyOpen?: string
}) {
  const follow = (event: MouseEvent) => {
    if (event.target instanceof Element && event.target.closest('a') && !event.button
      && !event.ctrlKey && !event.metaKey && !event.altKey && !event.shiftKey) dismiss?.()
  }
  return <nav className="navbar-collapse show" aria-label="主导航" onClick={follow}>
    <ul className="navbar-nav pt-lg-3">
      {groups.map(({ label, railIcon: GroupIcon, items }) => {
        if (!items.length) return null
        if (expand && GroupIcon && items.every(i => 'link' in i)) {
          return <li className="nav-item" key={label}>
            <button type="button" className="nav-link" title={label} aria-label={label} aria-haspopup="dialog"
              onClick={e => expand(e.currentTarget, label)}>{iconTitle(GroupIcon, label)}</button>
          </li>
        }
        return <Fragment key={label}>
          <li className="nav-section-title">{label}</li>
          {items.map(item => 'items' in item
            ? <Submenu key={item.label} item={item} current={current} expand={expand} initiallyOpen={initiallyOpen} />
            : <li className={'nav-item' + (current === item.id ? ' active' : '')} key={item.id}>{entry(item, current, item.icon)}</li>)}
        </Fragment>
      })}
    </ul>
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
    const focusPage = () => {
      observer?.disconnect()
      // Back/forward hides the page until the session has been rechecked.
      // The browser ignores focus() on hidden content.
      if (document.documentElement.hasAttribute('data-verifying')) {
        observer = new MutationObserver(focusPage)
        observer.observe(document.documentElement, { attributeFilter: ['data-verifying'] })
        return
      }
      if (!page.isConnected || document.querySelector('[role="dialog"]')) return
      const active = document.activeElement
      if (active !== page && page.contains(active)) return
      if (focusTitle()) return
      page.focus()
      observer = new MutationObserver(() => {
        if (document.activeElement !== page || focusTitle()) observer?.disconnect()
      })
      observer.observe(page, { childList: true, subtree: true })
    }
    const frame = requestAnimationFrame(focusPage)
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
  const wide = useSyncExternalStore(subscribe, isDesktop)
  const [folded, fold] = useState(false)
  const [drawer, setDrawer] = useState<{ button: HTMLButtonElement; section?: string }>()
  const toggle = useRef<HTMLButtonElement>(null)
  const main = usePageFocus(path)
  const expand = (button: HTMLButtonElement, section?: string) => setDrawer({ button, section })
  useLayoutEffect(() => { setDrawer(undefined) }, [wide, path])

  return <div className="page workspace" data-navigation={wide ? 'desktop' : 'drawer'}>
    {wide ? <aside className={'sidebar navbar navbar-vertical navbar-expand-lg' + (folded ? ' navbar-folded' : '')} inert={!!drawer}>
      <div className="container-fluid">
        <div className="navbar-brand navbar-brand-autodark">
          {!folded && brand}
          <button ref={toggle} type="button" className="btn btn-action btn-sm" aria-expanded={!folded}
            data-bs-toggle={folded ? undefined : 'sidebar-folded'} aria-label={folded ? '展开侧边栏' : '收起侧边栏'} onClick={() => fold(!folded)}>
            {folded ? <IconLayoutSidebarLeftExpand className="icon" /> : <IconPin className="icon" />}
          </button>
        </div>
        <div className="navbar-footer frame-account">{account}</div>
        <Navigation groups={groups} current={current} expand={folded ? expand : undefined} />
      </div>
    </aside> : <header className="navbar topbar">
      <div className="container-fluid">
        <button type="button" className="navbar-toggler" aria-label="打开导航菜单" aria-haspopup="dialog"
          ref={toggle} aria-expanded={!!drawer} onClick={e => expand(e.currentTarget)}><IconMenu2 className="icon" /></button>
        <div className="navbar-brand">{brand}</div>
        <div className="frame-account">{account}</div>
      </div>
    </header>}
    <div className="page-wrapper">
      <main className="container-xl workspace-main" tabIndex={-1} data-path={path} ref={main}>{children}</main>
    </div>
    {drawer && <Dialog.Root open onOpenChange={open => { if (!open) setDrawer(undefined) }}>
      <Dialog.Portal>
        <Dialog.Overlay className="offcanvas-backdrop show" />
        <Dialog.Content className="navigation-drawer offcanvas offcanvas-start show" aria-describedby={undefined}
          onCloseAutoFocus={event => {
            event.preventDefault()
            if (main.current?.dataset.path === path && !document.querySelector('[role="dialog"]')) {
              (drawer.button.isConnected ? drawer.button : toggle.current)?.focus()
            }
          }}>
          <div className="offcanvas-header">
            <Dialog.Title className="visually-hidden">导航菜单</Dialog.Title>
            {brand}
            <Dialog.Close className="btn-close" aria-label="关闭导航菜单" />
          </div>
          <div className="offcanvas-body navbar navbar-vertical navbar-expand p-0">
            <Navigation groups={groups} current={current} initiallyOpen={drawer.section} dismiss={() => setDrawer(undefined)} />
          </div>
        </Dialog.Content>
      </Dialog.Portal>
    </Dialog.Root>}
  </div>
}
