import { useId, useLayoutEffect, useRef, useState, type ReactNode } from 'react'
import { IconRestore, IconSearch, IconAdjustmentsHorizontal, IconX } from '@tabler/icons-react'
import { Button } from '@/components/ui'

export type ActiveFilter = { label: string; clear?: () => void }

type Props = {
  search: ReactNode
  onApply(): void
  onReset(): void
  active?: readonly ActiveFilter[]
  pending?: boolean
  extra?: ReactNode
  deferExtra?: boolean
  children?: ReactNode
  error?: string
  hint?: ReactNode
}

export function FilterBar({ search, onApply, onReset, children, extra, deferExtra, active = [], pending, error, hint }: Props) {
  const [open, setOpen] = useState(false)
  const [used, setUsed] = useState(false)
  const [all, setAll] = useState(false)
  const form = useRef<HTMLFormElement>(null)
  const id = useId()
  const locked = active.filter(f => !f.clear)
  const applied = active.filter(f => f.clear)
  const count = applied.length
  const displayed = [...locked, ...(count > 3 && !all ? applied.slice(0, 2) : applied)]
  const [attempt, setAttempt] = useState(0)
  useLayoutEffect(() => {
    if (!error) return
    const invalid = form.current?.querySelector<HTMLElement>('[aria-invalid="true"]')
    if (!invalid) return
    if (!invalid.getClientRects().length && !open) setOpen(true)
    const described = invalid.getAttribute('aria-describedby')
    invalid.setAttribute('aria-describedby', [described, id].filter(Boolean).join(' '))
    invalid.focus()
    return () => {
      if (described) invalid.setAttribute('aria-describedby', described)
      else invalid.removeAttribute('aria-describedby')
    }
  }, [error, attempt, open, id])
  return <div className="card-body list-filters">
    <form ref={form} data-open={open} data-extra={!!extra} data-active={count > 0 || (!!pending && !children && !extra)}
      onSubmit={e => { e.preventDefault(); setAttempt(n => n + 1); onApply() }}>
      <div className="filter-search">{search}</div>
      {children && <div className="filter-common">{children}</div>}
      <div className="filter-submit">
        <Button type="submit" aria-label="查询"><IconSearch className="icon" aria-hidden="true" /><span>查询</span></Button>
        {(children || extra) && <Button variant="outline" aria-expanded={open} onClick={() => { setOpen(!open); setUsed(true) }}>
          <IconAdjustmentsHorizontal className="icon" aria-hidden="true" /><span>筛选{count ? ' · ' + count : ''}</span><span>更多条件</span>
        </Button>}
        <Button className="filter-reset" onClick={onReset} variant="outline"><IconRestore className="icon" aria-hidden="true" />重置</Button>
      </div>
      {extra && (!deferExtra || used || open) && <div className="filter-extra">{extra}</div>}
      {hint && <div className="filter-hint text-secondary">{hint}</div>}
      {error && <p className="alert alert-warning mb-0" id={id} role="alert">{error}</p>}
      {(pending || !!active.length) && <div className="filter-summary">
        {pending && <span role="status" className="badge bg-orange-lt">待查询</span>}
        {displayed.map(({ label, clear }, index) => clear
          ? <Button key={index} size="sm" variant="ghost" onClick={clear} aria-label={'清除 ' + label}>{label}<IconX className="icon icon-end" /></Button>
          : <span key={index} className="badge bg-secondary-lt text-wrap">限定 · {label}</span>)}
        {count > 3 && <Button size="sm" variant="link" onClick={() => setAll(!all)} aria-expanded={all}>
          {all ? '收起条件摘要' : '另有 ' + (count - 2) + ' 项'}</Button>}
      </div>}
    </form>
  </div>
}
