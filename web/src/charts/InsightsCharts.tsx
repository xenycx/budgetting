// Insights charts: spending by category per month (stacked bars), savings per goal (lines),
// spending calendar (month heatmap), top places (ranked bars) and this month vs last month.
import { useId, useState } from 'react'
import type { CategoriesByMonthReport, CompareReport, GoalsHistoryReport, PaceDay, ReportCategory, TopMerchantsReport } from '../api/fx'
import { dayMonth, monthLabel, monthShort } from '../design/dates'
import { formatMoney, formatWhole, type Currency } from '../design/money'
import { categoryColor, INK } from '../design/palette'
import { useI18n } from '../i18n'
import { ChartFrame, DataTable, useHoverIndex } from './core'
import { deltaTone, heatmapCells, linesGeometry, stackGeometry } from './insightsGeometry'

type Locale = 'ka' | 'en'
const catName = (c: Pick<ReportCategory, 'name_ka' | 'name_en'>, locale: Locale) => (locale === 'ka' ? c.name_ka : c.name_en)
const catColor = (slot: number) => (slot >= 1 && slot <= 6 ? categoryColor(slot) : INK.muted)

export function formatDelta(pct: number | null): string {
  if (pct == null) return '—'
  const sign = pct > 0 ? '+' : pct < 0 ? '−' : ''
  return `${sign}${Math.abs(pct)}%`
}

// ── stacked bars ────────────────────────────────────────────────────────

export interface CategoryMonthsChartProps {
  report: CategoriesByMonthReport
  title?: string
  hideTitle?: boolean
  height?: number
  className?: string
}

export function CategoryMonthsChart({ report, title, hideTitle, height = 240, className }: CategoryMonthsChartProps) {
  const { t, locale } = useI18n()
  const c = t.shell.charts
  const label = title ?? c.catMonthsTitle
  const uid = useId().replace(/[^a-zA-Z0-9_-]/g, '')
  const months = report.months
  const hover = useHoverIndex(months.length, label)
  const cur = report.currency
  const money = (v: number) => formatMoney(v, cur, locale)
  const series = report.categories.map((cat) => months.map((m) => cat.months.find((x) => x.month === m)?.spent_minor ?? 0))
  const i = hover.index ?? months.length - 1
  const readout =
    i >= 0 && months[i]
      ? `${monthLabel(months[i], t.shell)} · ${c.total} ${money(report.totals[i]?.spent_minor ?? 0)}` +
        report.categories
          .map((cat, k) => ({ cat, v: series[k][i] }))
          .filter((x) => x.v > 0)
          .sort((a, b) => b.v - a.v)
          .slice(0, 3)
          .map((x) => ` · ${catName(x.cat, locale)} ${money(x.v)}`)
          .join('')
      : c.noData

  return (
    <ChartFrame
      variant="full"
      title={label}
      hideTitle={hideTitle}
      readout={readout}
      legend={report.categories.map((cat) => ({ label: catName(cat, locale), color: catColor(cat.color_slot), kind: 'swatch' as const }))}
      table={{
        columns: [c.month, ...report.categories.map((cat) => catName(cat, locale)), c.total],
        rows: months.map((m, j) => [monthLabel(m, t.shell), ...series.map((s) => money(s[j])), money(report.totals[j]?.spent_minor ?? 0)]),
      }}
      height={height}
      plotProps={hover.plotProps}
      className={className}
    >
      {(width) => {
        const g = stackGeometry(months.length, series, width, height)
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
            {g.bars.map((b) => {
              const dim = hover.index != null && hover.index !== b.index
              const clip = `${uid}-${b.index}`
              return (
                <g key={months[b.index]} style={{ opacity: dim ? 0.45 : 1, transition: 'opacity .25s' }}>
                  <clipPath id={clip}>
                    <path d={b.outline} />
                  </clipPath>
                  <g clipPath={`url(#${clip})`} className="ch-grow" style={{ animationDelay: `${0.2 + b.index * 0.05}s` }}>
                    {b.segments.map((s) => (
                      <rect key={s.series} x={b.x} y={s.y} width={b.w} height={s.h} fill={catColor(report.categories[s.series].color_slot)} />
                    ))}
                  </g>
                  <text className="ch-label ch-label--ui" x={b.cx} y={height - 8} textAnchor="middle" style={{ fill: b.index === i ? INK.text : INK.dim, fontSize: 12 }}>
                    {monthShort(months[b.index], t.shell)}
                  </text>
                </g>
              )
            })}
            <rect className="ch-hit" x={g.left} y={g.top} width={Math.max(0, g.right - g.left)} height={Math.max(0, height - g.top)} onPointerMove={(e) => hover.onMove(e, g.indexAt)} />
          </svg>
        )
      }}
    </ChartFrame>
  )
}

// ── goal savings lines ──────────────────────────────────────────────────

export interface GoalHistoryChartProps {
  report: GoalsHistoryReport
  title?: string
  hideTitle?: boolean
  height?: number
  className?: string
}

export function GoalHistoryChart({ report, title, hideTitle, height = 220, className }: GoalHistoryChartProps) {
  const { t, locale } = useI18n()
  const c = t.shell.charts
  const label = title ?? c.goalsHistoryTitle
  const months = report.months
  const hover = useHoverIndex(months.length, label)
  const money = (v: number) => formatMoney(v, report.currency, locale)
  const series = report.goals.map((g) => ({ values: months.map((m) => g.points.find((p) => p.month === m)?.saved_minor ?? 0), target: g.target_minor }))
  const i = hover.index ?? months.length - 1
  const readout =
    i >= 0 && months[i] && report.goals.length
      ? `${monthLabel(months[i], t.shell)}` + report.goals.map((g, k) => ` · ${g.name} ${money(series[k].values[i])} / ${money(g.target_minor)}`).join('')
      : c.noData
  const color = (slot: number) => (slot >= 1 && slot <= 6 ? categoryColor(slot) : 'var(--accent)')

  return (
    <ChartFrame
      variant="full"
      title={label}
      hideTitle={hideTitle}
      readout={readout}
      legend={[...report.goals.map((g) => ({ label: g.name, color: color(g.color_slot), kind: 'line' as const })), ...(report.goals.length ? [{ label: c.target, color: INK.dim, kind: 'dashed' as const }] : [])]}
      table={{
        columns: [c.month, ...report.goals.map((g) => g.name)],
        rows: months.map((m, j) => [monthLabel(m, t.shell), ...series.map((s) => money(s.values[j]))]),
      }}
      height={height}
      plotProps={hover.plotProps}
      className={className}
    >
      {(width) => {
        const g = linesGeometry(months.length, series, width, height, { left: 56, right: 14, top: 12, bottom: 28 })
        const step = Math.max(1, Math.ceil(months.length / Math.max(1, Math.floor((g.right - g.left) / 48))))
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
            {months.map((m, j) =>
              j % step === 0 || j === months.length - 1 ? (
                <text key={m} className="ch-label ch-label--ui" x={g.xs[j]} y={height - 8} textAnchor="middle" style={{ fill: j === i ? INK.text : INK.dim, fontSize: 12 }}>
                  {monthShort(m, t.shell)}
                </text>
              ) : null,
            )}
            {g.lines.map((ln, k) => (
              <g key={report.goals[k].id} style={{ color: color(report.goals[k].color_slot) }}>
                {ln.target != null && <line className="ch-ref" x1={g.left} x2={g.right} y1={ln.target} y2={ln.target} style={{ stroke: 'currentColor', opacity: 0.45 }} />}
                <path className="ch-line ch-draw" pathLength={1} d={ln.path} style={{ stroke: 'currentColor' }} />
              </g>
            ))}
            {hover.index != null && (
              <g>
                <line className="ch-cross" x1={g.xs[hover.index]} x2={g.xs[hover.index]} y1={g.top} y2={g.bottom} />
                {g.lines.map((ln, k) => (
                  <circle key={k} className="ch-dot" r={4} cx={ln.points[hover.index!][0]} cy={ln.points[hover.index!][1]} style={{ fill: color(report.goals[k].color_slot) }} />
                ))}
              </g>
            )}
            <rect className="ch-hit" x={g.left - 10} y={g.top} width={Math.max(0, g.right - g.left + 20)} height={Math.max(0, g.bottom - g.top)} onPointerMove={(e) => hover.onMove(e, g.indexAt)} />
          </svg>
        )
      }}
    </ChartFrame>
  )
}

// ── spending calendar ───────────────────────────────────────────────────

export interface SpendingCalendarProps {
  /** YYYY-MM */
  month: string
  /** `days` from /api/reports/pace (daily spending). */
  days: PaceDay[]
  today: string
  currency: Currency
  title?: string
  hideTitle?: boolean
  className?: string
}

export function SpendingCalendar({ month, days, today, currency, title, hideTitle, className }: SpendingCalendarProps) {
  const { t, locale } = useI18n()
  const c = t.shell.charts
  const label = title ?? c.heatmapTitle
  const { cells, rows } = heatmapCells(month, days, today)
  const hover = useHoverIndex(cells.length, label)
  const money = (v: number) => formatMoney(v, currency, locale)
  const sel = hover.index != null ? cells[hover.index] : null
  const total = cells.reduce((a, x) => a + x.spent, 0)
  const readout = sel ? `${dayMonth(sel.date, t.shell)} · ${sel.future ? c.future : sel.spent ? money(sel.spent) : c.noSpend}` : `${monthLabel(month, t.shell)} · ${c.total} ${money(total)}`
  const { onKeyDown, ...plotRest } = hover.plotProps
  return (
    <figure className={['ch', 'ch--full', 'ch-cal', className].filter(Boolean).join(' ')}>
      <div className="ch__head">
        <figcaption className={hideTitle ? 'sr-only' : 'ch__title'}>{label}</figcaption>
        <span className="ch__readout">{readout}</span>
      </div>
      <div
        className="ch__plot ch-cal__grid"
        style={{ gridTemplateRows: `auto repeat(${rows}, 1fr)` }}
        {...plotRest}
        onKeyDown={(e) => {
          // up/down move a week in the calendar; left/right a day
          if (e.key === 'ArrowUp' || e.key === 'ArrowDown') {
            e.preventDefault()
            const cur = hover.index ?? cells.length - 1
            hover.setIndex(Math.max(0, Math.min(cells.length - 1, cur + (e.key === 'ArrowDown' ? 7 : -7))))
            return
          }
          onKeyDown?.(e)
        }}
      >
        {t.shell.weekdaysShort.map((w, k) => (
          <span key={w} className="ch-cal__wd" style={{ gridColumn: k + 1 }} aria-hidden="true">
            {w}
          </span>
        ))}
        {cells.map((cell, k) => (
          <span
            key={cell.date}
            className={['ch-cal__cell', `l${cell.level}`, cell.future && 'is-future', cell.date === today && 'is-today', hover.index === k && 'is-on'].filter(Boolean).join(' ')}
            style={{ gridColumn: cell.col + 1, gridRow: cell.row + 2 }}
            onPointerEnter={() => hover.setIndex(k)}
            aria-hidden="true"
          >
            {cell.day}
          </span>
        ))}
      </div>
      <div className="ch-cal__scale" aria-hidden="true">
        <span>{c.less}</span>
        {[0, 1, 2, 3, 4].map((l) => (
          <span key={l} className={`ch-cal__cell ch-cal__key l${l}`} />
        ))}
        <span>{c.more}</span>
      </div>
      <DataTable title={label} data={{ columns: [c.date, c.spent], rows: cells.filter((x) => !x.future).map((x) => [dayMonth(x.date, t.shell), money(x.spent)]) }} />
    </figure>
  )
}

// ── top places ──────────────────────────────────────────────────────────

export interface MerchantBarsProps {
  report: TopMerchantsReport
  title?: string
  hideTitle?: boolean
  className?: string
}

export function MerchantBars({ report, title, hideTitle, className }: MerchantBarsProps) {
  const { t, locale } = useI18n()
  const c = t.shell.charts
  const label = title ?? c.merchantsTitle
  const money = (v: number) => formatMoney(v, report.currency, locale)
  const [on, setOn] = useState<number | null>(null)
  const top = Math.max(1, ...report.items.map((x) => x.spent_minor))
  const sel = on != null ? report.items[on] : null
  const readout = sel ? `${sel.merchant} · ${money(sel.spent_minor)} · ${sel.count} ${c.entries.toLowerCase()} · ${sel.share_pct}%` : `${c.total} ${money(report.total_minor)}`
  return (
    <figure className={['ch', 'ch--full', className].filter(Boolean).join(' ')}>
      <div className="ch__head">
        <figcaption className={hideTitle ? 'sr-only' : 'ch__title'}>{label}</figcaption>
        <span className="ch__readout">{readout}</span>
      </div>
      {report.items.length === 0 ? (
        <p className="ch-empty">{c.noData}</p>
      ) : (
        <ol className="ch-rank" data-hover={on != null} onPointerLeave={() => setOn(null)}>
          {report.items.map((m, k) => (
            <li key={m.merchant + k} className="ch-rank__row" data-on={on === k} tabIndex={0} onPointerEnter={() => setOn(k)} onFocus={() => setOn(k)} onBlur={() => setOn(null)}>
              <span className="ch-rank__top">
                <span className="ch-rank__name">
                  <span className="ch-rank__n num">{k + 1}</span>
                  {m.merchant}
                </span>
                <span className="ch-rank__val">{money(m.spent_minor)}</span>
              </span>
              <span className="ch-rank__track" aria-hidden="true">
                <span className="ch-rank__bar ch-grow-x" style={{ width: `${(m.spent_minor / top) * 100}%`, background: categoryColor(m.category_slug), animationDelay: `${0.1 + k * 0.04}s` }} />
              </span>
            </li>
          ))}
        </ol>
      )}
      <DataTable
        title={label}
        data={{ columns: [c.merchant, c.spent, c.entries, c.share], rows: report.items.map((m) => [m.merchant, money(m.spent_minor), m.count, `${m.share_pct}%`]) }}
      />
    </figure>
  )
}

// ── this month vs last month ────────────────────────────────────────────

export interface MonthCompareProps {
  report: CompareReport
  title?: string
  hideTitle?: boolean
  /** Rows to show (default all). */
  limit?: number
  className?: string
}

export function MonthCompare({ report, title, hideTitle, limit, className }: MonthCompareProps) {
  const { t, locale } = useI18n()
  const c = t.shell.charts
  const label = title ?? c.compareTitle
  const money = (v: number) => formatMoney(v, report.currency, locale)
  const rows = limit ? report.categories.slice(0, limit) : report.categories
  const top = Math.max(1, ...rows.flatMap((r) => [r.current_minor, r.previous_minor]))
  const tone = deltaTone(report.total.delta_pct)
  return (
    <figure className={['ch', 'ch--full', 'ch-cmp', className].filter(Boolean).join(' ')}>
      <div className="ch__head">
        <figcaption className={hideTitle ? 'sr-only' : 'ch__title'}>{label}</figcaption>
        <span className="ch__readout">{report.to_date ? c.sameDays(report.days) : `${monthLabel(report.period, t.shell)} · ${monthLabel(report.previous, t.shell)}`}</span>
      </div>
      <div className="ch-cmp__total">
        <div>
          <span className="ch-cmp__k">{monthLabel(report.period, t.shell)}</span>
          <span className="ch-cmp__v">{money(report.total.current_minor)}</span>
        </div>
        <div>
          <span className="ch-cmp__k">{c.previous}</span>
          <span className="ch-cmp__v muted">{money(report.total.previous_minor)}</span>
        </div>
        <span className={`ch-delta ch-delta--${tone}`}>{formatDelta(report.total.delta_pct)}</span>
      </div>
      {rows.length === 0 ? (
        <p className="ch-empty">{c.noData}</p>
      ) : (
        <ul className="ch-cmp__rows">
          {rows.map((r) => (
            <li key={r.slug} className="ch-cmp__row">
              <span className="ch-cmp__name" title={catName(r, locale)}>
                <span className="ch-cmp__dot" style={{ background: catColor(r.color_slot) }} aria-hidden="true" />
                {catName(r, locale)}
              </span>
              <span className="ch-cmp__bars" aria-hidden="true">
                <span className="ch-cmp__bar ch-grow-x" style={{ width: `${(r.current_minor / top) * 100}%`, background: catColor(r.color_slot) }} />
                <span className="ch-cmp__bar ch-cmp__bar--prev ch-grow-x" style={{ width: `${(r.previous_minor / top) * 100}%` }} />
              </span>
              <span className="ch-cmp__val">{money(r.current_minor)}</span>
              <span className={`ch-delta ch-delta--${deltaTone(r.delta_pct)}`}>{formatDelta(r.delta_pct)}</span>
            </li>
          ))}
        </ul>
      )}
      <DataTable
        title={label}
        data={{
          columns: [c.category, monthLabel(report.period, t.shell), c.previous, c.change],
          rows: report.categories.map((r) => [catName(r, locale), money(r.current_minor), money(r.previous_minor), formatDelta(r.delta_pct)]),
        }}
      />
    </figure>
  )
}
