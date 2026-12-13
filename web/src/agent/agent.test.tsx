// Agent drawer: send over SSE → staged expense + calendar event → confirm the group → undo; PDF rejection.
import { act, cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { afterEach, beforeAll, beforeEach, describe, expect, it, vi } from 'vitest'
import type { AgentAction } from '../api/agent'
import { ToastHost } from '../design'
import { I18nProvider } from '../i18n'
import { AgentDrawer } from '.'
import { __resetAgentStore } from './store'

const action = (id: string, seq: number, tool: string, params: AgentAction['params'], status: AgentAction['status'] = 'staged'): AgentAction => ({
  id,
  group_id: 'g1',
  seq,
  tool,
  params,
  status,
  summary_ka: '',
  summary_en: `${tool} summary`,
  result: status === 'confirmed' ? (tool === 'createCalendarEvent' ? { event_id: 'ev1' } : { transaction_id: 'tx1' }) : null,
  created_at: '2026-12-13T10:00:00Z',
  expires_at: '2026-12-13T10:30:00Z',
  confirmed_at: null,
  undo_until: null,
})
const exp = (s?: AgentAction['status']) => action('a1', 1, 'createTransaction', { ref: 'e1', kind: 'expense', amount_minor: 4500, currency: 'GEL', category: 'entertainment', merchant: 'Tbilisi Concert Hall', occurred_at: '2026-12-13' }, s)
const cal = (s?: AgentAction['status']) => action('a2', 2, 'createCalendarEvent', { summary: 'Jazz night', start: '2026-12-20T20:00:00+04:00', end: '2026-12-20T22:00:00+04:00', location: 'Rustaveli Ave', link_transaction_ref: 'e1' }, s)

const calls: { method: string; url: string; body?: unknown }[] = []

function sse(frames: string[]) {
  const bytes = new TextEncoder().encode(frames.join(''))
  return new Response(new ReadableStream({ start: (c) => (c.enqueue(bytes), c.close()) }), { status: 200, headers: { 'Content-Type': 'text/event-stream' } })
}

beforeAll(() => {
  if (!window.matchMedia)
    window.matchMedia = ((q: string) => ({ matches: false, media: q, onchange: null, addEventListener() {}, removeEventListener() {}, addListener() {}, removeListener() {}, dispatchEvent: () => false })) as unknown as typeof window.matchMedia
  URL.createObjectURL = () => 'blob:x'
  URL.revokeObjectURL = () => undefined
  vi.stubGlobal('fetch', async (input: RequestInfo, init?: RequestInit) => {
    const url = String(input)
    const method = init?.method ?? 'GET'
    calls.push({ method, url, body: typeof init?.body === 'string' ? JSON.parse(init.body) : undefined })
    const j = (b: unknown, status = 200) => new Response(JSON.stringify(b), { status, headers: { 'Content-Type': 'application/json' } })
    if (url.includes('/api/categories')) return j({ items: [{ id: 'c', slug: 'entertainment', color_slot: 5, name_ka: 'გართობა', name_en: 'Entertainment' }] })
    if (url.includes('/api/calendar/status')) return j({ connected: true, watching: false, push_available: false, last_synced_at: null, fake: true })
    if (url.includes('/api/agent/actions')) return j({ items: [] })
    if (url.endsWith('/api/agent/messages'))
      return sse([
        ': ping\n\n',
        'event: delta\ndata: {"text":"Two changes are ready."}\n\n',
        `event: staged\ndata: ${JSON.stringify({ action: exp() })}\n\n`,
        `event: staged\ndata: ${JSON.stringify({ action: cal() })}\n\n`,
        'event: done\ndata: {"stop_reason":"end_turn","group_id":"g1","staged":2}\n\n',
      ])
    if (url.endsWith('/api/agent/groups/g1/confirm')) return j({ group_id: 'g1', actions: [exp('confirmed'), cal('confirmed')], undo_until: new Date(Date.now() + 5000).toISOString() })
    if (url.endsWith('/api/agent/groups/g1/undo')) return j({ group_id: 'g1', actions: [exp('undone'), cal('undone')], undo_until: null })
    if (url.includes('/api/calendar/events/ev1')) return j({ id: 'ev1', html_link: 'https://calendar.google.com/event?eid=x' })
    return j({ error: { code: 'not_found', message: 'nf' } }, 404)
  })
})
beforeEach(() => {
  calls.length = 0
  __resetAgentStore()
})
afterEach(cleanup)

const renderDrawer = (locale: 'en' | 'ka' = 'en') =>
  render(
    <I18nProvider initial={locale}>
      <AgentDrawer open onClose={() => undefined} />
      <ToastHost />
    </I18nProvider>,
  )

describe('AgentDrawer', () => {
  it('streams a reply, confirms the staged group and undoes it', async () => {
    renderDrawer()
    const box = await screen.findByRole('textbox', { name: 'Message to the agent' })
    fireEvent.change(box, { target: { value: 'I paid 45 for a concert ticket' } })
    await act(async () => {
      fireEvent.keyDown(box, { key: 'Enter' })
    })
    expect(await screen.findByText('Two changes are ready.')).toBeTruthy()
    expect(screen.getByText('2 actions staged. Nothing changes until you confirm.')).toBeTruthy()
    expect(screen.getByText('Tbilisi Concert Hall')).toBeTruthy()
    expect(screen.getByText('Entertainment')).toBeTruthy()
    expect(screen.getByText('this expense')).toBeTruthy()
    const sent = calls.find((c) => c.url.endsWith('/api/agent/messages'))!
    expect(sent.body).toMatchObject({ text: 'I paid 45 for a concert ticket', locale: 'en' })

    await act(async () => {
      fireEvent.click(screen.getByRole('button', { name: 'Confirm both' }))
    })
    expect(calls.some((c) => c.method === 'POST' && c.url.endsWith('/groups/g1/confirm'))).toBe(true)
    expect(await screen.findByText('Done. You can undo for 5 seconds.')).toBeTruthy()
    expect(await screen.findByRole('link', { name: /Open in Google Calendar/ })).toBeTruthy()

    const undoBtns = screen.getAllByRole('button', { name: 'Undo' })
    await act(async () => {
      fireEvent.click(undoBtns[0])
    })
    await waitFor(() => expect(calls.some((c) => c.url.endsWith('/groups/g1/undo'))).toBe(true))
    expect((await screen.findAllByText('Undone. The changes were reversed.')).length).toBeGreaterThan(0)
  })

  it('rejects PDFs with a clear message and sends nothing', async () => {
    const { container } = renderDrawer()
    const input = container.ownerDocument.querySelector('input[type=file]') as HTMLInputElement
    const pdf = new File(['%PDF-1.4'], 'ticket.pdf', { type: 'application/pdf' })
    fireEvent.change(input, { target: { files: [pdf] } })
    expect(await screen.findByText(/PDFs aren’t supported yet/)).toBeTruthy()
    expect(calls.some((c) => c.url.endsWith('/api/agent/messages'))).toBe(false)
  })

  it('renders in Georgian', async () => {
    renderDrawer('ka')
    expect(await screen.findByRole('dialog')).toBeTruthy()
    expect(document.body.textContent).toMatch(/[ა-ჰ]/)
  })
})
