import { act, cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { afterEach, beforeAll, beforeEach, describe, expect, it, vi } from 'vitest'
import { MemoryRouter } from 'react-router-dom'
import { SessionProvider } from '../../app/session'
import { I18nProvider } from '../../i18n'
import FamilyPage from '.'

let me = { id: 'u1', email: 'nino@example.com', name: 'Nino', role: 'ADMIN', locale: 'en', avatar_url: '' }
let members: Record<string, unknown>[] = []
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
    if (url.includes('/api/preferences')) return j({ theme: 'obsidian', chart: { metric: 'daily', type: 'area' }, widgets: {}, locale: 'en', display_currency: 'GEL', onboarding_done: true, updated_at: '' })
    if (url.includes('/api/reports/members'))
      return j({ currency: 'GEL', fx_rate_micros: 1000000, period: '2026-12', total_minor: 20000, items: [
        { user_id: 'u1', name: 'Nino', email: 'nino@example.com', avatar_url: '', spent_minor: 15000, count: 3, share_pct: 75 },
        { user_id: 'u2', name: 'Giorgi', email: 'giorgi@example.com', avatar_url: '', spent_minor: 5000, count: 1, share_pct: 25 },
      ] })
    if (url.endsWith('/api/members') && method === 'POST') {
      const m = { email: body.email, status: 'invited', invited_at: '2026-12-13T10:00:00Z' }
      members.push(m)
      return j(m, 201)
    }
    if (url.includes('/api/members/') && method === 'PATCH') {
      const m = members.find((x) => url.endsWith(encodeURIComponent(String(x.email))))!
      Object.assign(m, { role: body.role })
      return j(m)
    }
    if (url.endsWith('/api/members')) return j({ items: members })
    return new Response('{}', { status: 404 })
  })
})
beforeEach(() => {
  calls.length = 0
  me = { id: 'u1', email: 'nino@example.com', name: 'Nino', role: 'ADMIN', locale: 'en', avatar_url: '' }
  members = [
    { email: 'nino@example.com', status: 'active', role: 'ADMIN', name: 'Nino', user_id: 'u1', you: true, joined_at: '2026-11-01T10:00:00Z' },
    { email: 'giorgi@example.com', status: 'active', role: 'MEMBER', name: 'Giorgi', user_id: 'u2', joined_at: '2026-11-02T10:00:00Z' },
  ]
})
afterEach(cleanup)

function renderPage() {
  return render(
    <I18nProvider initial="en">
      <MemoryRouter>
        <SessionProvider>
          <FamilyPage />
        </SessionProvider>
      </MemoryRouter>
    </I18nProvider>,
  )
}

describe('FamilyPage', () => {
  it('lists members with roles and shared spending', async () => {
    renderPage()
    const list = await screen.findByRole('list', { name: 'Members' })
    const items = within(list).getAllByRole('listitem')
    expect(items[0].textContent).toContain('Nino')
    expect(items[0].textContent).toContain('you')
    expect(items[0].textContent).toContain('Admin')
    expect(items[1].textContent).toContain('Giorgi')
    expect(items[1].textContent).toContain('Member')
    await waitFor(() => expect(items[1].textContent).toContain('1 entry'))
  })

  it('inviting opens the share message with WhatsApp and Viber links', async () => {
    renderPage()
    await screen.findByRole('list', { name: 'Members' })
    fireEvent.change(screen.getByLabelText('Invite a member'), { target: { value: 'Ana@Example.com' } })
    await act(async () => {
      fireEvent.click(screen.getByRole('button', { name: 'Invite' }))
    })
    expect(calls.find((c) => c.method === 'POST')?.body).toEqual({ email: 'ana@example.com' })
    const dialog = await screen.findByRole('dialog')
    expect(dialog.textContent).toContain('/?invited=1')
    expect(dialog.textContent).toContain('ana@example.com')
    expect(within(dialog).getByRole('link', { name: 'WhatsApp' }).getAttribute('href')).toMatch(/^https:\/\/wa\.me\/\?text=/)
    expect(within(dialog).getByRole('link', { name: 'Viber' }).getAttribute('href')).toMatch(/^viber:\/\/forward\?text=/)
    expect(screen.getByText('Waiting to sign in')).toBeTruthy()
  })

  it('rejects a bad email without calling the server', async () => {
    renderPage()
    await screen.findByRole('list', { name: 'Members' })
    fireEvent.change(screen.getByLabelText('Invite a member'), { target: { value: 'not an email' } })
    fireEvent.click(screen.getByRole('button', { name: 'Invite' }))
    expect((await screen.findByRole('alert')).textContent).toContain('valid email')
    expect(calls.some((c) => c.method === 'POST')).toBe(false)
  })

  it('admin can make a member an admin from the row menu', async () => {
    renderPage()
    await screen.findByRole('list', { name: 'Members' })
    fireEvent.click(screen.getByRole('button', { name: 'Actions: Giorgi' }))
    await act(async () => {
      fireEvent.click(screen.getByRole('menuitem', { name: 'Make admin' }))
    })
    expect(calls.find((c) => c.method === 'PATCH')).toMatchObject({ url: '/api/members/giorgi%40example.com', body: { role: 'ADMIN' } })
    // with two admins, you may now step down too
    expect(screen.queryByRole('button', { name: 'Actions: Nino' })).not.toBeNull()
  })

  it('members see the list read-only', async () => {
    me = { ...me, id: 'u2', email: 'giorgi@example.com', name: 'Giorgi', role: 'MEMBER' }
    members = members.map((m) => ({ ...m, you: m.email === 'giorgi@example.com' }))
    renderPage()
    await screen.findByRole('list', { name: 'Members' })
    await waitFor(() => expect(screen.getByText(/Only the admin \(Nino\) can invite/)).toBeTruthy())
    expect(screen.queryByLabelText('Invite a member')).toBeNull()
    expect(screen.queryByRole('button', { name: /^Actions:/ })).toBeNull()
  })
})
