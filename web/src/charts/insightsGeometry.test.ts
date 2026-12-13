import { describe, expect, it } from 'vitest'
import { deltaTone, heatmapCells, linesGeometry, stackGeometry } from './insightsGeometry'

const M = { left: 0, right: 0, top: 0, bottom: 0 }

describe('stackGeometry', () => {
  it('stacks series bottom-up with gaps and a nice scale', () => {
    const g = stackGeometry(2, [[300, 0], [100, 50]], 200, 100, M)
    expect(g.yMax).toBe(500) // 400 × 1.05 → 500
    const [a, b] = g.bars
    expect(a.total).toBe(400)
    expect(a.segments.map((s) => s.series)).toEqual([0, 1])
    // first segment sits on the baseline: 300/500 of 100px
    expect(a.segments[0].y + a.segments[0].h).toBeCloseTo(100)
    expect(a.segments[0].h).toBeCloseTo(60)
    // second segment loses 2px to the gap
    expect(a.segments[1].h).toBeCloseTo(18)
    expect(b.segments).toHaveLength(1)
    expect(b.segments[0].series).toBe(1)
    expect(g.indexAt(10)).toBe(0)
    expect(g.indexAt(150)).toBe(1)
    expect(g.indexAt(999)).toBe(1)
  })

  it('handles empty data without NaN', () => {
    const g = stackGeometry(3, [], 300, 100)
    expect(g.yMax).toBe(1)
    expect(g.bars.every((b) => b.total === 0 && b.outline === '' && b.segments.length === 0)).toBe(true)
  })

  it('ignores negative values', () => {
    const g = stackGeometry(1, [[-50], [100]], 100, 100, M)
    expect(g.bars[0].total).toBe(100)
    expect(g.bars[0].segments.map((s) => s.series)).toEqual([1])
  })
})

describe('linesGeometry', () => {
  it('spreads points across the width and scales targets', () => {
    const g = linesGeometry(3, [{ values: [0, 50, 100], target: 200 }], 200, 100, M)
    expect(g.xs).toEqual([0, 100, 200])
    expect(g.yMax).toBe(250)
    expect(g.lines[0].points[2]).toEqual([200, 60])
    expect(g.lines[0].target).toBeCloseTo(20)
    expect(g.lines[0].path.startsWith('M0 100')).toBe(true)
    expect(g.indexAt(90)).toBe(1)
  })
  it('a single column is centred', () => {
    expect(linesGeometry(1, [{ values: [5] }], 100, 50, M).xs).toEqual([50])
  })
})

describe('heatmapCells', () => {
  it('lays a month out in Monday-first weeks with quartile levels', () => {
    // December 2026 starts on a Tuesday
    const { cells, rows, max } = heatmapCells('2026-12', [
      { date: '2026-12-01', spent_minor: 1000 },
      { date: '2026-12-02', spent_minor: 250 },
      { date: '2026-12-31', spent_minor: 600 },
    ], '2026-12-13')
    expect(cells).toHaveLength(31)
    expect(max).toBe(1000)
    expect(cells[0]).toMatchObject({ day: 1, col: 1, row: 0, level: 4, future: false })
    expect(cells[1]).toMatchObject({ col: 2, level: 1 })
    expect(cells[2].level).toBe(0)
    expect(cells[30]).toMatchObject({ day: 31, col: 3, row: 4, level: 3, future: true })
    expect(rows).toBe(5)
  })
  it('February 2027 starting Monday fills exactly four rows', () => {
    const { rows, cells } = heatmapCells('2027-02', [], '2027-01-01')
    expect(rows).toBe(4)
    expect(cells.every((c) => c.level === 0 && c.future)).toBe(true)
  })
})

describe('deltaTone', () => {
  it('more spending is bad, less is good, small moves are neutral', () => {
    expect(deltaTone(12)).toBe('over')
    expect(deltaTone(-20)).toBe('good')
    expect(deltaTone(5)).toBe('neutral')
    expect(deltaTone(null)).toBe('neutral')
  })
})
