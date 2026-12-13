import { useEffect, useState, type KeyboardEvent, type ReactNode } from 'react'
import type { CategorySlug } from '../api/ledger'
import { formatMoney, type Currency } from '../design/money'
import { categoryColor } from '../design/palette'
import { useI18n } from '../i18n'
import { DataTable } from './core'
import { segmentWidths } from './geometry'

export interface BudgetSegment {
  slug: CategorySlug
  color_slot: number
  name_ka: string
  name_en: string
  spent_minor: number
  limit_minor: number
  carried_minor: number
}

export interface SegmentedBudgetBarProps {
  /** `budget.categories` from /api/dashboard (or envelopes mapped to this shape), palette order. */
  categories: BudgetSegment[]
  currency: Currency
  /** Line under the bar when nothing is hovered (e.g. "1 813,02 ₾ spent of 3 014,70 ₾"). */
  caption?: ReactNode
  /** Accessible title (default "Budget split by category"). */
  title?: string
  /** Bar thickness in px (default 6). */
  height?: number
  className?: string
}

/** One segment per category as a share of the total budget (limit + carried); the remainder is the track. */
export function SegmentedBudgetBar({ categories, currency, caption, title, height = 6, className }: SegmentedBudgetBarProps) {
  const { t, locale } = useI18n()
  const c = t.shell.charts
  const [mounted, setMounted] = useState(false)
  const [hover, setHover] = useState<number | null>(null)
  useEffect(() => {
    const id = requestAnimationFrame(() => setMounted(true))
    return () => cancelAnimationFrame(id)
  }, [])
  const { widths } = segmentWidths(categories)
  const name = (s: BudgetSegment) => (locale === 'ka' ? s.name_ka : s.name_en)
  const money = (v: number) => formatMoney(v, currency, locale)
  const label = title ?? c.budgetBarTitle

  const describe = (s: BudgetSegment) => {
    const cap = s.limit_minor + s.carried_minor
    const pct = cap > 0 ? Math.round((s.spent_minor * 100) / cap) : null
    return `${name(s)} · ${money(s.spent_minor)} / ${money(cap)}${pct != null ? ` · ${pct}%` : ''}`
  }

  const visible = categories.map((s, i) => ({ s, i })).filter(({ i }) => widths[i] > 0)
  const onKeyDown = (e: KeyboardEvent) => {
    if (!visible.length) return
    const pos = visible.findIndex((v) => v.i === hover)
    if (e.key === 'ArrowRight') setHover(visible[(pos + 1) % visible.length].i)
    else if (e.key === 'ArrowLeft') setHover(visible[(pos - 1 + visible.length) % visible.length].i)
    else if (e.key === 'Escape') setHover(null)
    else return
    e.preventDefault()
  }

  return (
    <figure className={['ch', className].filter(Boolean).join(' ')} style={{ gap: 8 }}>
      <figcaption className="sr-only">{label}</figcaption>
      <div
        className="ch-seg"
        style={{ height }}
        data-hover={hover != null ? 'true' : undefined}
        tabIndex={visible.length ? 0 : undefined}
        aria-label={label}
        onKeyDown={onKeyDown}
        onBlur={() => setHover(null)}
        onPointerLeave={() => setHover(null)}
      >
        {categories.map((s, i) => (
          <div
            key={s.slug + i}
            className="ch-seg__part"
            data-on={hover === i ? 'true' : undefined}
            style={{ width: mounted ? `${widths[i]}%` : 0, background: categoryColor(s.color_slot ?? s.slug), display: widths[i] > 0 ? undefined : 'none' }}
            onPointerEnter={() => setHover(i)}
          />
        ))}
      </div>
      <div className="ch-seg__caption">{hover != null ? describe(categories[hover]) : caption}</div>
      <DataTable
        title={label}
        data={{
          columns: [c.category, c.spent, c.budget],
          rows: categories.map((s) => [name(s), money(s.spent_minor), money(s.limit_minor + s.carried_minor)]),
        }}
      />
    </figure>
  )
}
