// Pure dashboard logic (data mapping, entry payload, month navigation) — unit-tested.
import type { BudgetCategory, Dashboard, RecentTransaction, UpcomingItem } from '../../api/dashboard'
import type { Currency, Scope, ScopeFilter, TransactionInput, TxKind } from '../../api/ledger'
import { addMonths, parseYMD, relativeDay, timeOf } from '../../design/dates'
import { formatMoney, parseAmount } from '../../design/money'
import { statusTone, type Tone } from '../../design/palette'
import type { Dict } from '../../i18n'

type Locale = 'ka' | 'en'

// ── month / scope ────────────────────────────────────────────────────────
export const SCOPES: readonly ScopeFilter[] = ['all', 'personal', 'household']
const MONTH_RE = /^\d{4}-(0[1-9]|1[0-2])$/

export function isMonth(v: string | null | undefined): v is string {
  return !!v && MONTH_RE.test(v)
}

export function isScope(v: string | null | undefined): v is ScopeFilter {
  return !!v && (SCOPES as readonly string[]).includes(v)
}

/** Month navigation bounds: back 24 months, forward up to the current month. */
export function monthNav(month: string, current: string): { prev: string | null; next: string | null; isCurrent: boolean } {
  const min = addMonths(current, -24)
  return {
    prev: month > min ? addMonths(month, -1) : null,
    next: month < current ? addMonths(month, 1) : null,
    isCurrent: month === current,
  }
}

/** Current Tbilisi month (YYYY-MM) from the browser clock — only a fallback before the API answers. */
export function tbilisiMonth(now = new Date()): string {
  const f = new Intl.DateTimeFormat('en-CA', { timeZone: 'Asia/Tbilisi', year: 'numeric', month: '2-digit', day: '2-digit' })
  return f.format(now).slice(0, 7)
}

export function tbilisiToday(now = new Date()): string {
  return new Intl.DateTimeFormat('en-CA', { timeZone: 'Asia/Tbilisi', year: 'numeric', month: '2-digit', day: '2-digit' }).format(now)
}

// ── Safe-to-Spend ────────────────────────────────────────────────────────
export interface SafeView {
  /** Width % of the green (safe) and amber (bills) parts of the funds bar. */
  safePct: number
  billPct: number
  tone: Tone
}

export function safeView(d: Dashboard['safe_to_spend']): SafeView {
  const funds = Math.max(0, d.funds_minor)
  if (funds === 0) return { safePct: 0, billPct: d.bills_minor > 0 ? 100 : 0, tone: d.safe_minor < 0 ? 'over' : 'good' }
  const billPct = Math.min(100, (Math.max(0, d.bills_minor) / funds) * 100)
  const safePct = Math.max(0, Math.min(100 - billPct, (Math.max(0, d.safe_minor) / funds) * 100 - 1))
  return { safePct, billPct, tone: d.safe_minor < 0 ? 'over' : 'good' }
}

// ── Budget card ──────────────────────────────────────────────────────────
export interface CategoryView {
  slug: string
  name: string
  pct: number
  /** Bar width 0–100. */
  width: number
  tone: Tone
  colorSlot: number
}

/** The N categories closest to (or over) their limits, highest % first; categories without a budget and spend are skipped. */
export function topCategories(cats: BudgetCategory[], locale: Locale, n = 4): CategoryView[] {
  return cats
    .filter((c) => c.limit_minor + c.carried_minor > 0 || c.spent_minor > 0)
    .map((c) => ({
      slug: c.slug,
      name: locale === 'ka' ? c.name_ka : c.name_en,
      pct: c.pct,
      width: Math.min(100, Math.max(0, c.pct)),
      tone: statusTone(c.status),
      colorSlot: c.color_slot,
    }))
    .sort((a, b) => b.pct - a.pct)
    .slice(0, n)
}

// ── Recent transactions ──────────────────────────────────────────────────
export interface RecentView {
  id: string
  title: string
  sub: string
  /** Signed display amount ("−60.00 ₾" / "+300.00 $"). */
  amount: string
  /** Original amount when its currency differs from the display currency. */
  original: string | null
  income: boolean
  categorySlot: number | null
  categoryIcon: string | null
  personal: boolean
}

export function mapRecent(tx: RecentTransaction, ctx: { currency: Currency; locale: Locale; today: string; t: Dict }): RecentView {
  const income = tx.kind === 'income'
  const cat = tx.category ? (ctx.locale === 'ka' ? tx.category.name_ka : tx.category.name_en) : ctx.t.dashboard.incomeLabel
  const when = `${relativeDay(tx.occurred_at, ctx.today, ctx.t.shell)}, ${timeOf(tx.occurred_at)}`
  const parts = [cat, when]
  if (tx.scope === 'personal') parts.push(ctx.t.dashboard.ws.personal)
  const signed = income ? tx.display_amount_minor : -tx.display_amount_minor
  return {
    id: tx.id,
    title: tx.merchant?.trim() || tx.note?.trim() || cat,
    sub: parts.join(' · '),
    amount: formatMoney(signed, ctx.currency, ctx.locale, { signed: true }),
    original: tx.currency !== ctx.currency ? formatMoney(tx.amount_minor, tx.currency, ctx.locale) : null,
    income,
    categorySlot: tx.category?.color_slot ?? null,
    categoryIcon: tx.category?.icon ?? null,
    personal: tx.scope === 'personal',
  }
}

// ── Next 14 days ─────────────────────────────────────────────────────────
export interface UpcomingView {
  key: string
  day: number
  month: string
  kind: UpcomingItem['kind']
  title: string
  sub: string
  amount: string
  /** Visual treatment: bill counted in Safe-to-Spend = warn ink; paid / events / expected income = muted. */
  tone: 'warn' | 'muted'
  /** Greyed row (expected income is never counted). */
  dimmed: boolean
}

export function mapUpcoming(u: UpcomingItem, i: number, ctx: { currency: Currency; locale: Locale; t: Dict }): UpcomingView {
  const d = ctx.t.dashboard
  const { m, d: day } = parseYMD(u.date)
  const amt = u.display_amount_minor ?? u.amount_minor
  let sub = ''
  let amount = ''
  if (u.kind === 'bill') {
    sub = u.paid ? d.paid : u.autopay ? d.autopay : d.manual
    if (amt != null) amount = formatMoney(-amt, ctx.currency, ctx.locale)
  } else if (u.kind === 'income') {
    sub = d.notCounted
    if (amt != null) amount = formatMoney(amt, ctx.currency, ctx.locale, { signed: true })
  } else {
    const time = u.starts_at ? timeOf(u.starts_at) : ''
    sub = [time, u.paid ? d.paid : u.location].filter(Boolean).join(' · ')
    if (amt != null && u.paid) amount = formatMoney(-amt, ctx.currency, ctx.locale)
  }
  return {
    key: `${u.kind}-${u.bill_id ?? u.occurrence_id ?? u.event_id ?? ''}-${u.date}-${i}`,
    day,
    month: ctx.t.shell.monthsShort[m - 1],
    kind: u.kind,
    title: u.title,
    sub,
    amount,
    tone: u.kind === 'bill' && u.counted ? 'warn' : 'muted',
    dimmed: u.kind === 'income',
  }
}

// ── Add Entry ────────────────────────────────────────────────────────────
export interface EntryForm {
  kind: TxKind
  amount: string
  currency: Currency
  category: string
  merchant: string
  note: string
  date: string
  scope: Scope
}

export type EntryErrors = Partial<Record<'amount' | 'category' | 'date' | 'merchant' | 'note' | 'currency' | 'form', string>>

/** Validates the form and builds the POST /api/transactions body (integer minor units only). */
export function buildEntry(f: EntryForm, t: Dict): { body: TransactionInput | null; errors: EntryErrors } {
  const errors: EntryErrors = {}
  const minor = parseAmount(f.amount)
  if (minor == null || minor <= 0) errors.amount = t.dashboard.modal.amountError
  else if (minor > 1_000_000_000_000) errors.amount = t.dashboard.modal.amountTooBig
  if (f.kind === 'expense' && !f.category) errors.category = t.dashboard.modal.categoryError
  if (!/^\d{4}-\d{2}-\d{2}$/.test(f.date)) errors.date = t.dashboard.modal.dateError
  if (Object.keys(errors).length) return { body: null, errors }
  const body: TransactionInput = {
    kind: f.kind,
    amount_minor: minor!,
    currency: f.currency,
    occurred_at: f.date,
    scope: f.scope,
  }
  // Categories are expense-only; income never carries the (hidden) chip selection.
  if (f.kind === 'expense') body.category = f.category
  if (f.merchant.trim()) body.merchant = f.merchant.trim()
  if (f.note.trim()) body.note = f.note.trim()
  return { body, errors }
}

/** API validation fields → form fields. */
export function mapApiErrors(fields: Record<string, string> | undefined, message: string): EntryErrors {
  const out: EntryErrors = {}
  if (!fields) return { form: message }
  for (const [k, v] of Object.entries(fields)) {
    if (k === 'amount_minor' || k === 'amount') out.amount = v
    else if (k === 'category_id' || k === 'category') out.category = v
    else if (k === 'occurred_at') out.date = v
    else if (k === 'merchant' || k === 'note' || k === 'currency') out[k] = v
    else out.form = out.form ? `${out.form}; ${k}: ${v}` : `${k}: ${v}`
  }
  if (!Object.keys(out).length) out.form = message
  return out
}

/** Scope for a new entry from the workspace tab. */
export function scopeForTab(ws: ScopeFilter): Scope {
  return ws === 'personal' ? 'personal' : 'household'
}
