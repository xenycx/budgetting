import { useEffect, useState } from 'react'
import { formatMoney, type Currency } from '../design/money'
import { categoryColor } from '../design/palette'
import { useI18n } from '../i18n'
import { ringDash } from './geometry'

export interface GoalRingProps {
  saved_minor: number
  target_minor: number
  currency: Currency
  /** Goal colour slot 1–6 (fixed palette); or pass `color`. Default: accent. */
  color_slot?: number
  color?: string
  /** Outer size in px (default 64). */
  size?: number
  /** Ring thickness (default 6). */
  stroke?: number
  /** Goal name for the accessible label / readout. */
  title?: string
  /** Centre text override (default floor(saved/target) %, matching the goals API). */
  center?: string
  className?: string
}

/** Savings-goal progress ring; hover/focus shows "saved / target". */
export function GoalRing({ saved_minor, target_minor, currency, color_slot, color, size = 64, stroke = 6, title, center, className }: GoalRingProps) {
  const { t, locale } = useI18n()
  const [mounted, setMounted] = useState(false)
  const [hover, setHover] = useState(false)
  useEffect(() => {
    const id = requestAnimationFrame(() => setMounted(true))
    return () => cancelAnimationFrame(id)
  }, [])
  const r = (size - stroke) / 2
  const { circumference, offset } = ringDash(saved_minor, target_minor, r)
  // floor, capped at 100 — same as the API's `pct` (100 only when reached)
  const pct = target_minor > 0 ? Math.min(100, Math.floor((Math.max(0, saved_minor) * 100) / target_minor)) : 0
  const ink = color ?? (color_slot ? categoryColor(color_slot) : 'var(--accent)')
  const readout = `${formatMoney(saved_minor, currency, locale)} / ${formatMoney(target_minor, currency, locale)}`
  const label = `${title ?? t.shell.charts.goalTitle}: ${pct}% · ${readout}`
  return (
    <span
      className={['ch-ring', className].filter(Boolean).join(' ')}
      style={{ width: size, height: size }}
      role="img"
      aria-label={label}
      tabIndex={0}
      onPointerEnter={() => setHover(true)}
      onPointerLeave={() => setHover(false)}
      onFocus={() => setHover(true)}
      onBlur={() => setHover(false)}
    >
      <svg width={size} height={size} aria-hidden="true" style={{ transform: 'rotate(-90deg)' }}>
        <circle cx={size / 2} cy={size / 2} r={r} fill="none" stroke="rgba(255,255,255,.08)" strokeWidth={stroke} />
        <circle
          className="ch-ring__arc"
          cx={size / 2}
          cy={size / 2}
          r={r}
          fill="none"
          stroke={ink}
          strokeWidth={stroke}
          strokeLinecap="round"
          strokeDasharray={circumference}
          strokeDashoffset={mounted ? offset : circumference}
          style={{ opacity: saved_minor > 0 ? 1 : 0 }}
        />
      </svg>
      <span className="ch-ring__center" aria-hidden="true" style={{ fontSize: Math.max(10, Math.round(size / 5.3)) }}>
        {center ?? `${pct}%`}
      </span>
      {hover && (
        <span className="ch-bubble" style={{ left: '50%', top: 0 }} aria-hidden="true">
          {readout}
        </span>
      )}
    </span>
  )
}
