// Smoke renders of the Insights charts with sample and empty data: no crashes, no NaN, readouts work.
import { act, cleanup, fireEvent, render, screen } from '@testing-library/react'
import { afterEach, beforeAll, describe, expect, it, vi } from 'vitest'
import type { CategoriesByMonthReport, CompareReport, GoalsHistoryReport, TopMerchantsReport } from '../api/fx'
import { I18nProvider } from '../i18n'
import { CategoryMonthsChart, formatDelta, GoalHistoryChart, MerchantBars, MonthCompare, SpendingCalendar } from '.'

beforeAll(() => {
  vi.spyOn(Element.prototype, 'getBoundingClientRect').mockReturnValue({ x: 0, y: 0, left: 0, top: 0, right: 600, bottom: 200, width: 600, height: 200, toJSON: () => ({}) } as DOMRect)
})
afterEach(cleanup)

const wrap = (ui: React.ReactNode, locale: 'ka' | 'en' = 'en') => render(<I18nProvider initial={locale}>{ui}</I18nProvider>)
const noNaN = (c: HTMLElement) => expect(c.innerHTML).not.toMatch(/NaN|undefined/)
const meta = { scope: 'all' as const, currency: 'GEL' as const, fx_rate_micros: 1000000 }
const lab = (slug: string, slot: number, en: string, ka: string) => ({ category_id: slug, slug, color_slot: slot, name_en: en, name_ka: ka })

const cats: CategoriesByMonthReport = {
  ...meta,
  months: ['2026-11', '2026-12'],
  categories: [
    { ...lab('utilities', 2, 'Utilities', 'კომუნალურები'), months: [{ month: '2026-11', spent_minor: 120000 }, { month: '2026-12', spent_minor: 124500 }], total_minor: 244500 },
    { ...lab('groceries', 1, 'Groceries', 'სურსათი'), months: [{ month: '2026-11', spent_minor: 34990 }, { month: '2026-12', spent_minor: 0 }], total_minor: 34990 },
  ],
  totals: [{ month: '2026-11', spent_minor: 154990 }, { month: '2026-12', spent_minor: 124500 }],
}
const compare: CompareReport = {
  ...meta,
  period: '2026-12',
  previous: '2026-11',
  to_date: true,
  days: 13,
  total: { current_minor: 184536, previous_minor: 188407, delta_pct: -2 },
  categories: [
    { ...lab('utilities', 2, 'Utilities', 'კომუნალურები'), current_minor: 124500, previous_minor: 120000, delta_pct: 4 },
    { ...lab('health', 6, 'Health', 'ჯანმრთელობა'), current_minor: 3470, previous_minor: 0, delta_pct: null },
  ],
}
const places: TopMerchantsReport = {
  ...meta,
  period: '2026-12',
  total_minor: 184536,
  items: [
    { merchant: 'Rent', count: 1, spent_minor: 120000, category_slug: 'utilities', share_pct: 65 },
    { merchant: 'Spar', count: 3, spent_minor: 9170, category_slug: 'groceries', share_pct: 5 },
  ],
}
const goals: GoalsHistoryReport = {
  currency: 'GEL',
  fx_rate_micros: 1000000,
  months: ['2026-10', '2026-11', '2026-12'],
  goals: [{ id: 'g1', name: 'Car', color_slot: 3, target_minor: 1000000, points: [{ month: '2026-10', saved_minor: 0 }, { month: '2026-11', saved_minor: 200000 }, { month: '2026-12', saved_minor: 350000 }] }],
}

describe('insights charts', () => {
  it('CategoryMonthsChart: legend, table, hover readout; empty report', () => {
    const { container } = wrap(<CategoryMonthsChart report={cats} />)
    noNaN(container)
    expect(container.querySelectorAll('rect[fill]').length).toBe(3)
    expect(screen.getAllByText('Utilities').length).toBeGreaterThan(0)
    const plot = container.querySelector('.ch__plot') as HTMLElement
    act(() => {
      fireEvent.keyDown(plot, { key: 'Home' })
    })
    expect(container.querySelector('.ch__readout')?.textContent).toContain('November 2026')
    cleanup()
    const empty = wrap(<CategoryMonthsChart report={{ ...cats, categories: [], totals: [] }} />, 'ka')
    noNaN(empty.container)
  })

  it('MonthCompare shows deltas with tone; "—" when last month had nothing', () => {
    const { container } = wrap(<MonthCompare report={compare} />)
    noNaN(container)
    expect(container.querySelector('.ch-delta--neutral')?.textContent).toBe('−2%')
    expect(screen.getAllByText('—').length).toBeGreaterThan(0)
    expect(container.querySelector('.ch__readout')?.textContent).toBe('First 13 days of both months')
    expect(formatDelta(12)).toBe('+12%')
  })

  it('SpendingCalendar: 31 cells, today marked, arrow keys move by week', () => {
    const days = [{ date: '2026-12-01', spent_minor: 120000, cumulative_minor: 120000 }, { date: '2026-12-08', spent_minor: 3300, cumulative_minor: 123300 }]
    const { container } = wrap(<SpendingCalendar month="2026-12" days={days} today="2026-12-13" currency="GEL" />)
    noNaN(container)
    expect(container.querySelectorAll('.ch-cal__grid .ch-cal__cell')).toHaveLength(31)
    expect(container.querySelector('.is-today')?.textContent).toBe('13')
    const plot = container.querySelector('.ch__plot') as HTMLElement
    act(() => {
      fireEvent.keyDown(plot, { key: 'Home' })
    })
    act(() => {
      fireEvent.keyDown(plot, { key: 'ArrowDown' })
    })
    expect(container.querySelector('.ch__readout')?.textContent).toContain('8 Dec')
  })

  it('MerchantBars ranks places; empty shows a note', () => {
    const { container } = wrap(<MerchantBars report={places} />)
    noNaN(container)
    expect(container.querySelectorAll('.ch-rank__row')).toHaveLength(2)
    cleanup()
    wrap(<MerchantBars report={{ ...places, items: [], total_minor: 0 }} />)
    expect(screen.getByText('No data yet')).toBeTruthy()
  })

  it('GoalHistoryChart draws one line and a target per goal', () => {
    const { container } = wrap(<GoalHistoryChart report={goals} />, 'ka')
    noNaN(container)
    expect(container.querySelectorAll('path.ch-line')).toHaveLength(1)
    expect(container.querySelectorAll('line.ch-ref')).toHaveLength(1)
  })
})
