import { useRef, type ReactNode } from 'react'
import * as Dialog from '@radix-ui/react-dialog'
import { X } from 'lucide-react'
import { Button } from './button'

interface Props {
  title: string
  description: ReactNode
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
  return <Dialog.Root open onOpenChange={open => { if (!open && !busy) onClose() }}>
    <Dialog.Portal>
      <Dialog.Overlay className="fixed inset-0 z-40 bg-[#0e1a20]/35 backdrop-blur-[3px]" />
      <Dialog.Content ref={trackKeyboard} className="ui-panel" data-drawer={drawer}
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
        <header className="panel-heading">
          <Dialog.Title className="text-[22px] font-semibold">{title}</Dialog.Title>
          <Dialog.Close asChild><Button disabled={busy} variant="ghost" size="icon" className="text-muted-foreground" aria-label="关闭"><X /></Button></Dialog.Close>
        </header>
        <Dialog.Description asChild><div className="hint mb-5 border-b pb-4">{description}</div></Dialog.Description>
        {children}
      </Dialog.Content>
    </Dialog.Portal>
  </Dialog.Root>
}
