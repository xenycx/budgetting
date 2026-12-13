import { useEffect, useState, type KeyboardEvent } from 'react'
import type { BudgetStatus, CategorySlug, Envelope } from '../api/ledger'
import { Icon } from '../design/icons'
import { formatMoney, type Currency } from '../design/money'
import { categoryColor, CATEGORY_PALETTE, INK, statusTone } from '../design/palette'
import { useI18n } from '../i18n'
import { DataTable, Legend } from './core'
import { bvaScale } from './geometry'

export interface BudgetVsActualRow {
  slug: CategorySlug
  color_slot: number
  name_ka: string
  name_en: string
  limit_minor: number
  carried_minor: number
  spent_minor: number
  /** null when limit + carried = 0 (reports API). */
  pct: number | null
  status: BudgetStatus
}

/** GET /api/envelopes item → BudgetVsActual / SegmentedBudgetBar row (envelopes nest `category`). */
export function envelopeToRow(e: Envelope): BudgetVsActualRow {
  return {
    slug: e.category.slug,
    color_slot: e.category.color_slot,
    name_ka: e.category.name_ka,
    name_en: e.category.name_en,
    limit_minor: e.limit_minor,
    carried_minor: e.carried_minor,
    spent_minor: e.spent_minor,
    pct: e.limit_minor + e.carried_minor > 0 ? e.pct : null,
    status: e.status,
  }
}

export interface BudgetVsActualProps {
  /** `items` from /api/reports/budget-vs-actual (envelopes and dashboard categories fit too). */
  items: BudgetVsActualRow[]
  currency: Currency
  /** Default "Budget vs actual". */
  title?: string
  hideTitle?: boolean
  className?: string
}

/** Paired horizontal bars per category on one shared scale: budget (limit + carried) above, actual below. */
export function BudgetVsActual({ items, currency, title, hideTitle, className }: BudgetVsActualProps) {
  const { t, locale } = useI18n()
  const c = t.shell.charts
  const label = title ?? c.bvaTitle
  const [mounted, setMounted] = useState(false)
  const [hover, setHover] = useState<number | null>(null)
  useEffect(() => {
    const id = requestAnimationFrame(() => setMounted(true))
    return () => cancelAnimationFrame(id)
  }, [])
  const scale = bvaScale(items)
  const money = (v: number) => formatMoney(v, currency, locale)
  const name = (r: BudgetVsActualRow) => (locale === 'ka' ? r.name_ka : r.name_en)

  const readoutFor = (r: BudgetVsActualRow) => {
    const tone = statusTone(r.status)
    return `${name(r)} · ${money(r.spent_minor)} / ${money(r.limit_minor + r.carried_minor)}${r.pct != null ? ` · ${r.pct}%` : ''} · ${t.shell.status[tone]}`
  }

  const onKeyDown = (e: KeyboardEvent) => {
    if (!items.length) return
    if (e.key === 'ArrowDown') setHover((h) => (h == null ? 0 : Math.min(items.length - 1, h + 1)))
    else if (e.key === 'ArrowUp') setHover((h) => (h == null ? items.length - 1 : Math.max(0, h - 1)))
    else if (e.key === 'Escape') setHover(null)
    else return
    e.preventDefault()
  }

  const actualSwatch = `linear-gradient(90deg, ${CATEGORY_PALETTE.slice(0, 3)
    .map((p, i) => `${p.color} ${i * 33.3}% ${(i + 1) * 33.3}%`)
    .join(', ')})`

  return (
    <figure className={['ch', 'ch--full', className].filter(Boolean).join(' ')} style={{ gap: 10 }}>
      <div className="ch__head">
        <figcaption className={hideTitle ? 'sr-only' : 'ch__title'}>{label}</figcaption>
        <span className="ch__readout">{hover != null ? readoutFor(items[hover]) : ' '}</span>
      </div>
      <div
        className="ch-bva"
        data-hover={hover != null ? 'true' : undefined}
        tabIndex={items.length ? 0 : undefined}
        aria-label={label}
        onKeyDown={onKeyDown}
        onBlur={() => setHover(null)}
        onPointerLeave={() => setHover(null)}
        style={{ borderRadius: 6 }}
      >
        {items.map((r, i) => {
          const cap = r.limit_minor + r.carried_minor
          const tone = statusTone(r.status)
          const ink = tone === 'over' ? INK.over : categoryColor(r.color_slot ?? r.slug)
          return (
            <div key={r.slug + i} className="ch-bva__row" data-on={hover === i ? 'true' : undefined} onPointerEnter={() => setHover(i)}>
              <div className="ch-bva__top">
                <span className="ch-bva__name">{name(r)}</span>
                <span className="ch-bva__vals">
                  {money(r.spent_minor)} / {money(cap)} ·{' '}
                  <span style={{ color: tone === 'good' ? INK.text : INK[tone] }}>{r.pct != null ? `${r.pct}%` : '—'}</span>
                  {tone !== 'good' && <Icon name="alert" size={12} strokeWidth={2} color={INK[tone]} title={t.shell.status[tone]} />}
                </span>
              </div>
              <div className="ch-bva__bars" aria-hidden="true">
                <div className="ch-bva__bar ch-bva__bar--budget" style={{ width: mounted ? `${scale(cap)}%` : 0 }} />
                <div className="ch-bva__bar" style={{ width: mounted ? `${scale(r.spent_minor)}%` : 0, background: ink, transitionDelay: `${0.05 * i}s` }} />
              </div>
            </div>
          )
        })}
      </div>
      <Legend
        items={[
          { label: c.budget, color: 'rgba(255,255,255,.3)', kind: 'swatch' },
          { label: c.actual, color: INK.muted, kind: 'swatch', background: actualSwatch },
        ]}
      />
      <DataTable
        title={label}
        data={{
          columns: [c.category, c.budget, c.actual, '%'],
          rows: items.map((r) => [name(r), money(r.limit_minor + r.carried_minor), money(r.spent_minor), r.pct != null ? `${r.pct}%` : '—']),
        }}
      />
    </figure>
  )
}
