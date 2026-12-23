import { createContext, useContext, type ReactNode } from 'react'
import { RefreshCw } from 'lucide-react'
import { cn } from '@/lib/cn'
import { Button } from '../ui'

type Content = { children: ReactNode; className?: string }

export const PageSection = createContext<string | undefined>(undefined)

export function PageHeader({ title, description, embedded, children }: {
  title: string; description?: ReactNode; embedded?: boolean; children?: ReactNode
}) {
  const Heading = embedded ? 'h2' : 'h1'
  const section = useContext(PageSection)
  return <div className="page-header">
    <div>
      {!embedded && section && <p className="page-pretitle">{section}</p>}
      <div className="page-heading">
        <Heading tabIndex={-1}>{title}</Heading>
        {description && <p className="page-description hint">{description}</p>}
      </div>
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
