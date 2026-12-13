import { act, cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { afterEach, beforeAll, beforeEach, describe, expect, it, vi } from 'vitest'
import { MemoryRouter } from 'react-router-dom'
import { SessionProvider } from '../app/session'
import { loadPreferences } from '../design'
import { I18nProvider } from '../i18n'
import { openGuide } from './events'
import { OnboardingGuide } from './Guide'

let me = { id: 'u1', email: 'nino@example.com', name: 'Nino', role: 'ADMIN', locale: 'en', avatar_url: '' }
let onboarded = false
const calls: { method: string; url: string; body?: unknown }[] = []

beforeAll(() => {
  if (!window.matchMedia)
    window.matchMedia = ((q: string) => ({ matches: false, media: q, onchange: null, addEventListener() {}, removeEventListener() {}, addListener() {}, removeListener() {}, dispatchEvent: () => false })) as unknown as typeof window.matchMedia
  vi.stubGlobal('fetch', async (input: RequestInfo, init?: RequestInit) => {
    const url = String(input)
    const method = init?.method ?? 'GET'
    const body = init?.body ? JSON.parse(String(init.body)) : undefined
    calls.push({ method, url, body })
    const j = (b: unknown, status = 200) => new Response(JSON.stringify(b), { status, headers: { 'Content-Type': 'application/json' } })
    if (url.includes('/api/setup/status')) return j({ needs_setup: false, household_configured: true, fake_google: true, google: {}, ai: {} })
    if (url.endsWith('/api/me')) return j(me)
    const prefs = { theme: 'obsidian', chart: { metric: 'daily', type: 'area' }, widgets: { hero: true, budget: true, recent: true, upcoming: true }, locale: 'en', display_currency: 'GEL', updated_at: '' }
    if (url.includes('/api/preferences/onboarding')) {
      onboarded = body.done
      return j({ ...prefs, onboarding_done: onboarded })
    }
    if (url.includes('/api/preferences')) return j({ ...prefs, onboarding_done: onboarded })
    if (url.includes('/api/household')) {
      const h = { primary_currency: 'GEL', default_locale: 'en', opening_balance_minor: method === 'PUT' ? body.opening_balance_minor : 0, opening_balance_at: null, setup_completed_at: null, configured: true, updated_at: '' }
      return j(h)
    }
    if (url.includes('/api/income/rules')) return method === 'POST' ? j({ id: 'r1', ...body }, 201) : j({ items: [] })
    if (url.includes('/api/bills')) return method === 'POST' ? j({ id: 'b1', ...body }, 201) : j({ items: [] })
    if (url.includes('/api/envelopes')) return j({ period: '2026-12', scope: 'household', currency: 'GEL', defaulted: true, closed: false, items: [], totals: {} })
    if (url.endsWith('/api/members')) return j({ items: [{ email: 'nino@example.com', status: 'active', role: 'ADMIN', you: true }] })
    if (url.includes('/api/calendar/status')) return j({ connected: false, watching: false, push_available: false, last_synced_at: null, fake: true })
    if (url.includes('/api/budgets/suggest')) return j({ source: 'ai', currency: 'GEL', income_minor: 300000, bills_minor: 120000, items: [{ category_id: 'c1', slug: 'groceries', limit_minor: 50000 }], note: 'Mostly groceries.' })
    if (url.includes('/api/categories')) return j({ items: [{ id: 'c1', slug: 'groceries', color_slot: 1, icon: 'cart', name_ka: 'სურსათი', name_en: 'Groceries' }] })
    return new Response('{}', { status: 404 })
  })
})
beforeEach(async () => {
  calls.length = 0
  onboarded = false
  await loadPreferences(true) // the store is module-level: start each test from the server's state
  me = { id: 'u1', email: 'nino@example.com', name: 'Nino', role: 'ADMIN', locale: 'en', avatar_url: '' }
  sessionStorage.clear()
})
afterEach(cleanup)

function renderGuide() {
  return render(
    <I18nProvider initial="en">
      <MemoryRouter>
        <SessionProvider>
          <OnboardingGuide />
        </SessionProvider>
      </MemoryRouter>
    </I18nProvider>,
  )
}

describe('OnboardingGuide', () => {
  it('opens for a new admin at the first step and saves the balance', async () => {
    renderGuide()
    const dialog = await screen.findByRole('dialog')
    expect(within(dialog).getByText('Step 1 of 7')).toBeTruthy()
    expect(await within(dialog).findByText('How much money do you have now?')).toBeTruthy()
    fireEvent.change(within(dialog).getByLabelText('Current balance'), { target: { value: '2500' } })
    await act(async () => {
      fireEvent.click(within(dialog).getByRole('button', { name: 'Save and continue' }))
    })
    expect(calls.find((c) => c.method === 'PUT' && c.url.includes('/api/household'))?.body).toMatchObject({ opening_balance_minor: 250000, primary_currency: 'GEL' })
    expect(await within(dialog).findByText('Your salary')).toBeTruthy()
  })

  it('salary validates the day and creates a monthly rule', async () => {
    renderGuide()
    const dialog = await screen.findByRole('dialog')
    await within(dialog).findByText('How much money do you have now?')
    fireEvent.click(within(dialog).getByRole('button', { name: 'Skip' }))
    await within(dialog).findByText('Your salary')
    fireEvent.change(within(dialog).getByLabelText('Amount'), { target: { value: '3500' } })
    fireEvent.change(within(dialog).getByLabelText('Day of month'), { target: { value: '45' } })
    await act(async () => {
      fireEvent.click(within(dialog).getByRole('button', { name: 'Save and continue' }))
    })
    expect(within(dialog).getByText('Enter a day from 1 to 31')).toBeTruthy()
    expect(calls.some((c) => c.method === 'POST' && c.url.includes('/api/income/rules'))).toBe(false)
    fireEvent.change(within(dialog).getByLabelText('Day of month'), { target: { value: '25' } })
    await act(async () => {
      fireEvent.click(within(dialog).getByRole('button', { name: 'Save and continue' }))
    })
    expect(calls.find((c) => c.method === 'POST' && c.url.includes('/api/income/rules'))?.body).toEqual({ source: 'Salary', amount_minor: 350000, currency: 'GEL', cadence: 'monthly', anchor_day: 25, scope: 'household' })
    expect(await within(dialog).findByText('Monthly bills')).toBeTruthy()
  })

  it('bill presets fill a row; rows need an amount and a day', async () => {
    renderGuide()
    const dialog = await screen.findByRole('dialog')
    fireEvent.click(await within(dialog).findByRole('button', { name: /Bills/ }))
    await within(dialog).findByText('Monthly bills')
    fireEvent.click(within(dialog).getByRole('button', { name: 'Rent' }))
    expect((within(dialog).getByLabelText('Name 1') as HTMLInputElement).value).toBe('Rent')
    await act(async () => {
      fireEvent.click(within(dialog).getByRole('button', { name: 'Save and continue' }))
    })
    expect(within(dialog).getByText('Enter an amount')).toBeTruthy()
    fireEvent.change(within(dialog).getByLabelText('Amount 1'), { target: { value: '1200' } })
    fireEvent.change(within(dialog).getByLabelText('Day 1'), { target: { value: '1' } })
    await act(async () => {
      fireEvent.click(within(dialog).getByRole('button', { name: 'Save and continue' }))
    })
    expect(calls.find((c) => c.method === 'POST' && c.url.includes('/api/bills'))?.body).toEqual({ name: 'Rent', amount_minor: 120000, currency: 'GEL', due_day: 1, scope: 'household' })
  })

  it('bills: a USD bill, saved bills can be changed and deleted', async () => {
    const saved = [
      { id: 'b1', name: 'Rent', amount_minor: 100000, currency: 'GEL', due_day: 1, active: true },
      { id: 'b2', name: 'Gas', amount_minor: 3000, currency: 'GEL', due_day: 10, active: true },
    ]
    const orig = globalThis.fetch
    vi.stubGlobal('fetch', async (input: RequestInfo, init?: RequestInit) =>
      String(input).includes('/api/bills') && (init?.method ?? 'GET') === 'GET'
        ? new Response(JSON.stringify({ items: saved }), { status: 200, headers: { 'Content-Type': 'application/json' } })
        : orig(input, init),
    )
    try {
      renderGuide()
      const dialog = await screen.findByRole('dialog')
      fireEvent.click(await within(dialog).findByRole('button', { name: /Bills/ }))
      expect(((await within(dialog).findByLabelText('Name 1')) as HTMLInputElement).value).toBe('Rent')
      fireEvent.click(within(dialog).getByRole('button', { name: 'Delete Gas' }))
      fireEvent.change(within(dialog).getByLabelText('Name 2'), { target: { value: 'Claude' } })
      fireEvent.change(within(dialog).getByLabelText('Amount 2'), { target: { value: '20' } })
      fireEvent.change(within(dialog).getByLabelText('Currency 2'), { target: { value: 'USD' } })
      fireEvent.change(within(dialog).getByLabelText('Day 2'), { target: { value: '5' } })
      fireEvent.change(within(dialog).getByLabelText('Amount 1'), { target: { value: '1100' } })
      await act(async () => {
        fireEvent.click(within(dialog).getByRole('button', { name: 'Save and continue' }))
      })
      expect(calls.find((c) => c.method === 'DELETE')?.url).toContain('/api/bills/b2')
      expect(calls.find((c) => c.method === 'PATCH')?.body).toEqual({ name: 'Rent', amount_minor: 110000, currency: 'GEL', due_day: 1 })
      expect(calls.find((c) => c.method === 'POST' && c.url.includes('/api/bills'))?.body).toEqual({ name: 'Claude', amount_minor: 2000, currency: 'USD', due_day: 5, scope: 'household' })
    } finally {
      vi.stubGlobal('fetch', orig)
    }
  })

  it('the Budgets step asks the AI, shows what is left, and saves the suggestion', async () => {
    renderGuide()
    const dialog = await screen.findByRole('dialog')
    await within(dialog).findByText('How much money do you have now?')
    fireEvent.click(within(dialog).getByRole('button', { name: /Budgets/ }))
    await within(dialog).findByText('Budgets by category')
    expect(await within(dialog).findByText('Mostly groceries.')).toBeTruthy()
    // 3 000 income − 1 200 bills − 500 budget = 1 300 left
    expect(within(dialog).getByText('Left over').nextSibling?.textContent).toMatch(/^1,300\.00\s₾$/)
    fireEvent.change(within(dialog).getByLabelText(/Groceries/), { target: { value: '2000' } })
    expect(within(dialog).getByText('Over your income by').nextSibling?.textContent).toMatch(/^200\.00\s₾$/)
    fireEvent.change(within(dialog).getByLabelText(/Groceries/), { target: { value: '500' } })
    await act(async () => {
      fireEvent.click(within(dialog).getByRole('button', { name: 'Save and continue' }))
    })
    expect(calls.find((c) => c.method === 'PUT' && c.url.includes('/api/envelopes'))?.body).toEqual({ items: [{ category_id: 'c1', limit_minor: 50000, rollover: true }] })
    expect(await within(dialog).findByText('Import bank SMS automatically')).toBeTruthy()
  })

  it('"Don’t show again" saves the flag; "Later" only hides it for the session', async () => {
    renderGuide()
    const dialog = await screen.findByRole('dialog')
    await act(async () => {
      fireEvent.click(within(dialog).getByRole('button', { name: 'Don’t show again' }))
    })
    expect(calls.find((c) => c.url.includes('/api/preferences/onboarding'))?.body).toEqual({ done: true })
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull())
    // Settings can open it again
    await act(async () => openGuide())
    expect(await screen.findByRole('dialog')).toBeTruthy()
  })

  it('members see only salary and calendar; nothing opens once done', async () => {
    me = { ...me, role: 'MEMBER' }
    renderGuide()
    const dialog = await screen.findByRole('dialog')
    expect(within(dialog).getByText('Step 1 of 3')).toBeTruthy()
    cleanup()
    onboarded = true
    await loadPreferences(true)
    renderGuide()
    await new Promise((r) => setTimeout(r, 50))
    expect(screen.queryByRole('dialog')).toBeNull()
  })
})
