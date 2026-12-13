// Date helpers for API date strings (YYYY-MM-DD, YYYY-MM, RFC 3339 with +04:00).
// Parsed as plain calendar values — no time-zone conversion, so Tbilisi dates stay Tbilisi dates.
import type { Dict } from '../i18n'

type ShellDict = Pick<Dict['shell'], 'months' | 'monthsShort' | 'weekdaysShort' | 'today' | 'yesterday'>

export function parseYMD(s: string): { y: number; m: number; d: number } {
  const [y, m, d] = s.slice(0, 10).split('-').map(Number)
  return { y, m: m || 1, d: d || 1 }
}

/** "2026-12" → "December 2026" / "დეკემბერი 2026". */
export function monthLabel(ym: string, t: ShellDict): string {
  const { y, m } = parseYMD(ym)
  return `${t.months[m - 1]} ${y}`
}

/** "2026-12" → "Dec" / "დეკ". */
export function monthShort(ym: string, t: ShellDict): string {
  return t.monthsShort[parseYMD(ym).m - 1]
}

/** "2026-12-13" → "13 Dec" / "13 დეკ". */
export function dayMonth(date: string, t: ShellDict): string {
  const { m, d } = parseYMD(date)
  return `${d} ${t.monthsShort[m - 1]}`
}

/** Day of week, 0 = Monday … 6 = Sunday (calendar maths, no Date time zone involved). */
export function weekday(date: string): number {
  const { y, m, d } = parseYMD(date)
  const dow = new Date(Date.UTC(y, m - 1, d)).getUTCDay() // 0 = Sunday
  return (dow + 6) % 7
}

/** "HH:MM" from an RFC 3339 timestamp, as written (already Asia/Tbilisi). */
export function timeOf(ts: string): string {
  const m = /T(\d{2}):(\d{2})/.exec(ts)
  return m ? `${m[1]}:${m[2]}` : ''
}

/** "Today", "Yesterday" or "13 Dec" relative to `today` (YYYY-MM-DD). */
export function relativeDay(date: string, today: string, t: ShellDict): string {
  const a = date.slice(0, 10)
  if (a === today) return t.today
  if (a === addDays(today, -1)) return t.yesterday
  return dayMonth(a, t)
}

export function addDays(date: string, n: number): string {
  const { y, m, d } = parseYMD(date)
  const dt = new Date(Date.UTC(y, m - 1, d + n))
  return dt.toISOString().slice(0, 10)
}

/** Adds n months to "YYYY-MM". */
export function addMonths(ym: string, n: number): string {
  const { y, m } = parseYMD(ym)
  const idx = y * 12 + (m - 1) + n
  return `${Math.floor(idx / 12)}-${String((idx % 12) + 1).padStart(2, '0')}`
}

export function daysInMonth(ym: string): number {
  const { y, m } = parseYMD(ym)
  return new Date(Date.UTC(y, m, 0)).getUTCDate()
}
