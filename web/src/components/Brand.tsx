import { useState } from 'react'

// Build-time settings only. Keep brand assets on the same origin and fall
// back to the bundled mark when an optional asset is absent or unreadable.
function asset(value?: string) {
  return value && /^\/[a-zA-Z0-9_-][a-zA-Z0-9_./-]*$/.test(value) && !value.includes('..') ? value : undefined
}

export const siteName = import.meta.env.VITE_SITE_NAME?.trim() || '管理后台'
const mark = asset(import.meta.env.VITE_SITE_ICON)
const background = asset(import.meta.env.VITE_SITE_BACKGROUND)
export function configureBrand() {
  document.title = import.meta.env.VITE_SITE_TITLE?.trim() || siteName
  const color = import.meta.env.VITE_SITE_PRIMARY
  if (color && /^#[0-9a-f]{6}$/i.test(color)) {
    document.documentElement.style.setProperty('--tblr-primary', color)
    const rgb = [1, 3, 5].map(i => parseInt(color.slice(i, i + 2), 16))
    document.documentElement.style.setProperty('--tblr-primary-rgb', rgb.join(', '))
    document.querySelector('meta[name="theme-color"]')?.setAttribute('content', color)
  }
}

export function LoginBackground() {
  const [src, set] = useState(background)
  return src && <img className="access-background" alt="" src={src} onError={() => set(undefined)} />
}

export function Brand() {
  const [src, set] = useState(mark)
  return <div className="brand d-flex align-items-center gap-2" title={siteName}>
    <img className="navbar-brand-image" width="32" height="32" src={src ?? '/mark.svg'} alt="" onError={() => set(undefined)} />
    <div className="truncate">{siteName}</div>
  </div>
}

export function Illustration() {
  const [src, set] = useState(background)
  if (src) return <img alt="" src={src} onError={() => set(undefined)} />
  return <svg viewBox="0 0 800 600" className="text-primary" aria-hidden="true" fill="none">
    <use href="/welcome.svg#good-info" />
  </svg>
}
