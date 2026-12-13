// Setup wizard: step 1 (env-locked fields, live verify, credentials body without env fields),
// step 3 (household PUT) and the admin Members tab; login page states. Mocked API only.
import { act, cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { afterEach, beforeAll, beforeEach, describe, expect, it, vi } from 'vitest'
import { MemoryRouter, Route, Routes } from 'react-router-dom'
import { SessionProvider } from '../../app/session'
import { I18nProvider } from '../../i18n'
import LoginPage from '../login'
import SetupPage from '.'

type Mode = 'fresh' | 'admin-unconfigured' | 'admin' | 'signed-out'
let mode: Mode = 'fresh'
const calls: { method: string; url: string; body?: unknown }[] = []

const status = () => ({
  needs_setup: mode === 'fresh',
  household_configured: mode === 'admin' || mode === 'signed-out',
  fake_google: false,
  google: { configured: false, source: '', client_id_source: 'env', client_secret_source: '', redirect_uri: 'http://localhost:8080/auth/google/callback' },
  ai: { configured: false, provider: '', source: '', provider_source: '', api_key_source: '', model: '' },
})

beforeAll(() => {
  if (!window.matchMedia)
    window.matchMedia = ((q: string) => ({ matches: false, media: q, onchange: null, addEventListener() {}, removeEventListener() {}, addListener() {}, removeListener() {}, dispatchEvent: () => false })) as unknown as typeof window.matchMedia
  vi.stubGlobal('fetch', async (input: RequestInfo, init?: RequestInit) => {
    const url = String(input)
    const method = init?.method ?? 'GET'
    calls.push({ method, url, body: typeof init?.body === 'string' ? JSON.parse(init.body) : undefined })
    const j = (b: unknown, s = 200) => new Response(JSON.stringify(b), { status: s, headers: { 'Content-Type': 'application/json' } })
    if (url.includes('/api/setup/status')) return j(status())
    if (/\/api\/me(\?|$)/.test(url)) return mode === 'fresh' || mode === 'signed-out' ? j({ error: { code: 'unauthorized', message: 'no' } }, 401) : j({ id: 'u1', email: 'nino@example.com', name: 'Nino', role: 'ADMIN', locale: 'en', avatar_url: '' })
    if (url.includes('/api/preferences')) return j({ theme: 'obsidian', chart: { metric: 'daily', type: 'area' }, widgets: { hero: true, budget: true, recent: true, upcoming: true }, locale: 'en', display_currency: 'GEL', updated_at: '' })
    if (url.includes('/api/setup/verify/google')) return j({ ok: true, fields: { client_id: { ok: true, message: 'valid' }, client_secret: { ok: true, message: 'valid' } }, redirect_uri: 'http://localhost:8080/auth/google/callback' })
    if (url.includes('/api/setup/verify/ai')) return j({ ok: true, provider: 'anthropic', fields: { api_key: { ok: true, message: 'valid' } } })
    if (url.includes('/api/setup/credentials')) return j({ ...status(), google: { ...status().google, configured: true }, ai: { ...status().ai, configured: true, provider: 'anthropic' } })
    if (url.includes('/api/household')) return j({ primary_currency: 'GEL', default_locale: 'ka', opening_balance_minor: 0, opening_balance_at: null, setup_completed_at: null, configured: method === 'PUT', updated_at: '' })
    if (url.includes('/api/members')) return j({ items: [{ email: 'nino@example.com', name: 'Nino', role: 'ADMIN', avatar_url: '', joined_at: '2026-12-01T10:00:00Z', invited_at: '2026-12-01T10:00:00Z', user_id: 'u1' }] })
    return j({ error: { code: 'not_found', message: 'nf' } }, 404)
  })
})
beforeEach(() => {
  calls.length = 0
})
afterEach(cleanup)

const renderAt = (ui: React.ReactNode, path: string, locale: 'en' | 'ka' = 'en') =>
  render(
    <I18nProvider initial={locale}>
      <MemoryRouter initialEntries={[path]}>
        <SessionProvider>{ui}</SessionProvider>
      </MemoryRouter>
    </I18nProvider>,
  )

describe('Setup wizard', () => {
  it('step 1: env field is locked, verify all, then saves only non-env values', async () => {
    mode = 'fresh'
    renderAt(<SetupPage />, '/setup')
    const id = (await screen.findByLabelText(/Google Client ID/)) as HTMLInputElement
    expect(id.disabled).toBe(true)
    expect(id.placeholder).toBe('Set in .env')
    fireEvent.change(screen.getByLabelText(/Google Client Secret/), { target: { value: 'GOCSPX-test' } })
    fireEvent.change(screen.getByLabelText(/AI API key/), { target: { value: 'sk-test' } })
    const cont = screen.getByRole('button', { name: 'Continue' }) as HTMLButtonElement
    expect(cont.disabled).toBe(true)
    await act(async () => {
      fireEvent.click(screen.getByRole('button', { name: 'Verify all' }))
    })
    await waitFor(() => expect(cont.disabled).toBe(false))
    await act(async () => {
      fireEvent.click(cont)
    })
    const save = calls.find((c) => c.url.includes('/api/setup/credentials'))!
    expect(save.body).toEqual({ google: { client_secret: 'GOCSPX-test' }, ai: { provider: 'anthropic', api_key: 'sk-test' } })
    expect(await screen.findByRole('link', { name: /Sign in with Google/ })).toBeTruthy()
  })

  it('step 3: admin with an unconfigured household saves preferences (PUT /api/household)', async () => {
    mode = 'admin-unconfigured'
    renderAt(<SetupPage />, '/setup?step=3')
    const finish = await screen.findByRole('button', { name: 'Finish setup' })
    await act(async () => {
      fireEvent.click(finish)
    })
    const put = calls.find((c) => c.method === 'PUT' && c.url.includes('/api/household'))!
    expect(put.body).toEqual({ primary_currency: 'GEL', default_locale: 'en', opening_balance_minor: 0 }) // follows the UI language until configured
    expect(await screen.findByText('All set. Your dashboard is ready.')).toBeTruthy()
  })

  it('old Household links go to Family and Settings', async () => {
    mode = 'admin'
    const routes = (
      <Routes>
        <Route path="/setup" element={<SetupPage />} />
        <Route path="/family" element={<p>family-page</p>} />
        <Route path="/settings" element={<p>settings-page</p>} />
      </Routes>
    )
    renderAt(routes, '/setup?tab=members', 'ka')
    expect(await screen.findByText('family-page')).toBeTruthy()
    cleanup()
    renderAt(routes, '/setup?tab=household')
    expect(await screen.findByText('settings-page')).toBeTruthy()
  })
})

describe('Login page', () => {
  it('signed out: shows the Google button with a safe next', async () => {
    mode = 'signed-out'
    renderAt(<LoginPage />, '/login?next=%2Fbudgets')
    const a = await screen.findByRole('link', { name: /Continue with Google/ })
    expect(a.getAttribute('href')).toBe('/auth/google/login?next=%2Fbudgets')
  })

  it('ignores an off-site next', async () => {
    mode = 'signed-out'
    renderAt(<LoginPage />, '/login?next=%2F%2Fevil.example')
    const a = await screen.findByRole('link', { name: /Continue with Google/ })
    expect(a.getAttribute('href')).not.toContain('evil')
  })

  it('not on the list and no-admin states (en / ka)', async () => {
    mode = 'signed-out'
    renderAt(<LoginPage />, '/login?error=not_invited')
    expect(await screen.findByText('This Google account isn’t on the household list')).toBeTruthy()
    cleanup()
    mode = 'fresh'
    renderAt(<LoginPage />, '/login', 'ka')
    expect(await screen.findByRole('link', { name: /დაყენ|გამართ|დაწყ/ })).toBeTruthy()
  })
})
