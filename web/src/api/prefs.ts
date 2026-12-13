// Preferences API (docs/api/setup-auth.md › Preferences).
import { get, post, put } from './client'
import type { Currency } from '../design/money'

export type ThemeId = 'obsidian' | 'dusk' | 'wine' | 'sea' | 'moss' | 'honey' | 'plum' | 'river' | 'snow' | 'contrast'
export type ChartMetric = 'daily' | 'pace'
export type ChartType = 'area' | 'line' | 'bars'
export type WidgetId = 'hero' | 'budget' | 'recent' | 'upcoming'

export interface PreferencesDoc {
  theme: ThemeId
  chart: { metric: ChartMetric; type: ChartType }
  widgets: Record<WidgetId, boolean>
  locale: 'ka' | 'en'
  display_currency: Currency
}

export interface Preferences extends PreferencesDoc {
  /** Read-only: the first-run guide was finished or skipped. Set with setOnboarding. */
  onboarding_done?: boolean
  updated_at: string
}

export const DEFAULT_PREFERENCES: PreferencesDoc = {
  theme: 'obsidian',
  chart: { metric: 'daily', type: 'area' },
  widgets: { hero: true, budget: true, recent: true, upcoming: true },
  locale: 'ka',
  display_currency: 'GEL',
}

export const getPreferences = () => get<Preferences>('/api/preferences')

/** PUT takes the full document; unknown keys (incl. updated_at) are rejected with 422. */
export function putPreferences(doc: PreferencesDoc) {
  const body: PreferencesDoc = {
    theme: doc.theme,
    chart: { metric: doc.chart.metric, type: doc.chart.type },
    widgets: { hero: doc.widgets.hero, budget: doc.widgets.budget, recent: doc.widgets.recent, upcoming: doc.widgets.upcoming },
    locale: doc.locale,
    display_currency: doc.display_currency,
  }
  return put<Preferences>('/api/preferences', body)
}

/** Marks the first-run guide finished/skipped (true) or starts it again (false). */
export const setOnboarding = (done: boolean) => post<Preferences>('/api/preferences/onboarding', { done })
