import type { ReactNode } from 'react'

const tones = {
  green: 'status-green',
  red: 'status-red',
  blue: 'status-blue',
  amber: 'status-orange',
  gray: 'status-secondary',
}

export function StateTag({ tone, children }: { tone: keyof typeof tones; children: ReactNode }) {
  return <span className={'status status-sm ' + tones[tone]}>
    <span className="status-dot" aria-hidden />{children}
  </span>
}
