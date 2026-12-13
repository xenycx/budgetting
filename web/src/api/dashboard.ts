// Dashboard API (docs/api/dashboard.md). Every *_minor without its own currency is in `currency`.
import { get } from './client'
import { qs, type BudgetStatus, type CategorySlug, type Currency, type SafeToSpend, type ScopeFilter, type Transaction } from './ledger'

export interface BudgetCategory {
  category_id: string
  slug: CategorySlug
  color_slot: number
  icon: string
  name_ka: string
  name_en: string
  limit_minor: number
  carried_minor: number
  spent_minor: number
  available_minor: number
  pct: number
  status: BudgetStatus
  rollover: boolean
}

export interface BudgetSummary {
  limit_minor: number
  carried_minor: number
  spent_minor: number
  remaining_minor: number
  pct: number
  status: BudgetStatus
  days_left: number
  categories: BudgetCategory[]
}

export interface HeroDay {
  date: string
  spent_minor: number
  cumulative_minor: number
}

export interface HeroPacePoint {
  date: string
  budget_cumulative_minor: number
}

export interface HeroForecastPoint {
  date: string
  cumulative_minor: number
}

/** Data for HeroChart (both metrics). `days` is empty for future months; `forecast` empty for past/future. */
export interface DashboardHero {
  days_in_month: number
  days_elapsed: number
  days: HeroDay[]
  even_daily_minor: number
  pace: HeroPacePoint[]
  forecast_month_end_minor: number
  forecast: HeroForecastPoint[]
}

export interface RecentTransaction extends Transaction {
  display_amount_minor: number
}

export type UpcomingKind = 'bill' | 'event' | 'income'

export interface UpcomingItem {
  date: string
  kind: UpcomingKind
  title: string
  counted: boolean
  paid?: boolean
  amount_minor?: number
  currency?: Currency
  display_amount_minor?: number
  autopay?: boolean
  category_slug?: CategorySlug
  transaction_id?: string
  bill_id?: string
  occurrence_id?: string
  event_id?: string
  starts_at?: string
  ends_at?: string
  location?: string
}

export interface DashboardSafeToSpend extends SafeToSpend {}

export interface Dashboard {
  month: string
  scope: ScopeFilter
  currency: Currency
  rate_micros: number
  rate_date: string
  today: string
  safe_to_spend: DashboardSafeToSpend
  budget: BudgetSummary
  hero: DashboardHero
  recent: RecentTransaction[]
  upcoming: UpcomingItem[]
}

export interface DashboardQuery {
  month?: string
  scope?: ScopeFilter
  cur?: Currency
}

export const getDashboard = (q: DashboardQuery = {}) => get<Dashboard>('/api/dashboard' + qs(q))
