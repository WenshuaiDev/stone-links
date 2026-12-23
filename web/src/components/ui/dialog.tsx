import { useRef, type ReactNode } from 'react'
import * as Dialog from '@radix-ui/react-dialog'

interface Props {
  title: string
  description?: ReactNode
  children: ReactNode
  drawer?: boolean
  busy?: boolean
  onClose(): void
  onRestore?: () => void
}

// Some mobile browsers resize only the visual viewport for the keyboard.
// A pinch zoom should instead retain the user's magnification and scroll.
function trackKeyboard(panel: HTMLDivElement | null) {
  const viewport = window.visualViewport
  if (!panel || !viewport) return
  const fit = () => {
    const normal = viewport.scale === 1
    panel.style.setProperty('--visible-height', normal ? viewport.height + 'px' : '100dvh')
    panel.style.setProperty('--visible-top', normal ? viewport.offsetTop + 'px' : '0px')
    panel.toggleAttribute('data-short', normal && viewport.height < 480)
  }
  const resize = () => {
    fit()
    const field = document.activeElement
    if (viewport.scale === 1 && field instanceof HTMLElement && panel.contains(field)) {
      field.scrollIntoView({ block: 'nearest', inline: 'nearest' })
    }
  }
  fit()
  viewport.addEventListener('resize', resize)
  viewport.addEventListener('scroll', fit)
  return () => {
    viewport.removeEventListener('resize', resize)
    viewport.removeEventListener('scroll', fit)
  }
}

export function Panel({ title, description, drawer, children, onClose, onRestore, busy }: Props) {
  const trigger = useRef<HTMLElement | null>(null)
  const content = <Dialog.Content ref={trackKeyboard}
    className={drawer ? 'ui-panel offcanvas offcanvas-end show' : 'ui-panel modal-content'}
    {...(!description && { 'aria-describedby': undefined })}
    onOpenAutoFocus={event => {
      trigger.current = document.activeElement instanceof HTMLElement ? document.activeElement : null
      if (!drawer || !(event.target instanceof HTMLElement)) return
      const first = event.target.querySelector<HTMLInputElement>('input:not([readonly]):not([disabled])')
      if (first) {
        event.preventDefault()
        first.focus()
      }
    }}
    onCloseAutoFocus={event => {
      event.preventDefault()
      if (onRestore) onRestore()
      else if (document.activeElement === document.body && trigger.current?.isConnected) trigger.current.focus()
    }}>
    <header className={drawer ? 'offcanvas-header' : 'modal-header'}>
      <Dialog.Title className={drawer ? 'offcanvas-title' : 'modal-title'}>{title}</Dialog.Title>
      <Dialog.Close className="btn-close" disabled={busy} aria-label="关闭" />
    </header>
    <div className={drawer ? 'offcanvas-body' : 'modal-body'}>
      {description && <Dialog.Description asChild><div className="mb-3">{description}</div></Dialog.Description>}
      {children}
    </div>
  </Dialog.Content>

  return <Dialog.Root open onOpenChange={open => { if (!open && !busy) onClose() }}>
    <Dialog.Portal>
      <Dialog.Overlay className={drawer ? 'offcanvas-backdrop show' : 'modal-backdrop show'} />
      {drawer ? content : <div className="modal show d-block pe-none">
        <div className="modal-dialog modal-dialog-centered">{content}</div>
      </div>}
    </Dialog.Portal>
  </Dialog.Root>
}
