import { act, cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { afterEach, beforeAll, beforeEach, describe, expect, it, vi } from 'vitest'
import { MemoryRouter } from 'react-router-dom'
import { SessionProvider } from '../../app/session'
import { I18nProvider } from '../../i18n'
import { dashboardFixture } from './fixture'
import { tbilisiToday } from './model'
import DashboardPage from '.'

// ── mocked API ───────────────────────────────────────────────────────────
interface Call {
  method: string
  url: string
  body: unknown
}
let calls: Call[] = []
let prefs: Record<string, unknown>
let failCreate: { status: number; body: unknown } | null = null
let failDashboard = false

const defaultPrefs = () => ({ theme: 'obsidian', chart: { metric: 'daily', type: 'area' }, widgets: { hero: true, budget: true, recent: true, upcoming: true }, locale: 'en', display_currency: 'GEL', updated_at: '2026-12-13T10:00:00Z' })

beforeAll(() => {
  if (!window.matchMedia)
    window.matchMedia = ((q: string) => ({ matches: false, media: q, onchange: null, addEventListener() {}, removeEventListener() {}, addListener() {}, removeListener() {}, dispatchEvent: () => false })) as unknown as typeof window.matchMedia
  Element.prototype.getBoundingClientRect = function () {
    return { width: 600, height: 200, top: 0, left: 0, right: 600, bottom: 200, x: 0, y: 0, toJSON() {} } as DOMRect
  }
  vi.stubGlobal('ResizeObserver', class { observe() {} unobserve() {} disconnect() {} })
  vi.stubGlobal('fetch', async (input: RequestInfo, init?: RequestInit) => {
    const url = String(input)
    const method = init?.method ?? 'GET'
    const body = init?.body ? JSON.parse(String(init.body)) : undefined
    calls.push({ method, url, body })
    const j = (b: unknown, status = 200) => new Response(JSON.stringify(b), { status, headers: { 'Content-Type': 'application/json' } })
    if (url.includes('/api/setup/status')) return j({ needs_setup: false, household_configured: true, fake_google: true, google: {}, ai: {} })
    if (url.includes('/api/me')) return j({ id: 'u1', email: 'nino@example.com', name: 'Nino', role: 'MEMBER', locale: 'en', avatar_url: '' })
    if (url.includes('/api/preferences')) {
      if (method === 'PUT') prefs = { ...(body as object), updated_at: '2026-12-13T10:00:01Z' }
      return j(prefs)
    }
    if (url.includes('/api/fx/rates')) return j({ date: '2026-12-13', rates: [{ code: 'USD', rate_micros: 2_587_600 }, { code: 'EUR', rate_micros: 2_802_900 }] })
    if (url.includes('/api/dashboard')) {
      if (failDashboard) return j({ error: { code: 'internal', message: 'database unavailable' } }, 500)
      const d = dashboardFixture()
      const created = calls.filter((c) => c.method === 'POST' && c.url.endsWith('/api/transactions')).length
      const deleted = calls.filter((c) => c.method === 'DELETE').length
      if (created > deleted) d.safe_to_spend.safe_minor -= 1250
      return j(d)
    }
    if (url.endsWith('/api/transactions') && method === 'POST') {
      if (failCreate) return j(failCreate.body, failCreate.status)
      const b = body as { amount_minor: number; currency: string; kind: string }
      return j({ ...dashboardFixture().recent[0], id: 'tx-new', kind: b.kind, amount_minor: b.amount_minor, currency: b.currency, merchant: '' }, 201)
    }
    if (url.includes('/api/transactions/tx-new') && method === 'DELETE') return j({ ...dashboardFixture().recent[0], id: 'tx-new', deleted_at: '2026-12-13T12:00:05Z' })
    return j({ error: { code: 'not_found', message: 'not found' } }, 404)
  })
})

beforeEach(() => {
  calls = []
  prefs = defaultPrefs()
  failCreate = null
  failDashboard = false
})
afterEach(cleanup)

function renderPage(path = '/') {
  return render(
    <I18nProvider initial="en">
      <MemoryRouter initialEntries={[path]}>
        <SessionProvider>
          <DashboardPage />
        </SessionProvider>
      </MemoryRouter>
    </I18nProvider>,
  )
}

const dashCalls = () => calls.filter((c) => c.url.includes('/api/dashboard'))

describe('DashboardPage', () => {
  it('loads /api/dashboard and renders every card', async () => {
    renderPage()
    expect(await screen.findByRole('heading', { name: 'Safe to spend' })).toBeTruthy()
    expect(screen.getByRole('heading', { name: /Monthly budget/ })).toBeTruthy()
    expect(screen.getByRole('heading', { name: 'Recent transactions' })).toBeTruthy()
    expect(screen.getByRole('heading', { name: 'Next 14 days' })).toBeTruthy()
    expect(screen.getByRole('heading', { level: 1 }).textContent).toBe('December 2026')
    expect(screen.getByText('Cafe')).toBeTruthy()
    expect(screen.getByText('Not counted until received')).toBeTruthy()
    expect(screen.getByText(/USD 2\.5876 · EUR 2\.8029/)).toBeTruthy()
    // display currency from preferences is passed through
    await waitFor(() => expect(dashCalls().some((c) => c.url.includes('cur=GEL'))).toBe(true))
    expect(screen.getByRole('button', { name: 'Next month' })).toHaveProperty('disabled', true)
  })

  it('workspace tab and month selector refetch with scope/month', async () => {
    renderPage()
    await screen.findByText('Cafe')
    fireEvent.click(screen.getByRole('tab', { name: 'Personal' }))
    await waitFor(() => expect(dashCalls().some((c) => c.url.includes('scope=personal'))).toBe(true))
    fireEvent.click(screen.getByRole('button', { name: 'Previous month' }))
    await waitFor(() => expect(dashCalls().some((c) => c.url.includes('month=2026-11') && c.url.includes('scope=personal'))).toBe(true))
    expect(screen.getByRole('heading', { level: 1 }).textContent).toBe('November 2026')
  })

  it('shows the API error envelope with retry', async () => {
    failDashboard = true
    renderPage()
    expect(await screen.findByText("Couldn't load the dashboard")).toBeTruthy()
    expect(screen.getByText('database unavailable')).toBeTruthy()
    failDashboard = false
    fireEvent.click(screen.getByRole('button', { name: /Retry|Try again/ }))
    expect(await screen.findByText('Cafe')).toBeTruthy()
  })

  it('add entry: POSTs integer minor units, refreshes, undo DELETEs and refreshes again', async () => {
    renderPage()
    await screen.findByText('Cafe')
    fireEvent.click(screen.getByRole('button', { name: 'Add entry' }))
    const dialog = await screen.findByRole('dialog', { name: 'Add entry' })
    fireEvent.change(within(dialog).getByLabelText('Amount'), { target: { value: '12,50' } })
    fireEvent.click(within(dialog).getByRole('radio', { name: 'Dining' }))
    fireEvent.change(within(dialog).getByLabelText(/Merchant/), { target: { value: 'Nikora' } })
    const before = dashCalls().length
    await act(async () => {
      fireEvent.click(within(dialog).getByRole('button', { name: 'Save entry' }))
    })
    const post = calls.find((c) => c.method === 'POST' && c.url.endsWith('/api/transactions'))!
    expect(post.body).toEqual({ kind: 'expense', amount_minor: 1250, currency: 'GEL', category: 'dining', occurred_at: tbilisiToday(), scope: 'household', merchant: 'Nikora' })
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull())
    await waitFor(() => expect(dashCalls().length).toBe(before + 1))
    const toast = await screen.findByText(/Entry added/)
    expect(toast.closest('.ui-toast')!.textContent).toContain('−12.50\u00a0₾')

    const afterAdd = dashCalls().length
    await act(async () => {
      fireEvent.click(screen.getByRole('button', { name: 'Undo' }))
    })
    await waitFor(() => expect(calls.some((c) => c.method === 'DELETE' && c.url.endsWith('/api/transactions/tx-new'))).toBe(true))
    await waitFor(() => expect(dashCalls().length).toBe(afterAdd + 1))
  })

  it('add entry: blocks invalid input locally and shows API field errors', async () => {
    renderPage('/?scope=personal')
    await screen.findByText('Cafe')
    fireEvent.click(screen.getByRole('button', { name: 'Add entry' }))
    const dialog = await screen.findByRole('dialog', { name: 'Add entry' })
    await act(async () => {
      fireEvent.click(within(dialog).getByRole('button', { name: 'Save entry' }))
    })
    expect(within(dialog).getByText('Enter an amount greater than 0')).toBeTruthy()
    expect(calls.some((c) => c.method === 'POST')).toBe(false)

    failCreate = { status: 422, body: { error: { code: 'validation', message: 'invalid input', fields: { amount_minor: 'exceeds the allowed maximum' } } } }
    fireEvent.click(within(dialog).getByRole('radio', { name: 'Income' }))
    fireEvent.change(within(dialog).getByLabelText('Amount'), { target: { value: '300' } })
    await act(async () => {
      fireEvent.click(within(dialog).getByRole('button', { name: 'Save entry' }))
    })
    const post = calls.find((c) => c.method === 'POST')!
    expect(post.body).toMatchObject({ kind: 'income', amount_minor: 30000, scope: 'personal' })
    expect(post.body).not.toHaveProperty('category')
    expect(await within(dialog).findByText('exceeds the allowed maximum')).toBeTruthy()
    expect(screen.getByRole('dialog')).toBeTruthy()
  })

  it('customize: theme, chart and widgets are saved to /api/preferences', async () => {
    renderPage()
    await screen.findByText('Cafe')
    fireEvent.click(screen.getByRole('button', { name: 'Customize' }))
    const drawer = await screen.findByRole('dialog', { name: 'Customize' })

    await act(async () => {
      fireEvent.click(within(drawer).getByRole('radio', { name: /Tbilisi Dusk/ }))
    })
    await waitFor(() => expect(prefs.theme).toBe('dusk'))
    expect(document.documentElement.classList.contains('th-dusk')).toBe(true)

    await act(async () => {
      fireEvent.click(within(drawer).getByRole('radio', { name: 'Bars' }))
    })
    await waitFor(() => expect(prefs.chart).toEqual({ metric: 'daily', type: 'bars' }))

    await act(async () => {
      fireEvent.click(within(drawer).getByRole('switch', { name: 'Monthly budget card' }))
    })
    await waitFor(() => expect((prefs.widgets as Record<string, boolean>).budget).toBe(false))
    expect(screen.queryByRole('heading', { name: /Monthly budget/ })).toBeNull()

    const puts = calls.filter((c) => c.method === 'PUT' && c.url.includes('/api/preferences'))
    expect(puts.length).toBe(3)
    for (const p of puts) expect(Object.keys(p.body as object).sort()).toEqual(['chart', 'display_currency', 'locale', 'theme', 'widgets'])
  })
})
