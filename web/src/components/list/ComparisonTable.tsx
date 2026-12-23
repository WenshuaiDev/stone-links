import { useLayoutEffect, useRef, useState, type ReactNode } from 'react'

// For matrices where adjacent columns must stay in the same table.
export function ComparisonTable({ label, children }: { label: string; children: ReactNode }) {
  const ref = useRef<HTMLDivElement>(null)
  const [direction, set] = useState('')
  useLayoutEffect(() => {
    const region = ref.current!
    const measure = () => {
      const left = region.scrollLeft > 1
      const right = region.scrollLeft + region.clientWidth < region.scrollWidth - 1
      set(left && right ? '左右' : left ? '左' : right ? '右' : '')
    }
    const observer = new ResizeObserver(measure)
    observer.observe(region)
    if (region.firstElementChild) observer.observe(region.firstElementChild)
    region.addEventListener('scroll', measure, { passive: true })
    measure()
    return () => {
      observer.disconnect()
      region.removeEventListener('scroll', measure)
    }
  }, [children])
  return <div className="comparison-table" data-direction={direction}>
    {direction && <p className="visually-hidden" role="status">可向{direction}滚动查看更多列</p>}
    <div className="table-responsive" role="region" aria-label={label} tabIndex={direction ? 0 : undefined} ref={ref}>{children}</div>
  </div>
}
