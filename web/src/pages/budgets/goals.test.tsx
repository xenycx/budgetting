// Goals card: per-month line (en + ka), +50 quick add with undo, create body, withdrawal 422.
import { act, cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { afterEach, beforeAll, beforeEach, describe, expect, it, vi } from 'vitest'
import type { Goal } from '../../api/goals'
import { ToastHost } from '../../design'
import { I18nProvider } from '../../i18n'
import { GoalsCard } from './Goals'

const goal = (saved = 120000): Goal => ({
  id: 'g1',
  name: 'Batumi trip',
  target_minor: 300000,
  saved_minor: saved,
  currency: 'GEL',
  target_date: '2027-06-30',
  color_slot: 4,
  archived: false,
  pct: Math.round((saved * 100) / 300000),
  remaining_minor: 300000 - saved,
  months_left: 7,
  monthly_needed_minor: 25714,
  status: 'on_track',
  created_at: '2026-11-01T10:00:00Z',
})
const calls: { method: string; url: string; body?: unknown }[] = []
let failWithdraw = false

beforeAll(() => {
  if (!window.matchMedia)
    window.matchMedia = ((q: string) => ({ matches: false, media: q, onchange: null, addEventListener() {}, removeEventListener() {}, addListener() {}, removeListener() {}, dispatchEvent: () => false })) as unknown as typeof window.matchMedia
  vi.stubGlobal('fetch', async (input: RequestInfo, init?: RequestInit) => {
    const url = String(input)
    const method = init?.method ?? 'GET'
    const body = typeof init?.body === 'string' ? JSON.parse(init.body) : undefined
    calls.push({ method, url, body })
    const j = (b: unknown, status = 200) => new Response(JSON.stringify(b), { status, headers: { 'Content-Type': 'application/json' } })
    if (url.includes('/api/goals/g1/contributions') && method === 'POST') {
      if (failWithdraw && body.amount_minor < 0) return j({ error: { code: 'validation', message: 'insufficient', fields: { amount_minor: 'exceeds saved amount' } } }, 422)
      return j({ goal: goal(120000 + body.amount_minor), contribution: { id: `c${calls.length}`, goal_id: 'g1', user_id: 'u1', amount_minor: body.amount_minor, currency: 'GEL', note: body.note ?? '', created_at: '2026-12-13T10:00:00Z' } }, 201)
    }
    if (url.includes('/api/goals/g1/contributions')) return j({ items: [] })
    if (url.endsWith('/api/goals') && method === 'POST') return j({ ...goal(0), id: 'g2', name: body.name, target_minor: body.target_minor, target_date: body.target_date ?? null }, 201)
    if (url.includes('/api/goals')) return j({ items: [goal()] })
    return j({ error: { code: 'not_found', message: 'nf' } }, 404)
  })
})
beforeEach(() => {
  calls.length = 0
  failWithdraw = false
})
afterEach(cleanup)

const renderCard = (locale: 'en' | 'ka' = 'en') =>
  render(
    <I18nProvider initial={locale}>
      <GoalsCard />
      <ToastHost />
    </I18nProvider>,
  )

describe('GoalsCard', () => {
  it('shows the monthly amount needed (en and ka)', async () => {
    renderCard()
    await screen.findByText('Batumi trip')
    const line = document.querySelector('.bd-goal__line')!.textContent!.replace(/\s+/g, ' ')
    expect(line).toContain('257.14 ₾ / month to reach it by Jun 2027')
    cleanup()
    renderCard('ka')
    await screen.findByText('Batumi trip')
    const ka = document.querySelector('.bd-goal__line')!.textContent!.replace(/\s+/g, ' ')
    expect(ka).toMatch(/257,14 ₾ თვეში, რომ მიაღწიოთ \S+ 2027-მდე/)
  })

  it('+50 quick add posts 5000 and its undo posts −5000', async () => {
    renderCard()
    const quick = await screen.findByRole('button', { name: /^Add 50\.00\s₾ to Batumi trip$/ })
    await act(async () => {
      fireEvent.click(quick)
    })
    const posts = () => calls.filter((c) => c.method === 'POST' && c.url.includes('/contributions'))
    expect(posts()[0].body).toMatchObject({ amount_minor: 5000 })
    await act(async () => {
      fireEvent.click(await screen.findByRole('button', { name: 'Undo' }))
    })
    await waitFor(() => expect(posts()[1]?.body).toMatchObject({ amount_minor: -5000 }))
  })

  it('creates a goal with the typed name, target and date', async () => {
    renderCard()
    await screen.findByText('Batumi trip')
    fireEvent.click(screen.getAllByRole('button', { name: 'Add goal' })[0])
    const dialog = await screen.findByRole('dialog')
    fireEvent.change(within(dialog).getByLabelText('Name'), { target: { value: 'Emergency fund' } })
    fireEvent.change(within(dialog).getByLabelText('Target amount'), { target: { value: '5000' } })
    fireEvent.change(within(dialog).getByLabelText(/Target date/), { target: { value: '2027-12-31' } })
    await act(async () => {
      fireEvent.click(within(dialog).getByRole('button', { name: 'Create goal' }))
    })
    const post = calls.find((c) => c.method === 'POST' && c.url.endsWith('/api/goals'))!
    expect(post.body).toMatchObject({ name: 'Emergency fund', target_minor: 500000, currency: 'GEL', target_date: '2027-12-31' })
  })

  it('a withdrawal larger than the saved amount shows the 422 message', async () => {
    failWithdraw = true
    renderCard()
    fireEvent.click(await screen.findByRole('button', { name: 'Batumi trip' }))
    const dialog = await screen.findByRole('dialog')
    fireEvent.change(within(dialog).getByLabelText('Amount'), { target: { value: '9999' } })
    await act(async () => {
      fireEvent.click(within(dialog).getByRole('button', { name: 'Withdraw' }))
    })
    expect(await within(dialog).findByText('The withdrawal is larger than the saved amount')).toBeTruthy()
    expect(calls.find((c) => c.method === 'POST' && c.url.includes('/contributions'))?.body).toMatchObject({ amount_minor: -999900 })
  })
})
