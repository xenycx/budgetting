import { act, cleanup, fireEvent, render, screen, within } from '@testing-library/react'
import { afterEach, beforeAll, beforeEach, describe, expect, it, vi } from 'vitest'
import { MemoryRouter } from 'react-router-dom'
import { SessionProvider } from '../../app/session'
import { I18nProvider } from '../../i18n'
import { GUIDE_OPEN } from '../../onboarding/events'
import SettingsPage from '.'

let me = { id: 'u1', email: 'nino@example.com', name: 'Nino', role: 'ADMIN', locale: 'en', avatar_url: '' }
let ai = { provider: 'anthropic', configured: true, source: 'db', model: 'claude-opus-5-5', api_key_source: 'db' }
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
    if (url.includes('/api/preferences')) return j({ theme: 'obsidian', chart: { metric: 'daily', type: 'area' }, widgets: { hero: true, budget: true, recent: true, upcoming: true }, locale: 'en', display_currency: 'GEL', onboarding_done: true, updated_at: '' })
    if (url.includes('/api/household')) return j({ primary_currency: 'GEL', default_locale: 'en', opening_balance_minor: 250000, opening_balance_at: null, setup_completed_at: null, configured: true, updated_at: '' })
    if (url.includes('/api/calendar/status')) return j({ connected: false, watching: false, push_available: false, last_synced_at: null, fake: true })
    if (url.endsWith('/api/members')) return j({ items: [{ email: 'nino@example.com', status: 'active', role: 'ADMIN', you: true }, { email: 'ana@example.com', status: 'invited' }] })
    if (url.includes('/api/settings/ai/models')) return j({ items: [{ id: 'claude-opus-5-5', display_name: 'Claude Opus 5.5' }, { id: 'claude-sonnet-5-5', display_name: 'Claude Sonnet 5.5' }] })
    if (url.includes('/api/settings/ai/verify')) return j({ ok: body.api_key === 'sk-ant-good', provider: 'anthropic', fields: { api_key: { ok: body.api_key === 'sk-ant-good', message: '' } } })
    if (url.includes('/api/settings/ai')) {
      if (method === 'PUT') {
        if (body.api_key === 'sk-ant-bad') return j({ error: { code: 'validation', message: 'invalid input', fields: { api_key: 'invalid API key' } } }, 422)
        ai = { ...ai, model: body.model }
      }
      return j(ai)
    }
    return new Response('{}', { status: 404 })
  })
})
beforeEach(() => {
  calls.length = 0
  me = { id: 'u1', email: 'nino@example.com', name: 'Nino', role: 'ADMIN', locale: 'en', avatar_url: '' }
  ai = { provider: 'anthropic', configured: true, source: 'db', model: 'claude-opus-5-5', api_key_source: 'db' }
})
afterEach(cleanup)

const renderPage = () =>
  render(
    <I18nProvider initial="en">
      <MemoryRouter>
        <SessionProvider>
          <SettingsPage />
        </SessionProvider>
      </MemoryRouter>
    </I18nProvider>,
  )

const aiCard = async () => (await screen.findByRole('heading', { name: 'AI agent' })).closest('section') as HTMLElement

describe('SettingsPage', () => {
  it('admin sees every section; the Calendar link asks for Calendar consent', async () => {
    renderPage()
    for (const h of ['Appearance', 'Language and currency', 'Household budget', 'Google Calendar', 'AI agent', 'Family', 'Getting started guide']) expect(await screen.findByRole('heading', { name: h })).toBeTruthy()
    expect(screen.getByRole('link', { name: /Connect/ }).getAttribute('href')).toBe('/auth/google/login?calendar=1&next=%2F')
    expect(await screen.findByText(/2 members/)).toBeTruthy()
  })

  it('changing only the model keeps the stored key (no api_key sent)', async () => {
    renderPage()
    const card = await aiCard()
    const model = (await within(card).findByRole('combobox')) as HTMLSelectElement
    await within(card).findByRole('option', { name: /Claude Sonnet 5\.5/ })
    expect(model.value).toBe('claude-opus-5-5')
    fireEvent.change(model, { target: { value: 'claude-sonnet-5-5' } })
    await act(async () => {
      fireEvent.click(within(card).getByRole('button', { name: 'Save' }))
    })
    expect(calls.find((c) => c.method === 'PUT')?.body).toEqual({ provider: 'anthropic', model: 'claude-sonnet-5-5' })
  })

  it('a rejected key shows a plain message; check reports the result', async () => {
    renderPage()
    const card = await aiCard()
    const key = (await within(card).findByLabelText('API key')) as HTMLInputElement
    expect(key.type).toBe('password')
    expect(key.value).toBe('')
    fireEvent.change(key, { target: { value: 'sk-ant-good' } })
    await act(async () => {
      fireEvent.click(within(card).getByRole('button', { name: 'Check' }))
    })
    expect(within(card).getByRole('status').textContent).toContain('The key works')
    fireEvent.change(key, { target: { value: 'sk-ant-bad' } })
    await act(async () => {
      fireEvent.click(within(card).getByRole('button', { name: 'Save' }))
    })
    expect(await within(card).findByText('Anthropic didn’t accept this key')).toBeTruthy()
  })

  it('a key from .env is locked: no key field, provider not sent', async () => {
    ai = { ...ai, source: 'env', api_key_source: 'env' }
    renderPage()
    const card = await aiCard()
    expect(await within(card).findByText(/can’t be changed here/)).toBeTruthy()
    expect(within(card).queryByLabelText('API key')).toBeNull()
    await act(async () => {
      fireEvent.click(within(card).getByRole('button', { name: 'Save' }))
    })
    expect(calls.find((c) => c.method === 'PUT')?.body).toEqual({ model: 'claude-opus-5-5' })
  })

  it('members do not see household or AI settings; the guide button opens the guide', async () => {
    me = { ...me, role: 'MEMBER' }
    renderPage()
    await screen.findByRole('heading', { name: 'Appearance' })
    expect(screen.queryByRole('heading', { name: 'AI agent' })).toBeNull()
    expect(screen.queryByRole('heading', { name: 'Household budget' })).toBeNull()
    const opened = vi.fn()
    window.addEventListener(GUIDE_OPEN, opened)
    fireEvent.click(screen.getByRole('button', { name: 'Open the guide' }))
    expect(opened).toHaveBeenCalled()
    window.removeEventListener(GUIDE_OPEN, opened)
  })
})
