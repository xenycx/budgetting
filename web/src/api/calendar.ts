// Google Calendar proxy (docs/api/calendar.md). Owner: A10.
import { get } from './client'
import { qs } from './ledger'

export interface CalendarStatus {
  connected: boolean
  watching: boolean
  push_available: boolean
  last_synced_at: string | null
  fake: boolean
}

export interface CalendarEvent {
  id: string
  calendar_id: string
  summary: string
  description: string
  location: string
  start: string
  end: string
  all_day: boolean
  transaction_id: string | null
  html_link: string
  etag: string
  status: 'confirmed' | 'tentative'
}

export const getCalendarStatus = () => get<CalendarStatus>('/api/calendar/status')
export const listEvents = (q: { from?: string; to?: string; transaction_id?: string } = {}) =>
  get<{ items: CalendarEvent[] }>('/api/calendar/events' + qs(q)).then((r) => r.items)
export const getEvent = (id: string) => get<CalendarEvent>(`/api/calendar/events/${encodeURIComponent(id)}`)
