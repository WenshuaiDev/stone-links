import type { ReactNode } from 'react'
import { RefreshCw } from 'lucide-react'
import { cn } from '@/lib/cn'
import { Button } from '../ui'

type Content = { children: ReactNode; className?: string }

export function PageHeader({ title, description, embedded, children }: {
  title: string; description?: ReactNode; embedded?: boolean; children?: ReactNode
}) {
  const Heading = embedded ? 'h2' : 'h1'
  return <div className="page-header">
    <div>
      <Heading tabIndex={-1}>{title}</Heading>
      {description && <p className="page-description hint">{description}</p>}
    </div>
    {children && <div className="page-tools">{children}</div>}
  </div>
}

export function Refresh({ query }: { query: { isFetching: boolean; refetch(): unknown } }) {
  return <Button className="refresh-button" variant="outline" aria-label="刷新" title="刷新"
    disabled={query.isFetching} onClick={() => query.refetch()}>
    <RefreshCw aria-hidden="true" className={query.isFetching ? 'animate-spin' : ''} />
    <span>刷新</span>
  </Button>
}

export function DetailGrid({ children, className }: Content) {
  return <dl className={cn('section-grid', className)}>{children}</dl>
}

export function FormGrid({ children, className }: Content) {
  return <div className={cn('section-grid', className)}>{children}</div>
}

export function FormActions({ children, className }: Content) {
  return <footer className={cn('actions', className)}>{children}</footer>
}
