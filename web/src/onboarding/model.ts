// First-run guide: which steps a user sees, which are already done (derived from real data, so
// progress survives reloads and work done elsewhere counts), and sensible defaults for the forms.
import { parseAmount } from '../design/money'
import type { Currency } from '../api/ledger'

export type StepId = 'balance' | 'salary' | 'bills' | 'budgets' | 'sms' | 'family' | 'calendar'

export interface GuideFacts {
  role: 'ADMIN' | 'MEMBER'
  openingBalanceMinor: number | null
  incomeRules: number
  bills: number
  /** Σ limits of the current month's category budgets. */
  budgetLimitMinor: number
  /** Members + pending invitations, the admin included. */
  people: number
  calendarConnected: boolean
  /** An SMS import key exists and the phone has sent at least one message. */
  smsReceived?: boolean
}

export interface GuideStep {
  id: StepId
  done: boolean
}

const ADMIN_STEPS: StepId[] = ['balance', 'salary', 'bills', 'budgets', 'sms', 'family', 'calendar']
// Members join a household the admin already set up: their own salary, their phone's SMS and calendar.
const MEMBER_STEPS: StepId[] = ['salary', 'sms', 'calendar']

export function buildSteps(f: GuideFacts): GuideStep[] {
  const done: Record<StepId, boolean> = {
    balance: f.openingBalanceMinor != null && f.openingBalanceMinor !== 0,
    salary: f.incomeRules > 0,
    bills: f.bills > 0,
    budgets: f.budgetLimitMinor > 0,
    family: f.people > 1,
    sms: !!f.smsReceived,
    calendar: f.calendarConnected,
  }
  return (f.role === 'ADMIN' ? ADMIN_STEPS : MEMBER_STEPS).map((id) => ({ id, done: done[id] }))
}

export function progress(steps: GuideStep[]): { done: number; total: number; pct: number } {
  const done = steps.filter((s) => s.done).length
  return { done, total: steps.length, pct: steps.length ? Math.round((done * 100) / steps.length) : 100 }
}

/** The first step still to do (or the last one when all are done). */
export function firstOpen(steps: GuideStep[]): number {
  const i = steps.findIndex((s) => !s.done)
  return i < 0 ? Math.max(0, steps.length - 1) : i
}

/** Suggested monthly limits in GEL tetri for a household, by category slug. */
export const BUDGET_SUGGESTIONS: Record<string, number> = {
  groceries: 60000,
  utilities: 30000,
  transport: 15000,
  dining: 20000,
  tickets: 10000,
  health: 10000,
}

export function suggestedLimit(slug: string): number {
  return BUDGET_SUGGESTIONS[slug] ?? 10000
}

/** Common Georgian household bills offered as one-tap presets. */
export const BILL_PRESETS = ['rent', 'electricity', 'gas', 'water', 'internet', 'phone'] as const
export type BillPreset = (typeof BILL_PRESETS)[number]

export interface BillRow {
  /** Set for a bill that is already saved. */
  id?: string
  name: string
  amount: string
  /** Default GEL. */
  currency?: Currency
  day: string
}

export interface ParsedBill {
  id?: string
  name: string
  amount_minor: number
  currency: Currency
  due_day: number
}

/**
 * Validates the bill rows of the guide. Fully empty rows are ignored; a row with any value needs
 * a name, an amount > 0 and a day 1–31. Returns bills to save and per-row errors.
 */
export function parseBills(rows: BillRow[]): { bills: ParsedBill[]; errors: Record<number, 'name' | 'amount' | 'day'> } {
  const bills: ParsedBill[] = []
  const errors: Record<number, 'name' | 'amount' | 'day'> = {}
  rows.forEach((r, i) => {
    const name = r.name.trim()
    if (!name && !r.amount.trim() && !r.day.trim()) return
    const amount = parseAmount(r.amount)
    const day = Number(r.day)
    if (!name) errors[i] = 'name'
    else if (amount == null || amount <= 0) errors[i] = 'amount'
    else if (!Number.isInteger(day) || day < 1 || day > 31) errors[i] = 'day'
    else bills.push({ ...(r.id ? { id: r.id } : {}), name: name.slice(0, 120), amount_minor: amount, currency: r.currency ?? 'GEL', due_day: day })
  })
  return { bills, errors }
}

export interface SavedBill {
  id: string
  name: string
  amount_minor: number
  currency: Currency
  due_day: number
}

/**
 * What saving the bills step does: create rows without an id, update saved bills whose values
 * changed, and delete saved bills that are no longer in the list (removed or cleared).
 */
export function planBills(parsed: ParsedBill[], saved: SavedBill[]) {
  const create = parsed.filter((b) => !b.id).map(({ id: _id, ...b }) => b)
  const update: { id: string; patch: Omit<ParsedBill, 'id'> }[] = []
  for (const b of parsed) {
    if (!b.id) continue
    const was = saved.find((x) => x.id === b.id)
    if (!was) continue
    if (was.name !== b.name || was.amount_minor !== b.amount_minor || was.currency !== b.currency || was.due_day !== b.due_day)
      update.push({ id: b.id, patch: { name: b.name, amount_minor: b.amount_minor, currency: b.currency, due_day: b.due_day } })
  }
  const kept = new Set(parsed.map((b) => b.id).filter(Boolean))
  const remove = saved.filter((x) => !kept.has(x.id)).map((x) => x.id)
  return { create, update, remove }
}

/** Day-of-month input → 1..31 or null. */
export function parseDay(v: string): number | null {
  const d = Number(v.trim())
  return Number.isInteger(d) && d >= 1 && d <= 31 ? d : null
}
