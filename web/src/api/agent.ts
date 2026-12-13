// AI agent API (docs/api/agent.md): chat over SSE + staged actions. Owner: A10.
// POST /api/agent/messages streams text/event-stream, so EventSource (GET only) can't be used:
// the body is read with fetch + TextDecoder and parsed here.
import { ApiError, get, post, type ApiErrorBody } from './client'
import { qs, type Currency } from './ledger'

export type ActionStatus = 'staged' | 'confirming' | 'confirmed' | 'undone' | 'rejected' | 'expired' | 'failed'
export type ToolName =
  | 'queryBudgetSummary'
  | 'listCalendarEvents'
  | 'createTransaction'
  | 'updateTransaction'
  | 'deleteTransaction'
  | 'createCalendarEvent'
  | 'updateCalendarEvent'
  | 'deleteCalendarEvent'

/** Server-validated tool params (union of every tool's fields). */
export interface ActionParams {
  ref?: string
  kind?: 'expense' | 'income'
  amount_minor?: number
  currency?: Currency
  category?: string
  merchant?: string
  note?: string
  occurred_at?: string
  scope?: 'personal' | 'household'
  transaction_id?: string
  event_id?: string
  summary?: string
  start?: string
  end?: string
  all_day?: boolean
  description?: string
  location?: string
  link_transaction_ref?: string
}

export interface AgentAction {
  id: string
  group_id: string
  seq: number
  tool: ToolName | (string & {})
  params: ActionParams
  status: ActionStatus
  summary_ka: string
  summary_en: string
  result: { transaction_id?: string; event_id?: string; restored_event_id?: string } | null
  error?: string
  created_at: string
  expires_at: string
  confirmed_at: string | null
  undo_until: string | null
}

export interface GroupResult {
  group_id: string
  actions: AgentAction[]
  undo_until: string | null
}

export interface Extracted {
  amount_minor: number
  currency: Currency
  merchant: string
  category: string
  transaction_date: string
  is_event_ticket: boolean
  event_title: string | null
  event_start_date_time: string | null
  event_end_date_time: string | null
  location: string | null
}

export type AgentEvent =
  | { type: 'delta'; text: string }
  | { type: 'tool'; name: string; read_only: boolean; result_summary: string; is_error?: boolean }
  | { type: 'extracted'; data: Extracted }
  | { type: 'staged'; action: AgentAction }
  | { type: 'error'; code: string; message: string }
  | { type: 'done'; stop_reason: string; group_id: string | null; staged: number }

export interface HistoryTurn {
  role: 'user' | 'assistant'
  content: string
}

export interface SendInput {
  text: string
  history?: HistoryTurn[]
  locale?: 'ka' | 'en'
  images?: File[]
}

export const AGENT_LIMITS = { images: 4, imageBytes: 5 * 1024 * 1024, text: 4000, history: 20 } as const
export const IMAGE_TYPES = ['image/jpeg', 'image/png', 'image/webp', 'image/gif'] as const

// ── SSE parsing ──────────────────────────────────────────────────────────

/** Incremental SSE frame parser: push decoded text, get complete events back. Comment lines (":") are skipped. */
export class SSEParser {
  private buf = ''

  push(text: string): { event: string; data: string }[] {
    this.buf += text.replace(/\r\n?/g, '\n')
    const out: { event: string; data: string }[] = []
    let idx: number
    while ((idx = this.buf.indexOf('\n\n')) >= 0) {
      const frame = this.buf.slice(0, idx)
      this.buf = this.buf.slice(idx + 2)
      let event = 'message'
      const data: string[] = []
      for (const line of frame.split('\n')) {
        if (!line || line.startsWith(':')) continue
        const colon = line.indexOf(':')
        const field = colon < 0 ? line : line.slice(0, colon)
        let value = colon < 0 ? '' : line.slice(colon + 1)
        if (value.startsWith(' ')) value = value.slice(1)
        if (field === 'event') event = value
        else if (field === 'data') data.push(value)
      }
      if (data.length) out.push({ event, data: data.join('\n') })
    }
    return out
  }
}

/** Maps one SSE frame to a typed event (unknown events → null). */
export function toAgentEvent(frame: { event: string; data: string }): AgentEvent | null {
  let d: Record<string, unknown>
  try {
    d = JSON.parse(frame.data)
  } catch {
    return null
  }
  switch (frame.event) {
    case 'delta':
      return { type: 'delta', text: String(d.text ?? '') }
    case 'tool':
      return { type: 'tool', name: String(d.name ?? ''), read_only: d.read_only !== false, result_summary: String(d.result_summary ?? ''), is_error: !!d.is_error }
    case 'extracted':
      return { type: 'extracted', data: d as unknown as Extracted }
    case 'staged':
      return d.action ? { type: 'staged', action: d.action as AgentAction } : null
    case 'error':
      return { type: 'error', code: String(d.code ?? 'ai_error'), message: String(d.message ?? '') }
    case 'done':
      return { type: 'done', stop_reason: String(d.stop_reason ?? ''), group_id: (d.group_id as string | null) ?? null, staged: Number(d.staged ?? 0) }
  }
  return null
}

/** Reads a byte stream as SSE (UTF-8 decoded in streaming mode, so split Georgian characters survive). */
export async function readSSE(body: ReadableStream<Uint8Array>, onEvent: (e: AgentEvent) => void): Promise<void> {
  const reader = body.getReader()
  const decoder = new TextDecoder('utf-8')
  const parser = new SSEParser()
  for (;;) {
    const { value, done } = await reader.read()
    const text = done ? decoder.decode() : decoder.decode(value, { stream: true })
    for (const f of parser.push(done ? text + '\n\n' : text)) {
      const ev = toAgentEvent(f)
      if (ev) onEvent(ev)
    }
    if (done) break
  }
}

function csrfToken(): string {
  // client.ts keeps its reader private; same cookie, same rule.
  const m = document.cookie.match(/(?:^|;\s*)csrf_token=([^;]+)/)
  return m ? decodeURIComponent(m[1]) : ''
}

/**
 * POST /api/agent/messages and stream the reply. Errors before the stream starts (422, 409
 * ai_not_configured, 401/403) are thrown as ApiError; stream failures arrive as `error` events.
 */
export async function sendMessage(input: SendInput, onEvent: (e: AgentEvent) => void, signal?: AbortSignal): Promise<void> {
  const headers: Record<string, string> = { Accept: 'text/event-stream', 'X-CSRF-Token': csrfToken() }
  let body: BodyInit
  const history = (input.history ?? []).slice(-AGENT_LIMITS.history)
  if (input.images?.length) {
    const fd = new FormData()
    fd.append('text', input.text)
    if (input.locale) fd.append('locale', input.locale)
    if (history.length) fd.append('history', JSON.stringify(history))
    for (const f of input.images) fd.append('image', f, f.name || 'image')
    body = fd
  } else {
    headers['Content-Type'] = 'application/json'
    body = JSON.stringify({ text: input.text, locale: input.locale, ...(history.length ? { history } : {}) })
  }
  const res = await fetch('/api/agent/messages', { method: 'POST', headers, body, credentials: 'same-origin', signal })
  const type = res.headers.get('Content-Type') ?? ''
  if (!res.ok || !type.includes('text/event-stream')) {
    let err: ApiErrorBody = { code: 'http_' + res.status, message: res.statusText }
    try {
      const j = await res.json()
      if (j?.error) err = j.error
    } catch {
      /* not JSON */
    }
    throw new ApiError(res.status, err)
  }
  if (!res.body) throw new ApiError(500, { code: 'stream', message: 'no body' })
  await readSSE(res.body, onEvent)
}

// ── Actions ──────────────────────────────────────────────────────────────
export const listActions = (status?: ActionStatus) => get<{ items: AgentAction[] }>('/api/agent/actions' + qs({ status })).then((r) => r.items)
export const confirmAction = (id: string) => post<GroupResult>(`/api/agent/actions/${id}/confirm`)
export const rejectAction = (id: string) => post<GroupResult>(`/api/agent/actions/${id}/reject`)
export const undoAction = (id: string) => post<GroupResult>(`/api/agent/actions/${id}/undo`)
export const confirmGroup = (groupId: string) => post<GroupResult>(`/api/agent/groups/${groupId}/confirm`)
export const rejectGroup = (groupId: string) => post<GroupResult>(`/api/agent/groups/${groupId}/reject`)
export const undoGroup = (groupId: string) => post<GroupResult>(`/api/agent/groups/${groupId}/undo`)

/** Fired on window after the agent (or a page) changed ledger data, so open pages can refetch. */
export const LEDGER_CHANGED = 'budgetting:ledger-changed'
export function notifyLedgerChanged(source = 'agent') {
  if (typeof window !== 'undefined') window.dispatchEvent(new CustomEvent(LEDGER_CHANGED, { detail: { source } }))
}
