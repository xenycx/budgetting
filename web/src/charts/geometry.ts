// Pure chart geometry (no DOM) — unit-testable. Floats are fine here: they are pixels, not money.
import { scaleLinear } from 'd3-scale'
import { area as d3area, line as d3line } from 'd3-shape'
import type { DashboardHero } from '../api/dashboard'
import type { CashflowMonth } from '../api/fx'
import { barPath, niceMax } from './core'

export type HeroMetric = 'daily' | 'pace'
export type HeroType = 'area' | 'line' | 'bars'

export interface HeroBar {
  index: number
  x: number
  w: number
  y: number
  d: string
}

export interface HeroGeometry {
  /** Number of hoverable positions (= days with data). */
  count: number
  /** Value per hoverable position (spent or cumulative), minor units. */
  values: number[]
  yMax: number
  x: (i: number) => number
  y: (v: number) => number
  line: string
  area: string
  ref: string
  forecast: string
  bars: HeroBar[]
  /** Pixel x of position i for the crosshair. */
  hoverX: (i: number) => number
  /** Position index under pixel x. */
  indexAt: (px: number) => number
}

const fmt = (n: number) => +n.toFixed(2)

/**
 * HeroChart geometry.
 * daily: x over the days with data (bars = bands); flat reference at even_daily_minor.
 * pace:  x over every day of the month; actual cumulative line, budget pace reference, dotted forecast.
 */
export function heroGeometry(hero: DashboardHero, metric: HeroMetric, type: HeroType, width: number, height: number): HeroGeometry {
  const W = Math.max(1, width)
  const H = Math.max(1, height)
  const days = hero.days ?? []
  const pace = metric === 'pace'
  const values = days.map((d) => (pace ? d.cumulative_minor : d.spent_minor))
  const n = values.length
  const N = Math.max(1, hero.days_in_month || hero.pace?.length || n || 1)

  let yMaxRaw: number
  if (pace) {
    const lastPace = hero.pace?.length ? hero.pace[hero.pace.length - 1].budget_cumulative_minor : 0
    yMaxRaw = Math.max(lastPace, hero.forecast_month_end_minor || 0, ...values, 0) * 1.06
  } else {
    yMaxRaw = Math.max(hero.even_daily_minor || 0, ...values, 0) * 1.18
  }
  const yMax = yMaxRaw > 0 ? yMaxRaw : 1
  const yScale = scaleLinear().domain([0, yMax]).range([H, 0])
  const y = (v: number) => yScale(v)

  const bars = type === 'bars'
  // daily bars use bands over the n days; everything else uses points.
  const span = pace ? N - 1 : n - 1
  const xScale = scaleLinear()
    .domain([0, Math.max(1, span)])
    .range([0, W])
  const x = (i: number) => (pace || !bars ? (span <= 0 ? W / 2 : xScale(i)) : ((i + 0.5) * W) / Math.max(1, n))

  const pts: [number, number][] = values.map((v, i) => [x(i), y(v)])
  const lineGen = d3line<[number, number]>()
    .x((p) => fmt(p[0]))
    .y((p) => fmt(p[1]))
  const line = !bars && n > 1 ? lineGen(pts) ?? '' : ''
  const area =
    type === 'area' && n > 1
      ? d3area<[number, number]>()
          .x((p) => fmt(p[0]))
          .y0(H)
          .y1((p) => fmt(p[1]))(pts) ?? ''
      : ''

  let ref = ''
  if (pace) {
    const pp = (hero.pace ?? []).map((p, i) => [N <= 1 ? W / 2 : xScale(i), y(p.budget_cumulative_minor)] as [number, number])
    ref = pp.length > 1 ? lineGen(pp) ?? '' : ''
  } else if (hero.even_daily_minor > 0) {
    ref = `M0 ${fmt(y(hero.even_daily_minor))}L${fmt(W)} ${fmt(y(hero.even_daily_minor))}`
  }

  let forecast = ''
  if (pace && hero.forecast?.length) {
    const start = days.length ? days.length - 1 : 0
    const fp = hero.forecast.map((p, i) => [xScale(start + i), y(p.cumulative_minor)] as [number, number])
    forecast = fp.length > 1 ? lineGen(fp) ?? '' : ''
  }

  const barList: HeroBar[] = []
  if (bars) {
    const slot = pace ? W / N : W / Math.max(1, n)
    const bw = pace ? Math.max(1, (slot * 2) / 3) : Math.max(1, slot - Math.max(2, slot * 0.12))
    values.forEach((v, i) => {
      const cx = x(i)
      const bx = Math.max(0, Math.min(W - bw, cx - bw / 2))
      const by = y(v)
      barList.push({ index: i, x: bx, w: bw, y: by, d: barPath(bx, by, bw, H, 4) })
    })
  }

  const indexAt = (px: number) => {
    if (n <= 0) return 0
    if (bars && !pace) return Math.max(0, Math.min(n - 1, Math.floor((px / W) * n)))
    if (span <= 0) return 0
    const k = Math.round(xScale.invert(px))
    return Math.max(0, Math.min(n - 1, k))
  }

  return { count: n, values, yMax, x, y, line, area, ref, forecast, bars: barList, hoverX: x, indexAt }
}

// ── PaceChart ────────────────────────────────────────────────────────────
export interface PaceInput {
  days_in_month: number
  /** Cumulative actual spending per day from day 1. */
  actual: number[]
  /** Budget pace per day (length = days_in_month). */
  pace: number[]
  /** Forecast points from today (first = today's cumulative) to month end. */
  forecast: number[]
  /** 1-based day index of today within the month, or null. */
  todayDay: number | null
  budget: number
}

export interface PaceGeometry {
  left: number
  right: number
  top: number
  bottom: number
  yMax: number
  x: (day: number) => number
  y: (v: number) => number
  actual: string
  ideal: string
  forecast: string
  forecastEnd: { x: number; y: number } | null
  grid: { y: number; value: number }[]
  xTicks: { x: number; day: number }[]
  todayX: number | null
  indexAt: (px: number) => number
}

export function paceGeometry(input: PaceInput, width: number, height: number, margin = { left: 56, right: 10, top: 18, bottom: 26 }): PaceGeometry {
  const N = Math.max(1, input.days_in_month)
  const left = margin.left
  const right = Math.max(left + 1, width - margin.right)
  const top = margin.top
  const bottom = Math.max(top + 1, height - margin.bottom)
  const fcEnd = input.forecast.length ? input.forecast[input.forecast.length - 1] : 0
  const yMax = niceMax(Math.max(input.budget, fcEnd, ...input.actual, ...input.pace, 0) * 1.05)
  const xs = scaleLinear()
    .domain([1, Math.max(2, N)])
    .range([left, right])
  const ys = scaleLinear().domain([0, yMax]).range([bottom, top])
  const x = (day: number) => xs(day)
  const y = (v: number) => ys(v)
  const toPath = (vals: number[], firstDay: number) => (vals.length > 1 ? vals.map((v, i) => `${i ? 'L' : 'M'}${fmt(x(firstDay + i))} ${fmt(y(v))}`).join(' ') : '')
  const fStart = input.todayDay ?? Math.max(1, input.actual.length)
  const plotH = bottom - top
  const steps = plotH < 60 ? 1 : plotH < 120 ? 2 : 3
  const lastTick = N
  const xTicks = [1, 8, 15, 22, lastTick].filter((d, i, a) => d <= N && a.indexOf(d) === i && !(d !== lastTick && lastTick - d < 3)).map((day) => ({ x: x(day), day }))
  return {
    left,
    right,
    top,
    bottom,
    yMax,
    x,
    y,
    actual: toPath(input.actual, 1),
    ideal: toPath(input.pace, 1),
    forecast: toPath(input.forecast, fStart),
    forecastEnd: input.forecast.length > 1 ? { x: x(fStart + input.forecast.length - 1), y: y(fcEnd) } : null,
    // Fewer gridlines on short plots so the y labels never overlap.
    grid: Array.from({ length: steps + 1 }, (_, k) => ({ value: (yMax / steps) * k, y: y((yMax / steps) * k) })),
    xTicks,
    todayX: input.todayDay ? x(input.todayDay) : null,
    indexAt: (px: number) => {
      const n = input.actual.length
      if (!n) return 0
      return Math.max(0, Math.min(n - 1, Math.round(xs.invert(px)) - 1))
    },
  }
}

// ── IncomeVsSpending ─────────────────────────────────────────────────────
export interface IvsGroup {
  index: number
  cx: number
  x0: number
  w: number
  income: string
  spending: string
}

export interface IvsGeometry {
  left: number
  right: number
  top: number
  bottom: number
  yMax: number
  grid: { y: number; value: number }[]
  groups: IvsGroup[]
  indexAt: (px: number) => number
}

export function ivsGeometry(months: CashflowMonth[], width: number, height: number, margin = { left: 56, right: 10, top: 10, bottom: 28 }): IvsGeometry {
  const left = margin.left
  const right = Math.max(left + 1, width - margin.right)
  const top = margin.top
  const bottom = Math.max(top + 1, height - margin.bottom)
  const yMax = niceMax(Math.max(0, ...months.map((m) => Math.max(m.income_minor, m.spending_minor))) * 1.05)
  const ys = scaleLinear().domain([0, yMax]).range([bottom, top])
  const n = Math.max(1, months.length)
  const gw = (right - left) / n
  const bw = Math.max(2, Math.min(26, (gw - 2) * 0.32))
  const groups = months.map((m, i) => {
    const cx = left + gw * (i + 0.5)
    return {
      index: i,
      cx,
      x0: left + gw * i,
      w: gw,
      income: barPath(cx - bw - 1, ys(m.income_minor), bw, bottom, 4),
      spending: barPath(cx + 1, ys(m.spending_minor), bw, bottom, 4),
    }
  })
  return {
    left,
    right,
    top,
    bottom,
    yMax,
    grid: [0, 1, 2, 3, 4].map((k) => ({ value: (yMax / 4) * k, y: ys((yMax / 4) * k) })),
    groups,
    indexAt: (px: number) => Math.max(0, Math.min(months.length - 1, Math.floor((px - left) / gw))),
  }
}

// ── SegmentedBudgetBar / BudgetVsActual / GoalRing ───────────────────────

/** Segment widths in % of the total budget (limit + carried); grows to Σ spent when over budget. */
export function segmentWidths(items: { spent_minor: number; limit_minor: number; carried_minor: number }[]): { widths: number[]; total: number } {
  const budget = items.reduce((a, c) => a + Math.max(0, c.limit_minor + c.carried_minor), 0)
  const spent = items.reduce((a, c) => a + Math.max(0, c.spent_minor), 0)
  const total = Math.max(budget, spent)
  return { widths: items.map((c) => (total > 0 ? (Math.max(0, c.spent_minor) / total) * 100 : 0)), total }
}

/** Shared scale for paired budget/actual bars: % of the largest budget or spend. */
export function bvaScale(items: { spent_minor: number; limit_minor: number; carried_minor: number }[]): (v: number) => number {
  const max = Math.max(1, ...items.map((c) => Math.max(c.limit_minor + c.carried_minor, c.spent_minor)))
  return (v: number) => (Math.max(0, v) / max) * 100
}

/** Ring arc: circumference and dash offset for saved/target (capped at 100 %). */
export function ringDash(saved: number, target: number, radius: number): { circumference: number; offset: number; fraction: number } {
  const c = 2 * Math.PI * radius
  const f = target > 0 ? Math.max(0, Math.min(1, saved / target)) : 0
  return { circumference: c, offset: c * (1 - f), fraction: f }
}
