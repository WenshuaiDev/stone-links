import { useId, useState, type ReactNode } from 'react'
import { IconChevronDown } from '@tabler/icons-react'

export function AccordionItem({ title, label, children, className, defaultOpen = false, open, onOpenChange }: {
  title: ReactNode
  label?: string
  children: ReactNode
  className?: string
  defaultOpen?: boolean
  open?: boolean
  onOpenChange?(open: boolean): void
}) {
  const id = useId()
  const [local, setOpen] = useState(defaultOpen)
  const expanded = open ?? local
  return <div className={'accordion accordion-flush ' + (className ?? '')}>
    <details className="accordion-item" open={expanded}>
      <summary className={'accordion-button' + (expanded ? '' : ' collapsed')}
        aria-controls={id} aria-expanded={expanded} aria-label={label} onClick={event => {
          event.preventDefault()
          if (open === undefined) setOpen(!expanded)
          onOpenChange?.(!expanded)
        }}>
        <span className="flex-fill min-w-0">{title}</span>
        <IconChevronDown className="icon accordion-button-toggle" aria-hidden />
      </summary>
      <div id={id} className="accordion-body">{children}</div>
    </details>
  </div>
}
