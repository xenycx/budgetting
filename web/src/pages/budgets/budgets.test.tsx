// Budgets: envelope stepper debounces into one PUT; whole page renders against a mocked API in en + ka.
import { act, cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { afterEach, beforeAll, beforeEach, describe, expect, it, vi } from 'vitest'
import { MemoryRouter } from 'react-router-dom'
import { SessionProvider } from '../../app/session'
import { tbilisiToday } from '../../api/income'
import type { EnvelopesResponse } from '../../api/ledger'
import { ToastHost } from '../../design'
import { I18nProvider } from '../../i18n'
import BudgetsPage from '.'
import { EnvelopesCard } from './Envelopes'

const period = tbilisiToday().slice(0, 7)
const cat = (slug: string, slot: number, en: string, ka: string) => ({ id: `c-${slug}`, slug, color_slot: slot, name_en: en, name_ka: ka })
const envelopes = (): EnvelopesResponse =>
  ({
    period,
    scope: 'household',
    currency: 'GEL',
    defaulted: false,
    closed: false,
    items: [
      { category_id: 'c-groceries', category: cat('groceries', 1, 'Groceries', 'სურსათი'), limit_minor: 45000, rollover: true, carried_minor: 0, spent_minor: 17730, available_minor: 27270, pct: 39, status: 'ok', closed: false },
      { category_id: 'c-transport', category: cat('transport', 3, 'Transport', 'ტრანსპორტი'), limit_minor: 20000, rollover: false, carried_minor: 0, spent_minor: 21000, available_minor: -1000, pct: 105, status: 'over', closed: false },
    ],
    totals: { limit_minor: 65000, carried_minor: 0, spent_minor: 38730, available_minor: 26270, pct: 60, status: 'ok' },
  }) as unknown as EnvelopesResponse

const calls: { method: string; url: string; body?: unknown }[] = []

beforeAll(() => {
  if (!window.matchMedia)
    window.matchMedia = ((q: string) => ({ matches: false, media: q, onchange: null, addEventListener() {}, removeEventListener() {}, addListener() {}, removeListener() {}, dispatchEvent: () => false })) as unknown as typeof window.matchMedia
  vi.spyOn(Element.prototype, 'getBoundingClientRect').mockReturnValue({ x: 0, y: 0, left: 0, top: 0, right: 600, bottom: 200, width: 600, height: 200, toJSON: () => ({}) } as DOMRect)
  vi.stubGlobal('fetch', async (input: RequestInfo, init?: RequestInit) => {
    const url = String(input)
    const method = init?.method ?? 'GET'
    calls.push({ method, url, body: typeof init?.body === 'string' ? JSON.parse(init.body) : undefined })
    const j = (b: unknown, status = 200) => new Response(JSON.stringify(b), { status, headers: { 'Content-Type': 'application/json' } })
    if (url.includes('/api/setup/status')) return j({ needs_setup: false, household_configured: true, fake_google: true, google: {}, ai: {} })
    if (url.includes('/api/me')) return j({ id: 'u1', email: 'nino@example.com', name: 'Nino', role: 'ADMIN', locale: 'en', avatar_url: '' })
    if (url.includes('/api/preferences')) return j({ theme: 'obsidian', chart: { metric: 'daily', type: 'area' }, widgets: { hero: true, budget: true, recent: true, upcoming: true }, locale: 'en', display_currency: 'GEL', updated_at: '' })
    if (url.includes('/api/envelopes')) {
      const e = envelopes()
      if (method === 'PUT') {
        const items = (calls[calls.length - 1].body as { items: { category_id: string; limit_minor: number }[] }).items
        for (const it of items) {
          const row = e.items.find((x) => x.category_id === it.category_id)!
          row.limit_minor = it.limit_minor
        }
      }
      return j(e)
    }
    if (url.includes('/api/reports/pace'))
      return j({ period, days_in_month: 31, today: `${period}-13`, budget_minor: 65000, spent_minor: 38730, days: [], budget_pace: [], forecast: { method: 'run_rate', month_end_minor: 0, points: [] }, status: 'on_pace', scope: 'household', currency: 'GEL', fx_rate_micros: 1000000 })
    if (url.includes('/api/reports/budget-vs-actual'))
      return j({ period, items: [], totals: { limit_minor: 65000, carried_minor: 0, spent_minor: 38730, available_minor: 26270, pct: 60, status: 'ok' }, scope: 'household', currency: 'GEL', fx_rate_micros: 1000000 })
    if (url.includes('/api/reports/categories-by-month'))
      return j({ scope: 'household', currency: 'GEL', fx_rate_micros: 1000000, months: [period], categories: [{ category_id: 'c1', slug: 'groceries', color_slot: 1, name_ka: 'სურსათი', name_en: 'Groceries', months: [{ month: period, spent_minor: 38730 }], total_minor: 38730 }], totals: [{ month: period, spent_minor: 38730 }] })
    if (url.includes('/api/reports/cashflow')) return j({ period, months: [{ period, income_minor: 450000, spending_minor: 38730, net_minor: 411270, is_past: false, is_current: true }], scope: 'household', currency: 'GEL', fx_rate_micros: 1000000 })
    if (url.includes('/api/safe-to-spend')) return j({ safe_minor: 1, funds_minor: 1, bills_minor: 0, per_day_minor: 0, days_to_payday: 3, next_payday: `${period}-25`, payday_known: true, expected_income: [], bills: [], as_of: '' })
    if (url.includes('/api/goals')) return j({ items: [] })
    return j({ error: { code: 'not_found', message: 'nf' } }, 404)
  })
})
beforeEach(() => {
  calls.length = 0
})
afterEach(cleanup)

describe('EnvelopesCard', () => {
  it('batches stepper clicks into one PUT with the new limit', async () => {
    const saved = vi.fn()
    render(
      <I18nProvider initial="en">
        <EnvelopesCard data={envelopes()} period={period} scope="household" onSaved={saved} />
        <ToastHost />
      </I18nProvider>,
    )
    const up = screen.getByRole('button', { name: 'Raise Groceries limit by 10 ₾' })
    fireEvent.click(up)
    fireEvent.click(up)
    await waitFor(() => expect(calls.filter((c) => c.method === 'PUT').length).toBe(1), { timeout: 2000 })
    const put = calls.find((c) => c.method === 'PUT')!
    expect(put.url).toContain(`period=${period}`)
    expect(put.url).toContain('scope=household')
    expect(put.body).toEqual({ items: [{ category_id: 'c-groceries', limit_minor: 47000, rollover: true }] })
    await waitFor(() => expect(saved).toHaveBeenCalled())
  })
})

describe('BudgetsPage', () => {
  it.each(['en', 'ka'] as const)('renders tiles, envelopes and goals (%s)', async (locale) => {
    render(
      <I18nProvider initial={locale}>
        <MemoryRouter initialEntries={['/budgets']}>
          <SessionProvider>
            <BudgetsPage />
          </SessionProvider>
        </MemoryRouter>
      </I18nProvider>,
    )
    expect((await screen.findAllByText(locale === 'en' ? 'Groceries' : 'სურსათი', { selector: '.bd-row__title' })).length).toBe(1)
    await act(async () => undefined)
    expect(calls.some((c) => c.url.includes('/api/reports/pace') && c.url.includes('cur=GEL'))).toBe(true)
    expect(calls.some((c) => c.url.includes('/api/envelopes') && c.url.includes('scope=household'))).toBe(true)
  })
})
