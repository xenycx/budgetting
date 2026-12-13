// Agent drawer state, kept at module level (like toasts / prefs) so the chat, staged cards and a
// running stream survive the drawer closing and AppShell remounting on navigation.
import { useSyncExternalStore } from 'react'
import { ApiError } from '../api/client'
import {
  confirmGroup,
  listActions,
  notifyLedgerChanged,
  rejectAction,
  rejectGroup,
  sendMessage,
  undoGroup,
  type AgentAction,
  type Extracted,
  type GroupResult,
  type HistoryTurn,
} from '../api/agent'
import { getCalendarStatus, getEvent, type CalendarStatus } from '../api/calendar'
import { listCategories, type Category } from '../api/ledger'

export interface ToolChip {
  name: string
  result_summary: string
  is_error?: boolean
}

export interface Turn {
  id: string
  role: 'user' | 'assistant'
  text: string
  images?: { name: string; url: string }[]
  tools?: ToolChip[]
  extracted?: Extracted
  actionIds?: string[]
  /** Error code (SSE `error` event or a failed request). */
  error?: string
  streaming?: boolean
  restored?: boolean
}

export type GroupPhase = 'idle' | 'busy' | 'undo' | 'closed' | 'undone' | 'rejected'

export interface GroupUi {
  phase: GroupPhase
  /** epoch ms while phase = undo */
  undoUntil?: number
  /** html_link per calendar action id */
  links?: Record<string, string>
  error?: string
}

export interface AgentState {
  turns: Turn[]
  actions: Record<string, AgentAction>
  groups: Record<string, GroupUi>
  streaming: boolean
  categories: Category[]
  calendar: CalendarStatus | null
}

let state: AgentState = { turns: [], actions: {}, groups: {}, streaming: false, categories: [], calendar: null }
const listeners = new Set<() => void>()
let initialized = false
let controller: AbortController | null = null
let seq = 0
const timers = new Map<string, number>()

function set(patch: Partial<AgentState> | ((s: AgentState) => Partial<AgentState>)) {
  state = { ...state, ...(typeof patch === 'function' ? patch(state) : patch) }
  listeners.forEach((l) => l())
}
const id = () => `t${Date.now().toString(36)}${(seq++).toString(36)}`

function patchTurn(turnId: string, fn: (t: Turn) => Turn) {
  set((s) => ({ turns: s.turns.map((t) => (t.id === turnId ? fn(t) : t)) }))
}

function mergeActions(list: AgentAction[]) {
  set((s) => {
    const actions = { ...s.actions }
    for (const a of list) actions[a.id] = a
    return { actions }
  })
}

function setGroup(groupId: string, g: Partial<GroupUi>) {
  set((s) => ({ groups: { ...s.groups, [groupId]: { ...(s.groups[groupId] ?? { phase: 'idle' }), ...g } } }))
}

export function errorCode(e: unknown): string {
  if (e instanceof ApiError) return e.code
  if (e instanceof TypeError) return 'network'
  return 'unknown'
}

/** First open: restore staged actions after a reload, load categories + calendar status. All failures are silent. */
export function initAgent() {
  if (initialized) return
  initialized = true
  listCategories()
    .then((categories) => set({ categories }))
    .catch(() => undefined)
  getCalendarStatus()
    .then((calendar) => set({ calendar }))
    .catch(() => undefined)
  listActions('staged')
    .then((items) => {
      if (!items?.length) return
      const known = new Set(Object.keys(state.actions))
      const fresh = items.filter((a) => !known.has(a.id)).sort((a, b) => (a.group_id === b.group_id ? a.seq - b.seq : a.created_at.localeCompare(b.created_at)))
      if (!fresh.length) return
      mergeActions(fresh)
      set((s) => ({ turns: [{ id: id(), role: 'assistant', text: '', restored: true, actionIds: fresh.map((a) => a.id) }, ...s.turns] }))
    })
    .catch(() => undefined)
}

function history(): HistoryTurn[] {
  return state.turns
    .filter((t) => !t.restored && !t.error && t.text.trim())
    .map((t) => ({ role: t.role, content: t.text.slice(0, 8000) }))
}

export async function send(text: string, images: File[], locale: 'ka' | 'en') {
  if (state.streaming) return
  const hist = history()
  const user: Turn = { id: id(), role: 'user', text, images: images.map((f) => ({ name: f.name, url: URL.createObjectURL(f) })) }
  const reply: Turn = { id: id(), role: 'assistant', text: '', streaming: true, tools: [], actionIds: [] }
  set((s) => ({ turns: [...s.turns, user, reply], streaming: true }))
  controller = new AbortController()
  try {
    await sendMessage(
      { text, images, locale, history: hist },
      (ev) => {
        switch (ev.type) {
          case 'delta':
            patchTurn(reply.id, (t) => ({ ...t, text: t.text + ev.text }))
            break
          case 'tool':
            patchTurn(reply.id, (t) => ({ ...t, tools: [...(t.tools ?? []), { name: ev.name, result_summary: ev.result_summary, is_error: ev.is_error }] }))
            break
          case 'extracted':
            patchTurn(reply.id, (t) => ({ ...t, extracted: ev.data }))
            break
          case 'staged':
            mergeActions([ev.action])
            patchTurn(reply.id, (t) => ({ ...t, actionIds: [...(t.actionIds ?? []), ev.action.id] }))
            break
          case 'error':
            patchTurn(reply.id, (t) => ({ ...t, error: ev.code }))
            break
          case 'done':
            patchTurn(reply.id, (t) => ({ ...t, streaming: false }))
            break
        }
      },
      controller.signal,
    )
  } catch (e) {
    if (!(e instanceof DOMException && e.name === 'AbortError')) patchTurn(reply.id, (t) => ({ ...t, error: errorCode(e) }))
  } finally {
    controller = null
    patchTurn(reply.id, (t) => ({ ...t, streaming: false }))
    set({ streaming: false })
  }
}

export function stop() {
  controller?.abort()
}

export function reset() {
  stop()
  for (const t of state.turns) t.images?.forEach((i) => URL.revokeObjectURL(i.url))
  timers.forEach((h) => window.clearTimeout(h))
  timers.clear()
  set({ turns: [], groups: {} })
}

function applyResult(r: GroupResult) {
  mergeActions(r.actions)
}

async function fetchLinks(groupId: string, actions: AgentAction[]) {
  const links: Record<string, string> = {}
  await Promise.all(
    actions
      .filter((a) => a.tool.endsWith('CalendarEvent') && a.tool !== 'deleteCalendarEvent' && a.result?.event_id)
      .map((a) =>
        getEvent(a.result!.event_id!)
          .then((ev) => {
            if (ev.html_link) links[a.id] = ev.html_link
          })
          .catch(() => undefined),
      ),
  )
  if (Object.keys(links).length) setGroup(groupId, { links: { ...(state.groups[groupId]?.links ?? {}), ...links } })
}

/** Confirms every staged action of the group. Returns the number confirmed and the undo deadline. */
export async function confirm(groupId: string): Promise<{ count: number; undoUntil: number }> {
  setGroup(groupId, { phase: 'busy', error: undefined })
  try {
    const r = await confirmGroup(groupId)
    applyResult(r)
    const until = r.undo_until ? Date.parse(r.undo_until) : Date.now() + 5000
    const undoUntil = Number.isFinite(until) ? until : Date.now() + 5000
    setGroup(groupId, { phase: 'undo', undoUntil })
    window.clearTimeout(timers.get(groupId))
    timers.set(
      groupId,
      window.setTimeout(() => {
        if (state.groups[groupId]?.phase === 'undo') setGroup(groupId, { phase: 'closed' })
      }, Math.max(0, undoUntil - Date.now())),
    )
    notifyLedgerChanged('agent')
    void fetchLinks(groupId, r.actions)
    return { count: r.actions.filter((a) => a.status === 'confirmed').length, undoUntil }
  } catch (e) {
    setGroup(groupId, { phase: 'idle', error: errorCode(e) })
    // A failed confirm changes statuses (failed / expired): reload the group's rows.
    listActions()
      .then((items) => mergeActions(items.filter((a) => a.group_id === groupId)))
      .catch(() => undefined)
    throw e
  }
}

export async function undo(groupId: string) {
  try {
    const r = await undoGroup(groupId)
    applyResult(r)
    window.clearTimeout(timers.get(groupId))
    setGroup(groupId, { phase: 'undone', error: undefined })
    notifyLedgerChanged('agent')
  } catch (e) {
    const code = errorCode(e)
    setGroup(groupId, code === 'undo_window_closed' || code === 'action_not_confirmed' ? { phase: 'closed', error: code } : { error: code })
    throw e
  }
}

export async function reject(groupId: string) {
  setGroup(groupId, { phase: 'busy', error: undefined })
  try {
    applyResult(await rejectGroup(groupId))
    setGroup(groupId, { phase: 'rejected' })
  } catch (e) {
    setGroup(groupId, { phase: 'idle', error: errorCode(e) })
    throw e
  }
}

/** Rejects one card inside a multi-action group. */
export async function rejectOne(actionId: string, groupId: string) {
  try {
    applyResult(await rejectAction(actionId))
    const staged = Object.values(state.actions).filter((a) => a.group_id === groupId && a.status === 'staged')
    if (!staged.length) setGroup(groupId, { phase: 'rejected' })
  } catch (e) {
    setGroup(groupId, { error: errorCode(e) })
  }
}

function subscribe(l: () => void) {
  listeners.add(l)
  return () => listeners.delete(l)
}
const snapshot = () => state

export function useAgentState(): AgentState {
  return useSyncExternalStore(subscribe, snapshot, snapshot)
}

/** Test hook: back to an empty store. */
export function __resetAgentStore() {
  reset()
  initialized = false
  state = { turns: [], actions: {}, groups: {}, streaming: false, categories: [], calendar: null }
}
