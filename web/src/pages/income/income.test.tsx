// Income page: payday confirm → inline undo (unconfirm); renders in ka and en against a mocked API.
import { act, cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { afterEach, beforeAll, beforeEach, describe, expect, it, vi } from 'vitest'
import { MemoryRouter } from 'react-router-dom'
import { SessionProvider } from '../../app/session'
import { tbilisiToday } from '../../api/income'
import { I18nProvider } from '../../i18n'
import IncomePage from '.'

const today = tbilisiToday()
let confirmed = false
const calls: { method: string; url: string; body?: unknown }[] = []
const occ = () => ({ id: 'o1', rule_id: 'r1', source: 'Salary — Acme', scope: 'household', user_id: 'u1', due_date: today, amount_minor: 450000, currency: 'GEL', status: confirmed ? 'confirmed' : 'expected', transaction_id: confirmed ? 'tx1' : null, confirmed_at: null, auto_confirm: false })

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
    if (url.includes('/api/income/occurrences/o1/confirm')) {
      confirmed = true
      return j({ occurrence: occ(), transaction: { id: 'tx1', amount_minor: 450000, currency: 'GEL' } })
    }
    if (url.includes('/api/income/occurrences/o1/unconfirm')) {
      confirmed = false
      return j({ occurrence: occ(), transaction: null })
    }
    if (url.includes('/api/income/occurrences/o1/skip')) return j({ occurrence: { ...occ(), status: 'skipped' }, transaction: null })
    if (url.includes('/api/income/rules') && method !== 'GET') return j({ id: 'r1', source: 'x', amount_minor: 1, currency: 'GEL', cadence: 'monthly', anchor_day: 1, anchor_date: null, auto_confirm: false, scope: 'household', user_id: 'u1', active: true, next_due_date: today, created_at: '', updated_at: '' }, method === 'POST' ? 201 : 200)
    if (url.includes('/api/income/occurrences')) {
      const q = new URL(url, 'http://x').searchParams
      return j({ items: q.get('to') === today && !confirmed ? [occ()] : [] })
    }
    if (url.includes('/api/income/rules'))
      return j({ items: [{ id: 'r1', source: 'Salary — Acme', amount_minor: 450000, currency: 'GEL', cadence: 'monthly', anchor_day: 13, anchor_date: null, auto_confirm: false, scope: 'household', user_id: 'u1', active: true, next_due_date: today, created_at: '', updated_at: '' }] })
    if (url.includes('/api/income/summary')) return j({ month: today.slice(0, 7), currency: 'GEL', confirmed_minor: confirmed ? 450000 : 0, expected_minor: confirmed ? 0 : 450000, next_payday: today, by_source: [{ source: 'Salary — Acme', confirmed_minor: confirmed ? 450000 : 0, expected_minor: confirmed ? 0 : 450000 }] })
    if (url.includes('/api/income')) return j({ items: [] })
    if (url.includes('/api/safe-to-spend')) return j({ safe_minor: confirmed ? 500000 : 50000, funds_minor: confirmed ? 600000 : 150000, bills_minor: 100000, per_day_minor: 0, days_to_payday: 0, next_payday: today, payday_known: true, expected_income: [], bills: [], as_of: today })
    if (url.includes('/api/reports/cashflow')) return j({ period: today.slice(0, 7), months: [], currency: 'GEL', fx_rate_micros: 1000000, scope: 'all' })
    return j({ error: { code: 'not_found', message: 'nf' } }, 404)
  })
})
beforeEach(() => {
  confirmed = false
  calls.length = 0
})
afterEach(cleanup)

const renderPage = (locale: 'en' | 'ka' = 'en') =>
  render(
    <I18nProvider initial={locale}>
      <MemoryRouter initialEntries={['/income']}>
        <SessionProvider>
          <IncomePage />
        </SessionProvider>
      </MemoryRouter>
    </I18nProvider>,
  )

describe('IncomePage', () => {
  it('confirms a payday in one click and undoes it inline', async () => {
    renderPage()
    expect(await screen.findByRole('heading', { name: 'Payday · Salary — Acme' })).toBeTruthy()
    await act(async () => {
      fireEvent.click(screen.getByRole('button', { name: 'Confirm received' }))
    })
    expect(calls.find((c) => c.url.includes('/o1/confirm'))?.body).toEqual({})
    expect(await screen.findByRole('heading', { name: 'Salary — Acme confirmed' })).toBeTruthy()
    // inline undo (the toast has its own Undo too)
    const undo = screen.getAllByRole('button', { name: 'Undo' })[0]
    await act(async () => {
      fireEvent.click(undo)
    })
    await waitFor(() => expect(calls.some((c) => c.method === 'POST' && c.url.includes('/o1/unconfirm'))).toBe(true))
    expect(await screen.findByRole('heading', { name: 'Payday · Salary — Acme' })).toBeTruthy()
  })

  it('shows the rule with its cadence and a Georgian UI', async () => {
    renderPage('ka')
    await waitFor(() => expect(document.body.textContent).toContain('Salary — Acme'))
    expect(document.body.textContent).toMatch(/შემოსავალი/)
  })

  it('"Different amount" sends the typed amount and date', async () => {
    renderPage()
    fireEvent.click(await screen.findByRole('button', { name: 'Different amount' }))
    const dialog = await screen.findByRole('dialog')
    fireEvent.change(within(dialog).getByLabelText('Amount received'), { target: { value: '4,321.50' } })
    await act(async () => {
      fireEvent.click(within(dialog).getByRole('button', { name: 'Confirm received' }))
    })
    expect(calls.find((c) => c.url.includes('/o1/confirm'))?.body).toEqual({ amount_minor: 432150, occurred_at: today })
  })

  it('"Not received" skips the payday', async () => {
    renderPage()
    await screen.findByRole('heading', { name: 'Payday · Salary — Acme' }, { timeout: 3000 })
    await act(async () => {
      fireEvent.click(screen.getByRole('button', { name: 'Not received' }))
    })
    expect(calls.some((c) => c.method === 'POST' && c.url.includes('/o1/skip'))).toBe(true)
  })

  it('rule modal: create sends the full rule; an amount-only edit PATCHes just the amount', async () => {
    renderPage()
    await screen.findByText('Monthly on day 13 · next', { exact: false })
    fireEvent.click(screen.getAllByRole('button', { name: 'Add rule' })[0])
    let dialog = await screen.findByRole('dialog')
    fireEvent.change(within(dialog).getByLabelText('Source'), { target: { value: 'Rent from flat' } })
    fireEvent.change(within(dialog).getByLabelText('Amount'), { target: { value: '800' } })
    await act(async () => {
      fireEvent.click(within(dialog).getByRole('button', { name: 'Create rule' }))
    })
    const post = calls.find((c) => c.method === 'POST' && c.url.endsWith('/api/income/rules'))!
    expect(post.body).toMatchObject({ source: 'Rent from flat', amount_minor: 80000, currency: 'GEL', cadence: 'monthly', auto_confirm: false, scope: 'household' })
    expect(post.body).toHaveProperty('anchor_day')
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull())

    fireEvent.click(screen.getByRole('button', { name: 'Edit: Salary — Acme' }))
    dialog = await screen.findByRole('dialog')
    fireEvent.change(within(dialog).getByLabelText('Amount'), { target: { value: '4600' } })
    await act(async () => {
      fireEvent.click(within(dialog).getByRole('button', { name: 'Save' }))
    })
    const patch = calls.find((c) => c.method === 'PATCH' && c.url.endsWith('/api/income/rules/r1'))!
    expect(patch.body).toEqual({ amount_minor: 460000 })
  })

  it('auto-confirm switch PATCHes the rule; the dynamic amount field is labelled', async () => {
    renderPage()
    const sw = await screen.findByRole('switch', { name: 'Salary — Acme: auto-confirm' })
    await act(async () => {
      fireEvent.click(sw)
    })
    expect(calls.find((c) => c.method === 'PATCH')?.body).toEqual({ auto_confirm: true })
    expect(screen.getAllByLabelText('Amount').length).toBeGreaterThan(0)
  })
})
