import { useId } from 'react'
import type { DashboardHero } from '../api/dashboard'
import { dayMonth } from '../design/dates'
import { formatMoney, type Currency } from '../design/money'
import { useI18n } from '../i18n'
import { ChartFrame, useHoverIndex, type LegendItem } from './core'
import { heroGeometry, type HeroMetric, type HeroType } from './geometry'

export interface HeroChartProps {
  /** `hero` from GET /api/dashboard. */
  hero: DashboardHero
  /** daily = daily spend vs even daily budget; pace = cumulative vs budget pace + dashed forecast. */
  metric: HeroMetric
  type: HeroType
  /** Response currency of the dashboard. */
  currency: Currency
  /** Title override (default "Daily spending · 1–13 Dec" / "Spending pace vs budget"). */
  title?: string
  /** Plot height in px (default 84, the dashboard hero). */
  height?: number
  className?: string
}

/** Compact Safe-to-Spend hero chart (§6.5). Re-animates when metric/type change. */
export function HeroChart({ hero, metric, type, currency, title, height = 84, className }: HeroChartProps) {
  const { t, locale } = useI18n()
  const c = t.shell.charts
  const days = hero.days ?? []
  const pace = metric === 'pace'
  const money = (v: number) => formatMoney(v, currency, locale)

  const range = days.length ? ` · ${dayMonth(days[0].date, t.shell).split(' ')[0]}–${dayMonth(days[days.length - 1].date, t.shell)}` : ''
  const chartTitle = title ?? (pace ? c.paceTitle : c.dailyTitle + range)
  const hover = useHoverIndex(days.length, chartTitle)
  const gradId = useId().replace(/[^a-zA-Z0-9_-]/g, '')

  const last = days.length - 1
  let readout: string
  if (hover.index != null) {
    const d = days[hover.index]
    readout = `${dayMonth(d.date, t.shell)} · ${money(pace ? d.cumulative_minor : d.spent_minor)}`
  } else if (pace && hero.forecast?.length) {
    readout = `${c.forecast} ${money(hero.forecast_month_end_minor)}`
  } else if (last >= 0) {
    readout = `${dayMonth(days[last].date, t.shell)} · ${money(pace ? days[last].cumulative_minor : days[last].spent_minor)}`
  } else {
    readout = c.noData
  }

  const legend: LegendItem[] = [
    { label: c.spent, color: 'var(--accent)', kind: 'line' },
    { label: pace ? c.budgetPace : c.evenDaily, color: 'rgba(255,255,255,.4)', kind: 'dashed' },
  ]
  if (pace && hero.forecast?.length) legend.push({ label: c.forecast, color: 'var(--accent)', kind: 'dotted' })

  const table = pace
    ? {
        columns: [c.date, c.cumulative, c.budgetPace],
        rows: days.map((d, i) => [dayMonth(d.date, t.shell), money(d.cumulative_minor), money(hero.pace?.[i]?.budget_cumulative_minor ?? 0)]),
      }
    : { columns: [c.date, c.spent, c.evenDaily], rows: days.map((d) => [dayMonth(d.date, t.shell), money(d.spent_minor), money(hero.even_daily_minor)]) }

  return (
    <ChartFrame title={chartTitle} readout={readout} legend={legend} table={table} height={height} plotProps={hover.plotProps} className={className}>
      {(width) => {
        const g = heroGeometry(hero, metric, type, width, height)
        const hi = hover.index
        const hx = hi != null ? g.hoverX(hi) : null
        const hy = hi != null ? g.y(g.values[hi]) : null
        const key = `${metric}-${type}`
        return (
          <svg width={width} height={height} aria-hidden="true">
            <defs>
              <linearGradient id={gradId} x1="0" y1="0" x2="0" y2="1">
                <stop offset="0" stopColor="var(--accent)" stopOpacity={0.32} />
                <stop offset="1" stopColor="var(--accent)" stopOpacity={0} />
              </linearGradient>
            </defs>
            <line className="ch-axis" x1={0} x2={width} y1={height - 0.5} y2={height - 0.5} />
            {g.ref && <path key={'r' + key} className="ch-ref ch-fade" d={g.ref} />}
            <g key={key}>
              {g.area && <path className="ch-fade" d={g.area} fill={`url(#${gradId})`} />}
              {g.line && <path className="ch-line ch-draw" d={g.line} pathLength={1} />}
              {g.bars.map((b) => (
                <path
                  key={b.index}
                  className="ch-bar ch-grow"
                  d={b.d}
                  style={{ opacity: hi === b.index ? 1 : 0.75, animationDelay: `${b.index * 0.03}s` }}
                />
              ))}
              {g.count === 1 && type !== 'bars' && <circle className="ch-dot" cx={g.x(0)} cy={g.y(g.values[0])} r={4} />}
              {g.forecast && <path className="ch-forecast ch-fade" d={g.forecast} style={{ animationDelay: '.9s' }} />}
            </g>
            {hx != null && hy != null && (
              <>
                <line className="ch-cross" x1={hx} x2={hx} y1={0} y2={height} />
                <circle className="ch-dot" cx={hx} cy={hy} r={4} />
              </>
            )}
            <rect className="ch-hit" x={0} y={0} width={width} height={height} onPointerMove={(e) => hover.onMove(e, g.indexAt)} onPointerDown={(e) => hover.onMove(e, g.indexAt)} />
          </svg>
        )
      }}
    </ChartFrame>
  )
}
