// Income engine API (docs/api/income.md). Owner: A10. Money is integer minor units.
import { get, patch, post, del } from './client'
import { qs, type Currency, type Scope, type ScopeFilter, type Transaction } from './ledger'

export type Cadence = 'monthly' | 'biweekly'
export type OccurrenceStatus = 'expected' | 'confirmed' | 'skipped'

export interface IncomeRule {
  id: string
  user_id: string
  scope: Scope
  source: string
  amount_minor: number
  currency: Currency
  cadence: Cadence
  anchor_day: number | null
  anchor_date: string | null
  starts_on: string
  auto_confirm: boolean
  active: boolean
  next_due_date: string | null
  created_at: string
}

export interface IncomeRuleInput {
  source?: string
  amount_minor?: number
  currency?: Currency
  cadence?: Cadence
  anchor_day?: number
  anchor_date?: string
  auto_confirm?: boolean
  scope?: Scope
  starts_on?: string
  active?: boolean
}

export interface Occurrence {
  id: string
  rule_id: string
  source: string
  scope: Scope
  user_id: string
  due_date: string
  amount_minor: number
  currency: Currency
  status: OccurrenceStatus
  transaction_id: string | null
  confirmed_at: string | null
  auto_confirm: boolean
}

export interface OccurrenceResult {
  occurrence: Occurrence
  transaction: Transaction | null
}

export interface ConfirmInput {
  amount_minor?: number
  occurred_at?: string
  note?: string
}

export interface AdHocIncomeInput {
  amount_minor: number
  currency?: Currency
  source: string
  occurred_at?: string
  scope?: Scope
  note?: string
}

export interface IncomeSummary {
  month: string
  currency: 'GEL'
  confirmed_minor: number
  expected_minor: number
  next_payday: string | null
  by_source: { source: string; confirmed_minor: number; expected_minor: number }[]
}

// ── Rules ────────────────────────────────────────────────────────────────
export const listRules = (q: { scope?: ScopeFilter; include_inactive?: boolean } = {}) =>
  get<{ items: IncomeRule[] }>('/api/income/rules' + qs(q)).then((r) => r.items)
export const createRule = (body: IncomeRuleInput) => post<IncomeRule>('/api/income/rules', body)
export const updateRule = (id: string, body: IncomeRuleInput) => patch<IncomeRule>(`/api/income/rules/${id}`, body)
/** Deactivates (history kept) and drops future expected occurrences. */
export const deactivateRule = (id: string) => del<void>(`/api/income/rules/${id}`)

// ── Occurrences ──────────────────────────────────────────────────────────
export const listOccurrences = (q: { from?: string; to?: string; status?: OccurrenceStatus; scope?: ScopeFilter } = {}) =>
  get<{ items: Occurrence[] }>('/api/income/occurrences' + qs(q)).then((r) => r.items)
export const confirmOccurrence = (id: string, body: ConfirmInput = {}) => post<OccurrenceResult>(`/api/income/occurrences/${id}/confirm`, body)
/** Undo behind the 5 s toast (also un-skips). */
export const unconfirmOccurrence = (id: string) => post<OccurrenceResult>(`/api/income/occurrences/${id}/unconfirm`)
export const skipOccurrence = (id: string) => post<OccurrenceResult>(`/api/income/occurrences/${id}/skip`)

// ── Dynamic income ───────────────────────────────────────────────────────
/** Undo with ledger deleteTransaction / restoreTransaction. */
export const logIncome = (body: AdHocIncomeInput) => post<Transaction>('/api/income', body)
export const listIncome = (q: { month?: string; scope?: ScopeFilter; limit?: number } = {}) =>
  get<{ items: Transaction[] }>('/api/income' + qs(q)).then((r) => r.items)
export const getIncomeSummary = (q: { month?: string; scope?: ScopeFilter } = {}) => get<IncomeSummary>('/api/income/summary' + qs(q))

// ── Helpers ──────────────────────────────────────────────────────────────

/** Today's calendar date in Asia/Tbilisi (business dates are Tbilisi dates), YYYY-MM-DD. */
export function tbilisiToday(now: Date = new Date()): string {
  return new Intl.DateTimeFormat('en-CA', { timeZone: 'Asia/Tbilisi', year: 'numeric', month: '2-digit', day: '2-digit' }).format(now)
}

/** Half-even integer division for BigInt (b > 0). */
function divHalfEven(a: bigint, b: bigint): bigint {
  const neg = a < 0n
  const n = neg ? -a : a
  let q = n / b
  const r = n % b
  const twice = r * 2n
  if (twice > b || (twice === b && q % 2n === 1n)) q += 1n
  return neg ? -q : q
}

/** minor × rate_micros / 10⁶, half-even (foreign → GEL). BigInt: the product can exceed 2^53. */
export function toGelMinor(minor: number, rateMicros: number): number {
  return Number(divHalfEven(BigInt(minor) * BigInt(rateMicros), 1_000_000n))
}

/** GEL minor → another currency at rate_micros (GEL per unit × 10⁶), half-even. */
export function fromGelMinor(gelMinor: number, rateMicros: number): number {
  if (rateMicros <= 0) return gelMinor
  return Number(divHalfEven(BigInt(gelMinor) * 1_000_000n, BigInt(rateMicros)))
}
