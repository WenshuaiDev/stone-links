import type { ReactNode } from 'react'

export function Pending({ children }: { children: ReactNode }) {
  return <div role="status" className="d-flex min-h-32 align-items-center justify-content-center gap-2 text-secondary">
    <span className="spinner-border spinner-border-sm text-primary" aria-hidden />{children}
  </div>
}

