// FX rates + reports API (docs/api/fx-reports.md). Rates are integer micros (GEL per 1 unit × 10⁶).
import { get } from './client'
import { qs, type BudgetStatus, type CategorySlug, type Currency, type ScopeFilter } from './ledger'

export interface FxRate {
  code: string
  rate_micros: number
}

export interface FxRates {
  date: string
  requested_date: string
  source: string
  rates: FxRate[]
}

export const getFxRates = (q: { date?: string; all?: boolean } = {}) =>
  get<FxRates>('/api/fx/rates' + qs({ date: q.date, all: q.all ? 1 : undefined }))

/** "2.5876" from 2 587 600 micros (4 decimals, as NBG publishes). Integer arithmetic. */
export function formatRate(micros: number, decimals = 4): string {
  const s = String(Math.abs(Math.trunc(micros))).padStart(7, '0')
  const whole = s.slice(0, -6).replace(/^0+(?=\d)/, '')
  return (micros < 0 ? '−' : '') + whole + '.' + s.slice(s.length - 6, s.length - 6 + Math.min(6, Math.max(1, decimals)))
}

// ── Reports ──────────────────────────────────────────────────────────────
export interface ReportQuery {
  period?: string
  scope?: ScopeFilter
  cur?: Currency
}

interface ReportMeta {
  scope: ScopeFilter
  currency: Currency
  fx_rate_micros: number
}

export interface PaceDay {
  date: string
  spent_minor: number
  cumulative_minor: number
}

export interface PacePoint {
  date: string
  cumulative_minor: number
}

export type PaceStatus = 'on_pace' | 'over' | 'under'

/** GET /api/reports/pace — note `budget_pace[].cumulative_minor` and `forecast` object|null (unlike dashboard.hero). */
export interface PaceReport extends ReportMeta {
  period: string
  days_in_month: number
  today: string | null
  budget_minor: number
  spent_minor: number
  days: PaceDay[]
  budget_pace: PacePoint[]
  forecast: { method: 'run_rate'; month_end_minor: number; points: PacePoint[] } | null
  status: PaceStatus
}

export interface BudgetVsActualItem {
  category_id: string
  slug: CategorySlug
  color_slot: number
  name_ka: string
  name_en: string
  limit_minor: number
  carried_minor: number
  spent_minor: number
  available_minor: number
  pct: number | null
  status: BudgetStatus
}

export interface BudgetVsActualReport extends ReportMeta {
  period: string
  items: BudgetVsActualItem[]
  totals: Omit<BudgetVsActualItem, 'category_id' | 'slug' | 'color_slot' | 'name_ka' | 'name_en'>
}

export interface CashflowMonth {
  period: string
  income_minor: number
  spending_minor: number
  net_minor: number
  is_past: boolean
  is_current: boolean
}

export interface CashflowReport extends ReportMeta {
  period: string
  months: CashflowMonth[]
}

export const getPaceReport = (q: ReportQuery = {}) => get<PaceReport>('/api/reports/pace' + qs(q))
export const getBudgetVsActual = (q: ReportQuery = {}) => get<BudgetVsActualReport>('/api/reports/budget-vs-actual' + qs(q))
export const getCashflow = (q: ReportQuery & { months?: number } = {}) => get<CashflowReport>('/api/reports/cashflow' + qs(q))

// ── Insights reports (docs/api/fx-reports.md) ─────────────────────────────
/** Category label in report rows. `category_id` null + slug "other" = uncategorised (color_slot 0). */
export interface ReportCategory {
  category_id: string | null
  slug: string
  color_slot: number
  name_ka: string
  name_en: string
}

export interface MonthAmount {
  month: string
  spent_minor: number
}

export interface CategoriesByMonthReport extends ReportMeta {
  months: string[]
  categories: (ReportCategory & { months: MonthAmount[]; total_minor: number })[]
  totals: MonthAmount[]
}

export interface TopMerchant {
  merchant: string
  count: number
  spent_minor: number
  category_slug: string
  share_pct: number
}

export interface TopMerchantsReport extends ReportMeta {
  period: string
  items: TopMerchant[]
  total_minor: number
}

export interface CompareRow {
  current_minor: number
  previous_minor: number
  /** null when the previous window had no spending. */
  delta_pct: number | null
}

export interface CompareReport extends ReportMeta {
  period: string
  previous: string
  /** Current month: compares the first `days` days of both months. */
  to_date: boolean
  days: number
  total: CompareRow
  categories: (ReportCategory & CompareRow)[]
}

export interface GoalsHistoryReport {
  currency: Currency
  fx_rate_micros: number
  months: string[]
  goals: { id: string; name: string; color_slot: number; target_minor: number; points: { month: string; saved_minor: number }[] }[]
}

export interface MemberSpending {
  user_id: string
  name: string
  email: string
  avatar_url: string
  spent_minor: number
  count: number
  share_pct: number
}

export interface MembersReport {
  currency: Currency
  fx_rate_micros: number
  period: string
  total_minor: number
  items: MemberSpending[]
}

export const getCategoriesByMonth = (q: { months?: number; end?: string; scope?: ReportQuery['scope']; cur?: Currency } = {}) =>
  get<CategoriesByMonthReport>('/api/reports/categories-by-month' + qs(q))
export const getTopMerchants = (q: ReportQuery & { limit?: number } = {}) => get<TopMerchantsReport>('/api/reports/top-merchants' + qs(q))
export const getCompare = (q: ReportQuery = {}) => get<CompareReport>('/api/reports/compare' + qs(q))
export const getGoalsHistory = (q: { months?: number; cur?: Currency } = {}) => get<GoalsHistoryReport>('/api/reports/goals-history' + qs(q))
export const getMembersReport = (q: { period?: string; cur?: Currency } = {}) => get<MembersReport>('/api/reports/members' + qs(q))
