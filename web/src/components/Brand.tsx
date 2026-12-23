import { useState } from 'react'
import { KeyRound, ShieldCheck, UserRound } from 'lucide-react'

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
    document.documentElement.style.setProperty('--color-primary', color)
    document.querySelector('meta[name="theme-color"]')?.setAttribute('content', color)
  }
}

export function Brand({ caption = false }: { caption?: boolean }) {
  const [src, set] = useState(mark)
  return <div className="brand" title={siteName}>
    <img width="40" height="40" src={src ?? '/mark.svg'} alt="" onError={() => set(undefined)} />
    <div className="min-w-0">
      <span className="block truncate text-lg font-semibold">{siteName}</span>
      {caption && <span className="brand-caption" aria-hidden="true">ADMIN CONSOLE</span>}
    </div>
  </div>
}

// The two surfaces share the same built-in artwork and site override.
export function Illustration({ light = false }: { light?: boolean }) {
  const [src, set] = useState(background)
  if (src) return <img alt="" src={src} onError={() => set(undefined)} className="w-full object-cover" />
  const line = light ? '#729156' : '#b3fb66'
  const accent = light ? '#5f941d' : '#a2f540'
  const disc = light ? '#fcfff9' : '#1a2824'
  return <svg viewBox="0 0 440 440" className="w-full" fill="none" aria-hidden="true">
    <defs>
      <radialGradient id="aura">
        <stop stopColor="#a3f747" stopOpacity=".26" /><stop offset="1" stopColor="#a3f747" stopOpacity="0" />
      </radialGradient>
      <linearGradient id="lens" x1="0" y1="0" x2="1" y2="1">
        <stop stopColor={light ? '#f9fffd' : '#374e36'} />
        <stop offset=".5" stopColor={disc} /><stop offset="1" stopColor={light ? '#d9edbd' : '#101d19'} />
      </linearGradient>
      <linearGradient id="rim" x1=".3" y1="0" x2=".7" y2="1">
        <stop stopColor={line} /><stop offset=".56" stopColor={line} stopOpacity=".15" /><stop offset="1" stopColor={line} stopOpacity=".65" />
      </linearGradient>
    </defs>
    <circle cx="220" cy="220" r="220" fill="url(#aura)" />
    <g stroke={line}>
      <circle cx="220" cy="220" r="194" opacity=".14" />
      <circle cx="220" cy="220" r="166" opacity=".25" strokeDasharray="3 7" />
      <circle cx="220" cy="220" r="136" opacity=".33" />
      <circle cx="220" cy="220" r="104" opacity=".24" />
    </g>
    <g stroke="url(#rim)" strokeLinecap="round">
      <circle cx="220" cy="220" r="146" strokeWidth="4" pathLength="360" strokeDasharray=".05 3.95" />
      <circle cx="220" cy="220" r="84" strokeWidth="1.5" />
    </g>
    <g stroke={accent} strokeWidth="2.5" strokeLinecap="round">
      <path d="M220 84a136 136 0 0 1 113 60M220 356a136 136 0 0 1-113-60" />
      <path d="M30 220h-8m396 0h-8M220 22v8m0 380v8" />
    </g>
    <circle cx="220" cy="220" r="77" fill="url(#lens)" stroke="url(#rim)" />
    <ShieldCheck x="175" y="175" width="90" height="90" strokeWidth="1.35" color={accent} />
    {[[102, 289], [340, 67], [219, 84], [375, 279], [80, 86], [268, 348]].map(([x, y], i) =>
      <g key={i} fill={i % 2 ? '#78aaff' : accent}>
        <circle cx={x} cy={y} r="15" opacity=".08" />
        <circle cx={x} cy={y} r="8" opacity=".2" />
        <circle cx={x} cy={y} r="4" />
      </g>)}
    <g fill="url(#lens)" stroke="url(#rim)">
      <circle cx="106" cy="151" r="29" /><circle cx="322" cy="309" r="29" />
    </g>
    <UserRound x="92" y="137" width="28" height="28" strokeWidth="1.7" color={accent} />
    <KeyRound x="309" y="296" width="26" height="26" strokeWidth="1.7" color={accent} />
  </svg>
}
