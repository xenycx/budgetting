import type { DashboardHero } from '../api/dashboard'
import type { PaceReport } from '../api/fx'
import { parseYMD } from '../design/dates'
import { formatMoney, formatWhole, type Currency } from '../design/money'
import { useI18n } from '../i18n'
import { ChartFrame, useHoverIndex, type LegendItem } from './core'
import { paceGeometry, type PaceInput } from './geometry'

/** Normalised PaceChart input; build it with paceFromReport() or paceFromHero(). */
export type PaceChartData = PaceInput & {
  /** YYYY-MM-DD per actual day (for readouts / table). */
  dates: string[]
}

/** From GET /api/reports/pace. */
export function paceFromReport(r: PaceReport): PaceChartData {
  return {
    days_in_month: r.days_in_month,
    actual: r.days.map((d) => d.cumulative_minor),
    dates: r.days.map((d) => d.date),
    pace: r.budget_pace.map((p) => p.cumulative_minor),
    forecast: r.forecast?.points.map((p) => p.cumulative_minor) ?? [],
    todayDay: r.today ? parseYMD(r.today).d : null,
    budget: r.budget_minor,
  }
}

/** From the dashboard `hero` (+ `today` when the month is the current one). */
export function paceFromHero(hero: DashboardHero, today?: string | null): PaceChartData {
  const sameMonth = today && hero.pace?.[0] && today.slice(0, 7) === hero.pace[0].date.slice(0, 7)
  return {
    days_in_month: hero.days_in_month,
    actual: hero.days.map((d) => d.cumulative_minor),
    dates: hero.days.map((d) => d.date),
    pace: hero.pace.map((p) => p.budget_cumulative_minor),
    forecast: hero.forecast.map((p) => p.cumulative_minor),
    todayDay: sameMonth ? parseYMD(today!).d : null,
    budget: hero.pace.length ? hero.pace[hero.pace.length - 1].budget_cumulative_minor : 0,
  }
}

export interface PaceChartProps {
  data: PaceChartData
  currency: Currency
  /** Default "Spending pace vs budget". */
  title?: string
  /** Hide the visible title when the card already has a heading (still announced). */
  hideTitle?: boolean
  /** Plot height in px (default 240). */
  height?: number
  className?: string
}

/** Cumulative spending vs the even budget line with a dotted run-rate forecast and a "Today" marker. */
export function PaceChart({ data, currency, title, hideTitle, height = 240, className }: PaceChartProps) {
  const { t, locale } = useI18n()
  const c = t.shell.charts
  const label = title ?? c.paceTitle
  const hover = useHoverIndex(data.actual.length, label)
  const money = (v: number) => formatMoney(v, currency, locale)

  const hi = hover.index ?? (data.actual.length ? data.actual.length - 1 : null)
  const readout =
    hi != null
      ? `${c.dayOf(hi + 1)} · ${c.spent} ${money(data.actual[hi])} · ${c.budgetPace} ${money(data.pace[hi] ?? 0)}`
      : `${c.budget} ${money(data.budget)}`

  const legend: LegendItem[] = [
    { label: c.actual, color: 'var(--accent)', kind: 'line' },
    { label: c.budgetPace, color: 'var(--dim)', kind: 'dashed' },
  ]
  if (data.forecast.length > 1) legend.push({ label: c.forecast, color: 'var(--accent)', kind: 'dotted' })

  const table = {
    columns: [c.day, c.cumulative, c.budgetPace],
    rows: data.pace.map((p, i) => [String(i + 1), i < data.actual.length ? money(data.actual[i]) : '—', money(p)]),
  }

  return (
    <ChartFrame variant="full" title={label} hideTitle={hideTitle} readout={readout} legend={legend} table={table} height={height} plotProps={hover.plotProps} className={className}>
      {(width) => {
        const g = paceGeometry(data, width, height)
        const fcEnd = data.forecast.length ? data.forecast[data.forecast.length - 1] : 0
        const hx = hi != null ? g.x(hi + 1) : null
        const hy = hi != null ? g.y(data.actual[hi]) : null
        return (
          <svg width={width} height={height} aria-hidden="true">
            {g.grid.map((gr) => (
              <g key={gr.value}>
                <line className="ch-grid" x1={g.left} x2={g.right} y1={Math.round(gr.y) + 0.5} y2={Math.round(gr.y) + 0.5} />
                <text className="ch-label" x={g.left - 8} y={gr.y + 4} textAnchor="end">
                  {formatWhole(Math.round(gr.value), locale)}
                </text>
              </g>
            ))}
            {g.xTicks.map((tk) => (
              <text key={tk.day} className="ch-label" x={tk.x} y={height - 6} textAnchor="middle">
                {tk.day}
              </text>
            ))}
            {g.todayX != null && (
              <g className="ch-fade">
                <line className="ch-today" x1={g.todayX} x2={g.todayX} y1={g.top - 4} y2={g.bottom} />
                <text className="ch-label ch-label--ui" x={g.todayX} y={10} textAnchor="middle" style={{ fill: 'var(--muted)', fontSize: 10 }}>
                  {c.today}
                </text>
              </g>
            )}
            {g.ideal && <path className="ch-ref ch-ref--strong ch-fade" d={g.ideal} />}
            {g.forecast && <path className="ch-forecast ch-fade" d={g.forecast} style={{ animationDelay: '.9s' }} />}
            {g.actual && <path className="ch-line ch-draw" d={g.actual} pathLength={1} />}
            {data.actual.length === 1 && <circle className="ch-dot" cx={g.x(1)} cy={g.y(data.actual[0])} r={4} />}
            {g.forecastEnd && (
              <text
                className="ch-label ch-fade"
                x={g.right - 4}
                y={Math.max(g.top + 8, g.forecastEnd.y - 10)}
                textAnchor="end"
                style={{ fill: 'var(--text-2)', animationDelay: '1.1s' }}
              >
                {c.forecastLabel(money(fcEnd))}
              </text>
            )}
            {hover.index != null && hx != null && <line className="ch-cross" x1={hx} x2={hx} y1={g.top} y2={g.bottom} />}
            {hx != null && hy != null && <circle className="ch-dot" cx={hx} cy={hy} r={4.5} />}
            <rect
              className="ch-hit"
              x={g.left}
              y={g.top}
              width={Math.max(0, g.right - g.left)}
              height={Math.max(0, g.bottom - g.top)}
              onPointerMove={(e) => hover.onMove(e, g.indexAt)}
              onPointerDown={(e) => hover.onMove(e, g.indexAt)}
            />
          </svg>
        )
      }}
    </ChartFrame>
  )
}
