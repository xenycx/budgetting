import { describe, expect, it } from 'vitest'
import type { DashboardHero } from '../api/dashboard'
import { barPath, bandIndex, nearestIndex, niceMax } from './core'
import { bvaScale, heroGeometry, ivsGeometry, paceGeometry, ringDash, segmentWidths } from './geometry'

const hero: DashboardHero = {
  days_in_month: 31,
  days_elapsed: 3,
  days: [
    { date: '2026-12-01', spent_minor: 120000, cumulative_minor: 120000 },
    { date: '2026-12-02', spent_minor: 8280, cumulative_minor: 128280 },
    { date: '2026-12-03', spent_minor: 0, cumulative_minor: 128280 },
  ],
  even_daily_minor: 9725,
  pace: Array.from({ length: 31 }, (_, i) => ({ date: `2026-12-${String(i + 1).padStart(2, '0')}`, budget_cumulative_minor: 9725 * (i + 1) })),
  forecast_month_end_minor: 1325560,
  forecast: [
    { date: '2026-12-03', cumulative_minor: 128280 },
    { date: '2026-12-04', cumulative_minor: 171040 },
  ],
}

const empty: DashboardHero = { ...hero, days: [], forecast: [], forecast_month_end_minor: 0, days_elapsed: 0 }

const finite = (s: string) => !/NaN|Infinity/.test(s)

describe('heroGeometry', () => {
  it('daily area: y scale maps 0 to the bottom and has headroom', () => {
    const g = heroGeometry(hero, 'daily', 'area', 300, 100)
    expect(g.count).toBe(3)
    expect(g.y(0)).toBe(100)
    expect(g.yMax).toBeCloseTo(120000 * 1.18)
    expect(g.y(120000)).toBeGreaterThan(0)
    expect(g.line.startsWith('M0')).toBe(true)
    expect(g.area).toContain('Z')
    expect(g.ref).toMatch(/^M0 /)
    expect(finite(g.line + g.area + g.ref)).toBe(true)
  })

  it('daily bars: bands with ≥2px gaps and index lookup', () => {
    const g = heroGeometry(hero, 'daily', 'bars', 300, 100)
    expect(g.bars).toHaveLength(3)
    expect(g.bars[0].w).toBeLessThanOrEqual(100 - 2)
    expect(g.bars[2].d).toBe('') // zero spend → no bar
    expect(g.indexAt(10)).toBe(0)
    expect(g.indexAt(299)).toBe(2)
  })

  it('pace: x spans the whole month, forecast starts at today', () => {
    const g = heroGeometry(hero, 'pace', 'line', 300, 100)
    expect(g.x(30)).toBeCloseTo(300)
    expect(g.ref).not.toBe('')
    expect(g.forecast.startsWith(`M${+g.x(2).toFixed(2)}`)).toBe(true)
    expect(g.yMax).toBeCloseTo(1325560 * 1.06)
  })

  it('handles a future month (no days) and a single day without NaN', () => {
    for (const metric of ['daily', 'pace'] as const)
      for (const type of ['area', 'line', 'bars'] as const) {
        const g = heroGeometry(empty, metric, type, 300, 84)
        expect(g.count).toBe(0)
        expect(finite(g.line + g.area + g.ref + g.forecast)).toBe(true)
        const one = heroGeometry({ ...hero, days: hero.days.slice(0, 1) }, metric, type, 300, 84)
        expect(Number.isFinite(one.x(0))).toBe(true)
        expect(finite(one.line + one.area + one.ref + one.forecast + one.bars.map((b) => b.d).join(''))).toBe(true)
      }
  })

  it('zero budget and zero spend → yMax stays positive', () => {
    const g = heroGeometry({ ...empty, even_daily_minor: 0, pace: [] }, 'daily', 'area', 300, 84)
    expect(g.yMax).toBe(1)
  })
})

describe('paceGeometry', () => {
  const input = { days_in_month: 31, actual: [100, 200, 300], pace: Array.from({ length: 31 }, (_, i) => (i + 1) * 50), forecast: [300, 400], todayDay: 3, budget: 1550 }
  it('nice y axis and day ticks', () => {
    const g = paceGeometry(input, 600, 240)
    expect(g.yMax).toBe(2000)
    expect(g.grid.map((x) => x.value)).toEqual([0, 2000 / 3, 4000 / 3, 2000])
    expect(g.xTicks.map((t) => t.day)).toEqual([1, 8, 15, 22, 31])
    expect(g.todayX).toBeCloseTo(g.x(3))
    expect(g.indexAt(g.x(2))).toBe(1)
    expect(g.indexAt(g.x(30))).toBe(2)
  })
  it('empty month', () => {
    const g = paceGeometry({ ...input, actual: [], forecast: [], todayDay: null, budget: 0, pace: [] }, 600, 240)
    expect(g.actual).toBe('')
    expect(g.yMax).toBe(1)
  })
})

describe('ivsGeometry', () => {
  it('groups and nice max', () => {
    const months = [
      { period: '2026-11', income_minor: 300000, spending_minor: 41000, net_minor: 259000, is_past: true, is_current: false },
      { period: '2026-12', income_minor: 360000, spending_minor: 62200, net_minor: 297800, is_past: false, is_current: true },
    ]
    const g = ivsGeometry(months, 600, 220)
    expect(g.yMax).toBe(500000)
    expect(g.groups).toHaveLength(2)
    expect(g.indexAt(g.groups[1].cx)).toBe(1)
    expect(finite(g.groups.map((x) => x.income + x.spending).join(''))).toBe(true)
  })
})

describe('helpers', () => {
  it('niceMax', () => {
    expect(niceMax(0)).toBe(1)
    expect(niceMax(1.4)).toBe(2)
    expect(niceMax(2300)).toBe(2500)
    expect(niceMax(432336)).toBe(500000)
  })
  it('barPath rounds the top only and skips empty bars', () => {
    expect(barPath(0, 10, 20, 100, 4)).toMatch(/^M0,100V14Q0,10 4,10H16Q20,10 20,14V100Z$/)
    expect(barPath(0, 100, 20, 100)).toBe('')
  })
  it('index lookups', () => {
    expect(nearestIndex(50, 3, 0, 100)).toBe(1)
    expect(nearestIndex(5, 1, 0, 100)).toBe(0)
    expect(bandIndex(99, 4, 0, 100)).toBe(3)
  })
  it('segmentWidths share the budget; overspend grows the total', () => {
    const r = segmentWidths([
      { spent_minor: 50, limit_minor: 100, carried_minor: 0 },
      { spent_minor: 25, limit_minor: 100, carried_minor: 0 },
    ])
    expect(r.widths).toEqual([25, 12.5])
    expect(segmentWidths([{ spent_minor: 300, limit_minor: 100, carried_minor: 0 }]).widths).toEqual([100])
    expect(segmentWidths([{ spent_minor: 0, limit_minor: 0, carried_minor: 0 }]).widths).toEqual([0])
  })
  it('bvaScale and ringDash', () => {
    const s = bvaScale([{ spent_minor: 50, limit_minor: 200, carried_minor: 0 }])
    expect(s(200)).toBe(100)
    expect(s(50)).toBe(25)
    const r = ringDash(50, 100, 10)
    expect(r.fraction).toBe(0.5)
    expect(r.offset).toBeCloseTo(r.circumference / 2)
    expect(ringDash(5, 0, 10).fraction).toBe(0)
  })
})
