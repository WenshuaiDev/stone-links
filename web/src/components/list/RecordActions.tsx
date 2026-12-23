import { createContext, useContext, useId, useRef, useState, type ReactNode } from 'react'
import { IconDots } from '@tabler/icons-react'
import { Button } from '@/components/ui'

export const RecordMenu = createContext<{ open: boolean; toggle(): void } | null>(null)

type Props = {
  label: string
  detail?: ReactNode
  primary?: ReactNode
  more?: ReactNode
  onMore?: () => void
  note?: ReactNode
}

export function RecordActions({ label, detail, primary, more, onMore, note }: Props) {
  const id = useId()
  const [local, setLocal] = useState(false)
  const { open, toggle } = useContext(RecordMenu) ?? { open: local, toggle: () => setLocal(!local) }
  const root = useRef<HTMLDivElement>(null)
  return <div ref={root} className="record-actions" role="group" aria-label={label + ' 的操作'}
    onClickCapture={event => {
      // WebKit does not focus clicked buttons by default. Remember this exact
      // trigger before the business handler opens a dialog.
      if (event.target instanceof Element) event.target.closest<HTMLElement>('button, a')?.focus({ preventScroll: true })
    }}
    onKeyDown={event => {
      if (open && event.key === 'Escape') {
        event.stopPropagation()
        toggle()
        root.current?.querySelector<HTMLButtonElement>('[data-action="more"]')?.focus()
      }
    }}>
    {detail && <span data-action="detail">{detail}</span>}
    {primary && <span data-action="primary">{primary}</span>}
    {(more || onMore) && <Button variant="ghost" size="icon" data-action="more" aria-label={'更多操作 ' + label}
      aria-expanded={onMore ? undefined : open} aria-controls={open ? id : undefined}
      onClick={onMore ?? toggle}><IconDots className="icon" /><span>更多</span></Button>}
    {note && <div className="record-note text-secondary">{note}</div>}
    {open && more && <div id={id} className="record-more dropdown-menu show">
      {more}
    </div>}
  </div>
}
