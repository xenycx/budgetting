// Pure geometry for the Insights charts (stacked month bars, goal lines, spending calendar).
import { barPath, linePath, niceMax } from './core'
import { daysInMonth, weekday } from '../design/dates'

export interface Margin {
  left: number
  right: number
  top: number
  bottom: number
}

const DEFAULT_MARGIN: Margin = { left: 56, right: 10, top: 10, bottom: 28 }

// ── stacked bars: one bar per month, one segment per series ──────────────

export interface StackSegment {
  series: number
  /** Segment rectangle (top y, height). */
  y: number
  h: number
  value: number
}

export interface StackBar {
  index: number
  cx: number
  x: number
  w: number
  total: number
  /** Rounded-top outline of the whole bar (for the clip / hover outline). */
  outline: string
  segments: StackSegment[]
}

export interface StackGeometry {
  left: number
  right: number
  top: number
  bottom: number
  yMax: number
  grid: { value: number; y: number }[]
  bars: StackBar[]
  indexAt: (px: number) => number
}

/**
 * `series[s][i]` = value of series s in column i (negative values count as 0). Segments stack
 * bottom-up in series order with a 2px gap between them (the gap comes out of the upper segment).
 */
export function stackGeometry(columns: number, series: number[][], width: number, height: number, margin: Margin = DEFAULT_MARGIN): StackGeometry {
  const left = margin.left
  const right = Math.max(left + 1, width - margin.right)
  const top = margin.top
  const bottom = Math.max(top + 1, height - margin.bottom)
  const totals = Array.from({ length: columns }, (_, i) => series.reduce((a, s) => a + Math.max(0, s[i] ?? 0), 0))
  const yMax = niceMax(Math.max(0, ...totals) * 1.05)
  const scale = (v: number) => ((bottom - top) * v) / yMax
  const n = Math.max(1, columns)
  const gw = (right - left) / n
  const bw = Math.max(4, Math.min(44, gw * 0.56))
  const bars = totals.map((total, i): StackBar => {
    const cx = left + gw * (i + 0.5)
    const x = cx - bw / 2
    let base = bottom
    const segments: StackSegment[] = []
    series.forEach((s, k) => {
      const v = Math.max(0, s[i] ?? 0)
      if (v <= 0) return
      const h = scale(v)
      const gap = segments.length ? Math.min(2, h / 2) : 0
      segments.push({ series: k, y: base - h + gap, h: Math.max(0, h - gap), value: v })
      base -= h
    })
    return { index: i, cx, x, w: bw, total, outline: barPath(x, bottom - scale(total), bw, bottom, 4), segments }
  })
  return {
    left,
    right,
    top,
    bottom,
    yMax,
    grid: [0, 1, 2, 3, 4].map((k) => ({ value: (yMax / 4) * k, y: bottom - scale((yMax / 4) * k) })),
    bars,
    indexAt: (px: number) => Math.max(0, Math.min(columns - 1, Math.floor((px - left) / gw))),
  }
}

// ── multi-line chart (goal savings over months) ──────────────────────────

export interface LinesGeometry {
  left: number
  right: number
  top: number
  bottom: number
  yMax: number
  grid: { value: number; y: number }[]
  xs: number[]
  lines: { path: string; points: [number, number][]; target: number | null }[]
  indexAt: (px: number) => number
}

/** `series[s].values[i]`; optional `target` per series is drawn as a dashed reference and counts toward the scale. */
export function linesGeometry(columns: number, series: { values: number[]; target?: number | null }[], width: number, height: number, margin: Margin = DEFAULT_MARGIN): LinesGeometry {
  const left = margin.left
  const right = Math.max(left + 1, width - margin.right)
  const top = margin.top
  const bottom = Math.max(top + 1, height - margin.bottom)
  const all = series.flatMap((s) => [...s.values, s.target ?? 0])
  const yMax = niceMax(Math.max(0, ...all) * 1.05)
  const y = (v: number) => bottom - ((bottom - top) * Math.max(0, v)) / yMax
  const xs = Array.from({ length: columns }, (_, i) => (columns <= 1 ? (left + right) / 2 : left + ((right - left) * i) / (columns - 1)))
  const lines = series.map((s) => {
    const points = s.values.map((v, i): [number, number] => [xs[i], y(v)])
    return { path: linePath(points), points, target: s.target != null && s.target > 0 ? y(s.target) : null }
  })
  return {
    left,
    right,
    top,
    bottom,
    yMax,
    grid: [0, 1, 2, 3, 4].map((k) => ({ value: (yMax / 4) * k, y: y((yMax / 4) * k) })),
    xs,
    lines,
    indexAt: (px: number) => {
      if (columns <= 1) return 0
      const k = Math.round(((px - left) / (right - left)) * (columns - 1))
      return Math.max(0, Math.min(columns - 1, k))
    },
  }
}

// ── spending calendar (month heatmap, weeks start on Monday) ─────────────

export interface HeatCell {
  date: string
  day: number
  /** 0 = Monday … 6 = Sunday. */
  col: number
  row: number
  spent: number
  /** 0 = nothing spent, 1–4 = quartile of the month's busiest day. */
  level: 0 | 1 | 2 | 3 | 4
  future: boolean
}

/** Cells for every day of `month` (YYYY-MM); days after `today` are marked future. */
export function heatmapCells(month: string, days: { date: string; spent_minor: number }[], today: string): { cells: HeatCell[]; rows: number; max: number } {
  const byDate = new Map(days.map((d) => [d.date.slice(0, 10), d.spent_minor]))
  const n = daysInMonth(month)
  const first = weekday(`${month}-01`)
  const max = Math.max(0, ...days.map((d) => d.spent_minor))
  const cells: HeatCell[] = []
  for (let d = 1; d <= n; d++) {
    const date = `${month}-${String(d).padStart(2, '0')}`
    const spent = Math.max(0, byDate.get(date) ?? 0)
    const slot = first + d - 1
    const level = spent <= 0 || max <= 0 ? 0 : (Math.min(4, Math.max(1, Math.ceil((spent / max) * 4))) as 1 | 2 | 3 | 4)
    cells.push({ date, day: d, col: slot % 7, row: Math.floor(slot / 7), spent, level, future: date > today })
  }
  return { cells, rows: Math.floor((first + n - 1) / 7) + 1, max }
}

/** Tone of a month-over-month change in spending: more spending is bad, less is good, ±5% is neutral. */
export function deltaTone(pct: number | null): 'over' | 'good' | 'neutral' {
  if (pct == null || Math.abs(pct) <= 5) return 'neutral'
  return pct > 0 ? 'over' : 'good'
}
