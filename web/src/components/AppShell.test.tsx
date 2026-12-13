import { act, cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { afterEach, beforeAll, describe, expect, it, vi } from 'vitest'
import { MemoryRouter } from 'react-router-dom'
import { SessionProvider } from '../app/session'
import { Modal } from '../design'
import { I18nProvider } from '../i18n'
import { AppShell } from '.'

const me = { id: '1', email: 'nino@example.com', name: 'Nino Beridze', role: 'ADMIN', locale: 'en', avatar_url: '' }
let prefs = { theme: 'obsidian', chart: { metric: 'daily', type: 'area' }, widgets: { hero: true, budget: true, recent: true, upcoming: true }, locale: 'en', display_currency: 'GEL', updated_at: '' }
const puts: unknown[] = []

beforeAll(() => {
  if (!window.matchMedia)
    window.matchMedia = ((q: string) => ({ matches: false, media: q, onchange: null, addEventListener() {}, removeEventListener() {}, addListener() {}, removeListener() {}, dispatchEvent: () => false })) as unknown as typeof window.matchMedia
  vi.stubGlobal('fetch', async (input: RequestInfo, init?: RequestInit) => {
    const url = String(input)
    const j = (b: unknown) => new Response(JSON.stringify(b), { status: 200, headers: { 'Content-Type': 'application/json' } })
    if (url.includes('/api/setup/status')) return j({ needs_setup: false, household_configured: true, fake_google: true, google: {}, ai: {} })
    if (url.includes('/api/me')) return j(me)
    if (url.includes('/api/preferences')) {
      if (init?.method === 'PUT') {
        puts.push(JSON.parse(String(init.body)))
        prefs = { ...JSON.parse(String(init.body)), updated_at: '' }
      }
      return j(prefs)
    }
    return new Response('{}', { status: 404 })
  })
})
afterEach(cleanup)

function renderShell() {
  return render(
    <I18nProvider initial="en">
      <MemoryRouter>
        <SessionProvider>
          <AppShell toolbar={<span>toolbar-slot</span>}>
            <p>page-body</p>
          </AppShell>
        </SessionProvider>
      </MemoryRouter>
    </I18nProvider>,
  )
}

describe('AppShell', () => {
  it('renders nav, admin link, toolbar and body', async () => {
    renderShell()
    expect(await screen.findByText('page-body')).toBeTruthy()
    expect(screen.getByText('toolbar-slot')).toBeTruthy()
    expect(screen.getByRole('link', { name: 'Dashboard' })).toBeTruthy()
    expect(screen.getByRole('link', { name: 'Budgets' })).toBeTruthy()
    await waitFor(() => expect(screen.getByRole('link', { name: 'Members' }).getAttribute('href')).toBe('/setup?tab=members'))
  })

  it('Ctrl+K and the Ask button open the agent drawer', async () => {
    renderShell()
    await screen.findByText('page-body')
    expect(screen.queryByRole('dialog')).toBeNull()
    fireEvent.keyDown(window, { key: 'k', ctrlKey: true })
    expect(await screen.findByRole('dialog')).toBeTruthy()
    fireEvent.keyDown(document, { key: 'Escape' })
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull())
    fireEvent.click(screen.getByRole('button', { name: 'Open the agent' }))
    expect(await screen.findByRole('dialog')).toBeTruthy()
  })

  it('user menu opens with sign out; currency toggle PUTs preferences', async () => {
    renderShell()
    await screen.findByText('page-body')
    fireEvent.click(await screen.findByRole('button', { name: 'Account menu' }))
    expect(screen.getByRole('menuitem', { name: /Sign out/ })).toBeTruthy()
    await act(async () => {
      fireEvent.click(screen.getAllByRole('radio', { name: /USD/ })[0])
    })
    await waitFor(() => expect(puts.some((p) => (p as { display_currency: string }).display_currency === 'USD')).toBe(true))
    expect(Object.keys(puts[0] as object).sort()).toEqual(['chart', 'display_currency', 'locale', 'theme', 'widgets'])
  })
})

describe('Modal', () => {
  it('unmounts after closing', async () => {
    const ui = (open: boolean) => (
      <I18nProvider initial="en">
        <Modal open={open} onClose={() => {}} title="Add entry">
          <input aria-label="amount" />
        </Modal>
      </I18nProvider>
    )
    const r = render(ui(true))
    expect(screen.getByRole('dialog', { name: 'Add entry' })).toBeTruthy()
    r.rerender(ui(false))
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull())
  })
})
