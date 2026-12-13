// Fixed category palette (PLAN.md §6.3) and status inks (§6.4). Colour follows the category, never its rank.

export const CATEGORY_PALETTE = [
  { slot: 1, slug: 'groceries', color: '#338ced', icon: 'cart' },
  { slot: 2, slug: 'utilities', color: '#e76624', icon: 'bolt' },
  { slot: 3, slug: 'transport', color: '#00a888', icon: 'bus' },
  { slot: 4, slug: 'dining', color: '#d28e05', icon: 'cup' },
  { slot: 5, slug: 'tickets', color: '#e24d8b', icon: 'ticket' },
  { slot: 6, slug: 'health', color: '#0aac23', icon: 'heart' },
] as const

export const INK = {
  good: '#7FD1A8',
  warn: '#E8B04B',
  over: '#F28B82',
  text: '#FAFAFA',
  muted: '#A1A1AA',
  dim: '#8A8F98',
  /** Neutral series ink (e.g. "spending" next to accent "income"). */
  neutral: '#8A8F98',
} as const

/** Colour for income rows / null category. */
export const INCOME_COLOR = INK.good

/** Category colour by colour slot (1–6) or slug; unknown → muted grey. */
export function categoryColor(key: number | string | null | undefined): string {
  if (key == null) return INK.muted
  const hit = CATEGORY_PALETTE.find((c) => (typeof key === 'number' ? c.slot === key : c.slug === key))
  return hit ? hit.color : INK.muted
}

/** Default icon for a slot/slug (when the API icon is missing). */
export function categoryDefaultIcon(key: number | string | null | undefined): string {
  const hit = CATEGORY_PALETTE.find((c) => (typeof key === 'number' ? c.slot === key : c.slug === key))
  return hit ? hit.icon : 'tag'
}

/** "#338ced" + .12 → "rgba(51,140,237,0.12)". */
export function tint(hex: string, alpha: number): string {
  const h = hex.replace('#', '')
  const full = h.length === 3 ? h.split('').map((c) => c + c).join('') : h
  const n = parseInt(full, 16)
  if (Number.isNaN(n)) return hex
  return `rgba(${n >> 16},${(n >> 8) & 255},${n & 255},${alpha})`
}

export type Tone = 'good' | 'warn' | 'over'

/**
 * Maps any API status to a StatusPill tone:
 * envelopes/budget `ok|warning|over`, pace `on_pace|under|over`, goals `on_track|behind|done`.
 */
export function statusTone(status: string | null | undefined): Tone {
  switch (status) {
    case 'over':
    case 'error':
      return 'over'
    case 'warning':
    case 'warn':
    case 'behind':
      return 'warn'
    default:
      return 'good' // ok, on_pace, under, on_track, done
  }
}

export function toneColor(tone: Tone): string {
  return INK[tone]
}
