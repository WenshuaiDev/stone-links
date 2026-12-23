import { useEffect, useId, useRef, useState, type ReactNode } from 'react'
import { ChevronLeft, ChevronRight, LoaderCircle, SearchX } from 'lucide-react'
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
export function Pagination({ page, pageSize, total, change, sizes = [10, 20, 50, 100] }: Page & {
  total: bigint
  sizes?: readonly number[]
  change(patch: Partial<Page>): void
}) {
  const last = lastPage(total, pageSize)
  return <footer className="list-pagination">
    <div>
      <span>共 {String(total)} 条</span>
      <select aria-label="每页条数" value={pageSize} onChange={e => change({ pageSize: Number(e.target.value), page: 1 })}>
        {sizes.map(n => <option key={n} value={n}>{n} 条 / 页</option>)}
      </select>
    </div>
    <div>
      <Button variant="outline" size="icon" aria-label="上一页" disabled={page <= 1} onClick={() => change({ page: page - 1 })}><ChevronLeft /></Button>
      <span>第 {page} / {last} 页</span>
      <Button variant="outline" size="icon" aria-label="下一页" disabled={page >= last} onClick={() => change({ page: page + 1 })}><ChevronRight /></Button>
    </div>
  </footer>
}

export function ListState({ pending, refreshing, error, children }: {
  pending: boolean
  refreshing: boolean
  error?: ReactNode
  children?: ReactNode
}) {
  if (error) return <div className="p-4">{error}</div>
  if (pending) return <div role="status" className="hint flex min-h-32 items-center justify-center gap-2">
    <LoaderCircle className="size-5 animate-spin" />正在加载…
  </div>
  return <>
    {refreshing && <p role="status" className="hint p-3">正在刷新…</p>}
    {children}
  </>
}

export function Empty({ total, filtered = false, noun = '记录' }: { total: bigint; filtered?: boolean; noun?: string }) {
  return <div role="status" className="hint flex min-h-48 flex-col items-center justify-center gap-3 border-y">
    <SearchX size={32} aria-hidden="true" />
    {total > 0n ? '本页已无记录，请重新查询' : filtered ? '没有符合条件的' + noun : '暂无' + noun}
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
  return <div className="surface selection-bar">
    <span role="status">本页已选 {pageCount}，共选 {count} / {limit}</span>
    <Button variant="link" aria-expanded={expanded} aria-controls={expanded ? id : undefined} onClick={() => set(!expanded)}>
      {expanded ? '收起已选' : '查看已选'}
    </Button>
    <Button variant="outline" onClick={onClear}>清空选择</Button>
    {children}
    {expanded && <div id={id}>{selected}</div>}
  </div>
}
