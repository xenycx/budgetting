// Ledger API client + types (docs/api/ledger.md). Money is integer minor units.
import { del, get, patch, post, put } from './client'
import type { Currency } from '../design/money'

export type { Currency }
export type Scope = 'personal' | 'household'
export type ScopeFilter = 'all' | Scope
export type TxKind = 'expense' | 'income'
export type TxSource = 'manual' | 'agent' | 'income_rule' | 'sms'
export type CategorySlug = 'groceries' | 'utilities' | 'transport' | 'dining' | 'tickets' | 'health' | (string & {})
/** Envelope / budget status: warning ≥ 85 %, over > 100 %. */
export type BudgetStatus = 'ok' | 'warning' | 'over'

export interface Category {
  id: string
  slug: CategorySlug
  color_slot: number
  icon: string
  name_ka: string
  name_en: string
}

export interface Transaction {
  id: string
  user_id: string
  scope: Scope
  kind: TxKind
  amount_minor: number
  currency: Currency
  fx_rate_micros: number
  amount_gel_minor: number
  category_id: string | null
  category: Category | null
  merchant: string
  note: string
  occurred_at: string
  source: TxSource
  bill_id: string | null
  deleted_at: string | null
  created_at: string
  updated_at: string
}

export interface TransactionInput {
  kind: TxKind
  amount_minor?: number
  /** Decimal string convenience ("12,50"); amount_minor wins if both are sent. */
  amount?: string
  currency?: Currency
  category_id?: string
  category?: string
  merchant?: string
  note?: string
  /** RFC 3339 or YYYY-MM-DD. */
  occurred_at?: string
  scope?: Scope
  bill_id?: string | null
}

export interface TransactionQuery {
  month?: string
  from?: string
  to?: string
  scope?: ScopeFilter
  category?: string
  kind?: TxKind
  q?: string
  limit?: number
  cursor?: string
}

export interface Page<T> {
  items: T[]
  next_cursor: string | null
}

export function qs(params: object): string {
  const p = new URLSearchParams()
  for (const [k, v] of Object.entries(params)) {
    if (v !== undefined && v !== null && v !== '') p.set(k, String(v))
  }
  const s = p.toString()
  return s ? '?' + s : ''
}

export const listCategories = () => get<{ items: Category[] }>('/api/categories').then((r) => r.items)

export const listTransactions = (q: TransactionQuery = {}) => get<Page<Transaction>>('/api/transactions' + qs(q))
export const getTransaction = (id: string) => get<Transaction>(`/api/transactions/${id}`)
export const createTransaction = (body: TransactionInput) => post<Transaction>('/api/transactions', body)
export const updateTransaction = (id: string, body: Partial<TransactionInput>) => patch<Transaction>(`/api/transactions/${id}`, body)
/** Soft delete; returns the row with deleted_at set (show the 5 s Undo toast). */
export const deleteTransaction = (id: string) => del<Transaction>(`/api/transactions/${id}`)
export const restoreTransaction = (id: string) => post<Transaction>(`/api/transactions/${id}/restore`)

// ── Bills ────────────────────────────────────────────────────────────────
export interface Bill {
  id: string
  name: string
  amount_minor: number
  currency: Currency
  due_day: number
  autopay: boolean
  category_id: string | null
  category: Category | null
  scope: Scope
  user_id: string
  active: boolean
  next_due: string
  created_at: string
}

export interface BillInput {
  name: string
  amount_minor?: number
  amount?: string
  currency?: Currency
  due_day: number
  autopay?: boolean
  category_id?: string | null
  category?: string
  scope?: Scope
  active?: boolean
}

export const listBills = (q: { scope?: ScopeFilter; active?: boolean } = {}) => get<{ items: Bill[] }>('/api/bills' + qs(q)).then((r) => r.items)
export const getBill = (id: string) => get<Bill>(`/api/bills/${id}`)
export const createBill = (body: BillInput) => post<Bill>('/api/bills', body)
export const updateBill = (id: string, body: Partial<BillInput>) => patch<Bill>(`/api/bills/${id}`, body)
export const deleteBill = (id: string) => del<void>(`/api/bills/${id}`)

// ── Envelopes ────────────────────────────────────────────────────────────
export interface Envelope {
  category_id: string
  category: Category
  limit_minor: number
  rollover: boolean
  carried_minor: number
  spent_minor: number
  available_minor: number
  pct: number
  status: BudgetStatus
  closed: boolean
}

export interface EnvelopeTotals {
  limit_minor: number
  carried_minor: number
  spent_minor: number
  available_minor: number
  pct: number
  status: BudgetStatus
}

export interface EnvelopesResponse {
  period: string
  scope: ScopeFilter
  currency: 'GEL'
  defaulted: boolean
  closed: boolean
  items: Envelope[]
  totals: EnvelopeTotals
}

export interface EnvelopeInput {
  category_id: string
  limit_minor: number
  rollover: boolean
}

export const getEnvelopes = (q: { period?: string; scope?: ScopeFilter } = {}) => get<EnvelopesResponse>('/api/envelopes' + qs(q))
export const putEnvelopes = (items: EnvelopeInput[], q: { period?: string; scope?: ScopeFilter } = {}) =>
  put<EnvelopesResponse>('/api/envelopes' + qs(q), { items })

// ── Safe-to-Spend ────────────────────────────────────────────────────────
export interface ExpectedIncome {
  occurrence_id: string
  rule_id: string
  source: string
  due_date: string
  amount_minor: number
  currency: Currency
  /** Present in /api/dashboard (converted to the response currency). */
  display_amount_minor?: number
  scope: Scope
  counted: false
}

export interface SafeToSpendBill {
  bill_id: string
  name: string
  due_date: string
  amount_minor: number
  currency: Currency
  amount_gel_minor: number
  autopay: boolean
}

export interface SafeToSpend {
  safe_minor: number
  funds_minor: number
  bills_minor: number
  per_day_minor: number
  days_to_payday: number
  next_payday: string
  payday_known: boolean
  expected_income: ExpectedIncome[]
}

export interface SafeToSpendResponse extends SafeToSpend {
  bills: SafeToSpendBill[]
  as_of: string
}

export const getSafeToSpend = (q: { scope?: ScopeFilter } = {}) => get<SafeToSpendResponse>('/api/safe-to-spend' + qs(q))

/** Localised category name. */
export function categoryName(c: Pick<Category, 'name_ka' | 'name_en'>, locale: 'ka' | 'en'): string {
  return locale === 'ka' ? c.name_ka : c.name_en
}

// ── Budget suggestion (admin; first-run guide) ────────────────────────────
export interface BudgetSuggestion {
  /** "ai": proposed by the model; "rules": built-in split (see `reason`); "facts": income and bills only. */
  source: 'ai' | 'rules' | 'facts'
  reason?: string
  currency: 'GEL'
  /** Monthly income and bills in GEL minor units. */
  income_minor: number
  bills_minor: number
  items: { category_id: string; slug: string; limit_minor: number }[]
  note: string
}
/** Proposes a monthly limit per category from income, bills and past spending. Saves nothing. */
export const suggestBudgets = (locale: 'ka' | 'en') => post<BudgetSuggestion>('/api/budgets/suggest' + qs({ locale }))
/** Monthly income and bills only (no AI call), for "left over" next to saved budgets. */
export const budgetFacts = () => post<BudgetSuggestion>('/api/budgets/suggest' + qs({ facts: 1 }))
