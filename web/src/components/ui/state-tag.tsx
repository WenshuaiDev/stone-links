import type { ReactNode } from 'react'

export function StateTag({ tone, children }: {
  tone: 'green' | 'red' | 'blue' | 'amber' | 'gray'
  children: ReactNode
}) {
  return <span className="tag" data-tone={tone}>{children}</span>
}
