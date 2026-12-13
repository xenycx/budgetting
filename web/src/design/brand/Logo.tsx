// Brand logo: the mark is a lari sign (₾) whose bowl is a Safe-to-Spend gauge — the short
// tail of the arc is the part that is still safe to spend. Same geometry as
// docs/assets/logo-mark.svg and web/public/favicon.svg (32×32 grid, 3-unit strokes).
// Ink follows currentColor; the tail takes the theme accent (mint --good on Obsidian).
import type { CSSProperties } from 'react'
import './logo.css'

/** Product name (Latin). The Georgian name is NAME_KA. */
export const NAME = 'Qisa'
export const NAME_KA = 'ქისა'

export const LOGO_PATHS = {
  /** bowl (from the base, round the left and over the top) + base bar + two stems */
  ink: 'M16 25A7.5 7.5 0 1 1 20.6 11.6M7.5 25H24.5M13 6.5V14M19 6.5V14',
  /** gauge tail: what is still safe to spend */
  safe: 'M20.6 11.6A7.5 7.5 0 0 1 23.5 18',
} as const

export interface LogoProps {
  /** `mark` = square tile only; `full` = tile + wordmark. Default `mark`. */
  variant?: 'mark' | 'full'
  /** Height in px (the mark is square). Default 26. */
  size?: number
  /** Wordmark text for `full` (e.g. the localized brand). Default NAME. */
  name?: string
  /** Accessible name. Default NAME; pass null when a parent already names it (decorative). */
  title?: string | null
  className?: string
  style?: CSSProperties
}

function Mark({ size, title }: { size: number; title: string | null }) {
  const a11y = title ? { role: 'img', 'aria-label': title } : { 'aria-hidden': true as const }
  return (
    <svg className="q-logo__mark" viewBox="0 0 32 32" width={size} height={size} focusable="false" {...a11y}>
      {title && <title>{title}</title>}
      <rect className="q-logo__tile" x=".5" y=".5" width="31" height="31" rx="7.5" />
      <g fill="none" strokeWidth={3} strokeLinecap="round">
        <path className="q-logo__safe" d={LOGO_PATHS.safe} />
        <path d={LOGO_PATHS.ink} stroke="currentColor" />
      </g>
    </svg>
  )
}

export function Logo({ variant = 'mark', size = 26, name = NAME, title = NAME, className, style }: LogoProps) {
  if (variant === 'mark') {
    return (
      <span className={['q-logo', className].filter(Boolean).join(' ')} style={style}>
        <Mark size={size} title={title} />
      </span>
    )
  }
  const a11y = title ? { role: 'img', 'aria-label': title } : { 'aria-hidden': true as const }
  return (
    <span className={['q-logo', 'q-logo--full', className].filter(Boolean).join(' ')} style={{ ...style, ['--q-logo-size' as string]: `${size}px` }} {...a11y}>
      <Mark size={size} title={null} />
      <span className="q-logo__name">{name}</span>
    </span>
  )
}
