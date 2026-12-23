import {
  createContext, useContext, useEffect, useId, useLayoutEffect, useRef, useState,
  type MouseEvent, type ReactNode, type RefObject,
} from 'react'
import { IconChevronLeft, IconChevronRight, IconSearchOff } from '@tabler/icons-react'
import { Pending } from '../ui/pending'
import { Button } from '@/components/ui'

export function lastPage(total: bigint, pageSize: number) {
  if (total <= 0n) return 1
  const size = BigInt(pageSize)
  const last = (total + size - 1n) / size
  return last > 1_000_000n ? 1_000_000 : Number(last)
}

// The page owner supplies a settled total and decides how to request the correction.
export function usePageCorrection(page: number, pageSize: number, total: bigint | undefined, change: (patch: { page: number }) => void) {
  const corrected = useRef(false)
  useEffect(() => {
    if (total === undefined) return
    const last = lastPage(total, pageSize)
    if (page <= last) corrected.current = false
    else if (!corrected.current) {
      corrected.current = true
      change({ page: last })
    }
  }, [page, pageSize, total, change])
}

type Page = { page: number; pageSize: number }
type PageFocus = { page: number; control: 'previous' | 'next' | 'number' }
// ListState stays mounted while a request replaces the rows and pagination.
const PagingFocus = createContext<RefObject<PageFocus | null> | null>(null)

export function Pagination({ page, pageSize, total, change, sizes = [10, 20, 50, 100] }: Page & {
  total: bigint
  sizes?: readonly number[]
  change(patch: Partial<Page>): void
}) {
  const last = lastPage(total, pageSize)
  const start = Math.max(1, Math.min(page - 2, last - 4))
  const numbers = Array.from({ length: Math.min(last, 5) }, (_, i) => start + i)
  const local = useRef<PageFocus | null>(null)
  const focus = useContext(PagingFocus) ?? local
  const previous = useRef<HTMLButtonElement>(null)
  const next = useRef<HTMLButtonElement>(null)
  const current = useRef<HTMLSpanElement>(null)
  const count = useRef<HTMLSpanElement>(null)
  function go(target: number, control: PageFocus['control']) {
    return (event: MouseEvent<HTMLButtonElement>) => {
      focus.current = event.detail === 0 ? { page: target, control } : null
      change({ page: target })
    }
  }
  useLayoutEffect(() => {
    const request = focus.current
    focus.current = null
    if (request?.page !== page) return
    const target = { previous, next, number: current }[request.control].current
    // A cached page can leave WebKit focused on a newly disabled arrow.
    if (document.activeElement !== document.body && document.activeElement !== target) return
    target?.focus()
    if (target?.matches(':disabled') || document.activeElement !== target) count.current?.focus()
  }, [focus, page])
  return <footer className="card-footer list-pagination text-secondary">
    <div>
      <span>共 {String(total)} 条</span>
      <select className="form-select form-select-sm" aria-label="每页条数" value={pageSize}
        onChange={e => change({ pageSize: Number(e.target.value), page: 1 })}>
        {sizes.map(n => <option key={n} value={n}>{n} 条 / 页</option>)}
      </select>
    </div>
    <ul className="page-links pagination mb-0 align-items-center" aria-label="分页">
      <li className={'page-item' + (page <= 1 ? ' disabled' : '')}>
        <button type="button" className="page-link" ref={previous} aria-label="上一页" disabled={page <= 1}
          onClick={go(page - 1, 'previous')}><IconChevronLeft className="icon" /></button>
      </li>
      <li className="page-count"><span ref={count} tabIndex={-1}>第 {page} / {last} 页</span></li>
      {numbers.map(n => <li key={n} className={'page-item page-number' + (n === page ? ' active' : '')}>
        {n === page ? <span className="page-link" ref={current} tabIndex={-1} aria-current="page">{n}</span>
          : <button type="button" className="page-link" aria-label={'第 ' + n + ' 页'} onClick={go(n, 'number')}>{n}</button>}
      </li>)}
      <li className={'page-item' + (page >= last ? ' disabled' : '')}>
        <button type="button" className="page-link" ref={next} aria-label="下一页" disabled={page >= last}
          onClick={go(page + 1, 'next')}><IconChevronRight className="icon" /></button>
      </li>
    </ul>
  </footer>
}

export function ListState({ pending, refreshing, error, children }: {
  pending: boolean
  refreshing: boolean
  error?: ReactNode
  children?: ReactNode
}) {
  const focus = useRef<PageFocus | null>(null)
  if (error) return <div className="p-4">{error}</div>
  if (pending) return <Pending>正在加载…</Pending>
  return <PagingFocus.Provider value={focus}>
    {refreshing && <p role="status" className="text-secondary p-3">正在刷新…</p>}
    {children}
  </PagingFocus.Provider>
}

export function Empty({ total, filtered = false, noun = '记录' }: { total: bigint; filtered?: boolean; noun?: string }) {
  return <div role="status" className="empty">
    <div className="empty-icon"><IconSearchOff className="icon" aria-hidden /></div>
    <p className="empty-title">{total > 0n ? '本页已无记录，请重新查询' : filtered ? '没有符合条件的' + noun : '暂无' + noun}</p>
  </div>
}

export function SelectionBar({ count, pageCount, limit, onClear, selected, children }: {
  count: number
  pageCount: number
  limit: number
  onClear(): void
  selected: ReactNode
  children?: ReactNode
}) {
  const [expanded, set] = useState(false)
  const id = useId()
  useEffect(() => { if (!count) set(false) }, [count])
  if (!count) return null
  return <div className="card-body selection-bar bg-primary-lt">
    <span role="status">本页已选 {pageCount}，共选 {count} / {limit}</span>
    <Button variant="link" aria-expanded={expanded} aria-controls={expanded ? id : undefined} onClick={() => set(!expanded)}>
      {expanded ? '收起已选' : '查看已选'}
    </Button>
    <Button variant="outline" onClick={onClear}>清空选择</Button>
    {children}
    {expanded && <div id={id}>{selected}</div>}
  </div>
}
