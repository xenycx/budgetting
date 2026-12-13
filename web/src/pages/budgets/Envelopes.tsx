// Category budgets (envelopes): limit stepper, rollover toggle, available, pace bar. Limits are GEL.
// Edits apply at once and are saved with a short debounce; PUTs are serialised.
import { useEffect, useRef, useState } from 'react'
import { categoryName, putEnvelopes, type Envelope, type EnvelopeInput, type EnvelopesResponse, type ScopeFilter } from '../../api/ledger'
import { addMonths, CategoryBadge, categoryColor, formatMoney, Glass, Icon, minorToDecimal, Money, monthLabel, parseAmount, showToast } from '../../design'
import { useI18n } from '../../i18n'

const STEP = 1000 // 10 ₾
const DEBOUNCE = 600

/** Recomputes the derived fields of one envelope after a local limit change (same rules as the API). */
export function recompute(e: Envelope, limit: number, rollover: boolean): Envelope {
  const budget = limit + e.carried_minor
  const available = budget - e.spent_minor
  const pct = budget > 0 ? Math.round((e.spent_minor * 100) / budget) : e.spent_minor > 0 ? 100 : 0
  const status = e.spent_minor > budget ? 'over' : budget > 0 && e.spent_minor * 100 >= budget * 85 ? 'warning' : 'ok'
  return { ...e, limit_minor: limit, rollover, available_minor: available, pct, status }
}

function totals(items: Envelope[]): EnvelopesResponse['totals'] {
  const limit = items.reduce((a, e) => a + e.limit_minor, 0)
  const carried = items.reduce((a, e) => a + e.carried_minor, 0)
  const spent = items.reduce((a, e) => a + e.spent_minor, 0)
  const budget = limit + carried
  return {
    limit_minor: limit,
    carried_minor: carried,
    spent_minor: spent,
    available_minor: budget - spent,
    pct: budget > 0 ? Math.round((spent * 100) / budget) : spent > 0 ? 100 : 0,
    status: spent > budget ? 'over' : budget > 0 && spent * 100 >= budget * 85 ? 'warning' : 'ok',
  }
}

export function EnvelopesCard({ data, period, scope, onSaved }: { data: EnvelopesResponse; period: string; scope: ScopeFilter; onSaved: (r: EnvelopesResponse) => void }) {
  const { t, locale } = useI18n()
  const b = t.budgets
  const [items, setItems] = useState<Envelope[]>(data.items)
  const [saving, setSaving] = useState(false)
  const pending = useRef(new Map<string, EnvelopeInput>())
  const timer = useRef<number | undefined>(undefined)
  const queue = useRef<Promise<unknown>>(Promise.resolve())
  const edits = useRef(0)

  // New server data (period/scope change or refetch) replaces local state unless edits are queued.
  useEffect(() => {
    if (pending.current.size === 0) setItems(data.items)
  }, [data])

  useEffect(() => () => window.clearTimeout(timer.current), [])

  const flush = () => {
    const batch = Array.from(pending.current.values())
    pending.current.clear()
    if (!batch.length) return
    const at = edits.current
    setSaving(true)
    const run = queue.current.then(async () => {
      try {
        const r = await putEnvelopes(batch, { period, scope })
        if (at === edits.current && pending.current.size === 0) setItems(r.items)
        onSaved(r)
      } catch {
        showToast({ message: b.saveFailed, tone: 'over' })
        setItems(data.items)
      } finally {
        if (at === edits.current) setSaving(false)
      }
    })
    queue.current = run.catch(() => undefined)
  }

  const change = (e: Envelope, limit: number, rollover: boolean, immediate = false) => {
    const lim = Math.max(0, limit)
    edits.current++
    setItems((xs) => xs.map((x) => (x.category_id === e.category_id ? recompute(x, lim, rollover) : x)))
    pending.current.set(e.category_id, { category_id: e.category_id, limit_minor: lim, rollover })
    window.clearTimeout(timer.current)
    if (immediate) flush()
    else timer.current = window.setTimeout(flush, DEBOUNCE)
  }

  const tot = totals(items)
  const locked = data.closed
  const prevMonth = monthLabel(addMonths(period, -1), t.shell)

  return (
    <Glass as="section" className="bd-env in" style={{ ['--i' as string]: 1 }} aria-labelledby="bd-env-title">
      <div className="bd-env__head">
        <div>
          <h2 id="bd-env-title" className="ui-card__title">
            {b.envelopes}
          </h2>
          <Money minor={tot.available_minor} currency="GEL" size="lg" tone={tot.available_minor < 0 ? 'over' : undefined} />
          <div className="bd-env__rem">{b.remLine(formatMoney(tot.limit_minor + tot.carried_minor, 'GEL', locale), tot.pct)}</div>
        </div>
        <div className="bd-env__meta">
          {tot.carried_minor > 0 && (
            <div>
              <Money minor={tot.carried_minor} currency="GEL" signed className="bd-env__carried" /> <span>{b.carried(prevMonth)}</span>
            </div>
          )}
          <div className="dim" aria-live="polite">
            {saving ? b.saving : b.gelNote}
          </div>
        </div>
      </div>
      {(data.defaulted || locked) && (
        <p className="bd-env__note">
          <Icon name="info" size={14} />
          {locked ? b.closed : b.defaulted}
        </p>
      )}
      <ul className="bd-env__list">
        {items.map((e) => (
          <EnvelopeRow key={e.category_id} e={e} locked={locked} onChange={change} />
        ))}
      </ul>
    </Glass>
  )
}

function EnvelopeRow({ e, locked, onChange }: { e: Envelope; locked: boolean; onChange: (e: Envelope, limit: number, rollover: boolean, immediate?: boolean) => void }) {
  const { t, locale } = useI18n()
  const b = t.budgets
  const name = categoryName(e.category, locale)
  const [draft, setDraft] = useState<string | null>(null)
  const [mounted, setMounted] = useState(false)
  useEffect(() => {
    const id = requestAnimationFrame(() => setMounted(true))
    return () => cancelAnimationFrame(id)
  }, [])
  const tone = e.status === 'over' ? 'over' : e.status === 'warning' ? 'warn' : 'good'
  const barColor = e.status === 'over' ? 'var(--over)' : categoryColor(e.category.color_slot)
  const budget = e.limit_minor + e.carried_minor
  const width = budget > 0 ? Math.min(100, (e.spent_minor * 100) / budget) : e.spent_minor > 0 ? 100 : 0

  const commit = () => {
    if (draft === null) return
    const v = parseAmount(draft)
    setDraft(null)
    if (v !== null && v >= 0 && v !== e.limit_minor) onChange(e, v, e.rollover, true)
  }

  return (
    <li className="bd-row">
      <div className="bd-row__top">
        <CategoryBadge colorSlot={e.category.color_slot} icon={e.category.icon} />
        <div className="bd-row__name">
          <div className="bd-row__title">{name}</div>
          <div className="bd-row__status">
            <span className={`bd-dot bd-dot--${tone}`} aria-hidden="true" />
            <span className={`bd-ink--${tone}`}>{b.statuses[e.status]}</span>
            <span className="num">
              · <Money minor={e.spent_minor} currency="GEL" size="inherit" /> {b.spent}
            </span>
          </div>
        </div>
        <button
          type="button"
          className="bd-roll"
          aria-pressed={e.rollover}
          aria-label={e.rollover ? b.rolloverOn(name) : b.rolloverOff(name)}
          title={e.rollover ? b.rolloverOn(name) : b.rolloverOff(name)}
          disabled={locked}
          onClick={() => onChange(e, e.limit_minor, !e.rollover, true)}
        >
          <Icon name="repeat" size={12} strokeWidth={2} />
          <span className="bd-roll__label">{b.rollover}</span>
          {e.carried_minor > 0 && <Money minor={e.carried_minor} currency="GEL" signed size="inherit" />}
        </button>
        <div className="bd-step" role="group" aria-label={`${name} · ${b.limit}`}>
          <button type="button" className="bd-step__btn" aria-label={b.dec(name)} disabled={locked || e.limit_minor <= 0} onClick={() => onChange(e, e.limit_minor - STEP, e.rollover)}>
            −
          </button>
          <input
            className="bd-step__val num"
            inputMode="decimal"
            aria-label={b.limitInput(name)}
            disabled={locked}
            value={draft ?? formatMoney(e.limit_minor, 'GEL', locale)}
            onFocus={(ev) => {
              setDraft(minorToDecimal(e.limit_minor, locale))
              requestAnimationFrame(() => ev.target.select())
            }}
            onChange={(ev) => setDraft(ev.target.value.replace(/[^0-9.,\s]/g, ''))}
            onBlur={commit}
            onKeyDown={(ev) => {
              if (ev.key === 'Enter') (ev.target as HTMLInputElement).blur()
              if (ev.key === 'Escape') {
                setDraft(null)
                ;(ev.target as HTMLInputElement).blur()
              }
              if (ev.key === 'ArrowUp' || ev.key === 'ArrowDown') {
                ev.preventDefault()
                setDraft(null)
                onChange(e, e.limit_minor + (ev.key === 'ArrowUp' ? STEP : -STEP), e.rollover)
              }
            }}
          />
          <button type="button" className="bd-step__btn" aria-label={b.inc(name)} disabled={locked} onClick={() => onChange(e, e.limit_minor + STEP, e.rollover)}>
            +
          </button>
        </div>
        <div className="bd-row__avail">
          <Money minor={e.available_minor} currency="GEL" tone={e.available_minor < 0 ? 'over' : undefined} />
          <div className="bd-row__avail-l">{b.avail}</div>
        </div>
      </div>
      <div className="bd-row__bar">
        <div className="bd-track">
          <div className="bd-fill bar-anim" style={{ width: `${mounted ? width : 0}%`, background: barColor }} />
        </div>
        <span className="num bd-row__pct">{budget > 0 || e.spent_minor > 0 ? `${e.pct}%` : '—'}</span>
      </div>
    </li>
  )
}
