// Savings goals API (docs/api/goals.md). Household-wide, money in the goal's own currency. Owner: A10.
import { get, patch, post } from './client'
import { qs, type Currency } from './ledger'

export type GoalStatus = 'on_track' | 'behind' | 'done'

export interface Goal {
  id: string
  name: string
  target_minor: number
  saved_minor: number
  currency: Currency
  target_date: string | null
  color_slot: number
  archived: boolean
  pct: number
  remaining_minor: number
  months_left: number | null
  monthly_needed_minor: number | null
  status: GoalStatus
  created_at: string
}

export interface GoalInput {
  name?: string
  target_minor?: number
  currency?: Currency
  target_date?: string | null
  color_slot?: number
  archived?: boolean
}

export interface Contribution {
  id: string
  goal_id: string
  user_id: string
  amount_minor: number
  currency: Currency
  note: string
  created_at: string
}

export const listGoals = (q: { include_archived?: boolean } = {}) => get<{ items: Goal[] }>('/api/goals' + qs(q)).then((r) => r.items)
export const createGoal = (body: GoalInput & { name: string; target_minor: number }) => post<Goal>('/api/goals', body)
export const updateGoal = (id: string, body: GoalInput) => patch<Goal>(`/api/goals/${id}`, body)
export const listContributions = (id: string, limit = 50) => get<{ items: Contribution[] }>(`/api/goals/${id}/contributions` + qs({ limit })).then((r) => r.items)
/** Negative amount = withdrawal (422 when it exceeds the saved amount). */
export const contribute = (id: string, body: { amount_minor: number; note?: string }) =>
  post<{ contribution: Contribution; goal: Goal }>(`/api/goals/${id}/contributions`, body)
