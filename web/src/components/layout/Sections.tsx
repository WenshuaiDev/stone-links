import type { ReactNode } from 'react'
import { IconRefresh } from '@tabler/icons-react'
import { cn } from '@/lib/cn'
import { Button } from '../ui'

type Content = { children: ReactNode; className?: string }

export function PageHeader({ title, embedded, children }: { title: string; embedded?: boolean; children?: ReactNode }) {
  const Heading = embedded ? 'h2' : 'h1'
  return <div className={embedded ? 'card-header flex-wrap gap-2' : 'page-header'}>
    <div className="row g-2 align-items-center">
      <div className="col-auto">
        <Heading className={embedded ? 'card-title' : 'page-title'} tabIndex={-1}>{title}</Heading>
      </div>
      {children && <div className="col-auto ms-auto"><div className="btn-list page-tools">{children}</div></div>}
    </div>
  </div>
}

export function Refresh({ query }: { query: { isFetching: boolean; refetch(): unknown } }) {
  return <Button className="refresh-button" variant="outline" aria-label="刷新" title="刷新"
    disabled={query.isFetching} onClick={() => query.refetch()}>
    <IconRefresh aria-hidden className={query.isFetching ? 'icon animate-spin' : 'icon'} />
    <span>刷新</span>
  </Button>
}

export function DetailGrid({ children, className }: Content) {
  return <dl className={cn('datagrid', className)}>{children}</dl>
}

export function FormGrid({ children, className }: Content) {
  return <div className={cn('section-grid', className)}>{children}</div>
}

export function FormActions({ children, className }: Content) {
  return <footer className={cn('actions btn-list justify-content-end', className)}>{children}</footer>
}
