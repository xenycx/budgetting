import { useId, useState, type KeyboardEvent } from 'react'
import type { CashflowMonth } from '../api/fx'
import { monthLabel, monthShort } from '../design/dates'
import { formatMoney, formatWhole, type Currency } from '../design/money'
import { INK } from '../design/palette'
import { useI18n } from '../i18n'
import { ChartFrame, useHoverIndex } from './core'
import { ivsGeometry } from './geometry'

export interface IncomeVsSpendingProps {
  /** `months` from /api/reports/cashflow (oldest first; default 6). */
  months: CashflowMonth[]
  currency: Currency
  /** Selected period (YYYY-MM); uncontrolled when omitted (defaults to the current month). */
  selected?: string
  onSelect?: (period: string) => void
  title?: string
  hideTitle?: boolean
  /** Plot height in px (default 220). */
  height?: number
  className?: string
}

/**
 * Grouped bars per month: income (accent) and spending (grey). Past months are solid; the current
 * month is hatched and labelled "so far"; future months are empty. Click / arrow keys select a month.
 */
export function IncomeVsSpending({ months, currency, selected, onSelect, title, hideTitle, height = 220, className }: IncomeVsSpendingProps) {
  const { t, locale } = useI18n()
  const c = t.shell.charts
  const label = title ?? c.ivsTitle
  const hatchId = useId().replace(/[^a-zA-Z0-9_-]/g, '')
  const hover = useHoverIndex(months.length, label)
  const currentIdx = months.findIndex((m) => m.is_current)
  const [own, setOwn] = useState<string | null>(null)
  const sel = selected ?? own ?? months[currentIdx >= 0 ? currentIdx : months.length - 1]?.period
  const selIdx = months.findIndex((m) => m.period === sel)
  const focusIdx = hover.index ?? (selIdx >= 0 ? selIdx : null)
  const money = (v: number) => formatMoney(v, currency, locale)
  const pick = (i: number) => {
    const p = months[i]?.period
    if (!p) return
    setOwn(p)
    onSelect?.(p)
  }

  const m = focusIdx != null ? months[focusIdx] : null
  const readout = m
    ? `${monthLabel(m.period, t.shell)}${m.is_current ? ` (${c.soFar})` : ''} · ${c.income} ${money(m.income_minor)} · ${c.spending} ${money(m.spending_minor)} · ${c.net} ${formatMoney(m.net_minor, currency, locale, { signed: true })}`
    : c.noData

  const plotProps = {
    ...hover.plotProps,
    onKeyDown: (e: KeyboardEvent<HTMLDivElement>) => {
      if ((e.key === 'Enter' || e.key === ' ') && hover.index != null) {
        e.preventDefault()
        pick(hover.index)
        return
      }
      hover.plotProps.onKeyDown?.(e)
    },
  }

  return (
    <ChartFrame
      variant="full"
      title={label}
      hideTitle={hideTitle}
      readout={readout}
      legend={[
        { label: c.income, color: 'var(--accent)', kind: 'swatch' },
        { label: c.spending, color: INK.neutral, kind: 'swatch' },
        { label: `${c.current} (${c.soFar})`, color: INK.muted, kind: 'hatch' },
      ]}
      table={{
        columns: [c.month, c.income, c.spending, c.net],
        rows: months.map((mo) => [monthLabel(mo.period, t.shell) + (mo.is_current ? ` (${c.soFar})` : ''), money(mo.income_minor), money(mo.spending_minor), formatMoney(mo.net_minor, currency, locale, { signed: true })]),
      }}
      height={height}
      plotProps={plotProps}
      className={className}
    >
      {(width) => {
        const g = ivsGeometry(months, width, height)
        return (
          <svg width={width} height={height} aria-hidden="true">
            <defs>
              <pattern id={hatchId} width="5" height="5" patternUnits="userSpaceOnUse" patternTransform="rotate(45)">
                <rect width="5" height="5" fill="currentColor" opacity="0.35" />
                <line x1="0" y1="0" x2="0" y2="5" stroke="currentColor" strokeWidth="2.4" />
              </pattern>
            </defs>
            {g.grid.map((gr) => (
              <g key={gr.value}>
                <line className="ch-grid" x1={g.left} x2={g.right} y1={Math.round(gr.y) + 0.5} y2={Math.round(gr.y) + 0.5} />
                <text className="ch-label" x={g.left - 8} y={gr.y + 4} textAnchor="end">
                  {formatWhole(Math.round(gr.value), locale)}
                </text>
              </g>
            ))}
            {g.groups.map((gr, i) => {
              const mo = months[i]
              const dim = focusIdx != null && focusIdx !== i
              const future = !mo.is_past && !mo.is_current
              return (
                <g key={mo.period} style={{ opacity: dim ? 0.45 : 1, transition: 'opacity .25s' }}>
                  {!future && (
                    <>
                      <path className="ch-grow" d={gr.income} style={{ color: 'var(--accent)', fill: mo.is_current ? `url(#${hatchId})` : 'var(--accent)', animationDelay: `${0.3 + i * 0.07}s` }} />
                      <path className="ch-grow" d={gr.spending} style={{ color: INK.neutral, fill: mo.is_current ? `url(#${hatchId})` : INK.neutral, animationDelay: `${0.3 + i * 0.07}s` }} />
                    </>
                  )}
                  <text
                    className="ch-label ch-label--ui"
                    x={gr.cx}
                    y={height - 8}
                    textAnchor="middle"
                    style={{ fill: i === selIdx ? INK.text : INK.dim, fontSize: 12, fontWeight: mo.is_current ? 600 : 400 }}
                  >
                    {monthShort(mo.period, t.shell)}
                    {mo.is_current ? ' •' : ''}
                  </text>
                </g>
              )
            })}
            <rect
              className="ch-hit"
              style={{ cursor: 'pointer' }}
              x={g.left}
              y={g.top}
              width={Math.max(0, g.right - g.left)}
              height={Math.max(0, height - g.top)}
              onPointerMove={(e) => hover.onMove(e, g.indexAt)}
              onClick={(e) => {
                const svg = (e.currentTarget as SVGRectElement).ownerSVGElement
                const left = svg ? svg.getBoundingClientRect().left : 0
                pick(g.indexAt(e.clientX - left))
              }}
            />
          </svg>
        )
      }}
    </ChartFrame>
  )
}
