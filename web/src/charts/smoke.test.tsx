// Smoke renders of every chart and the main primitives with the docs' sample JSON + an empty month.
// Guards against runtime crashes / NaN that `tsc` cannot see.
import { act, cleanup, fireEvent, render, screen } from '@testing-library/react'
import { afterEach, beforeAll, describe, expect, it, vi } from 'vitest'
import { MemoryRouter } from 'react-router-dom'
import type { DashboardHero } from '../api/dashboard'
import type { CashflowMonth, PaceReport } from '../api/fx'
import { Button, CategoryBadge, EmptyState, Field, Input, Modal, Money, Segmented, StatusPill, Switch, ToastHost, showToast } from '../design'
import { I18nProvider } from '../i18n'
import { BudgetVsActual, GoalRing, HeroChart, IncomeVsSpending, PaceChart, SegmentedBudgetBar, Sparkline, paceFromHero, paceFromReport } from '.'

beforeAll(() => {
  // jsdom has no layout: give every element a 600×200 box so charts draw.
  vi.spyOn(Element.prototype, 'getBoundingClientRect').mockReturnValue({ x: 0, y: 0, left: 0, top: 0, right: 600, bottom: 200, width: 600, height: 200, toJSON: () => ({}) } as DOMRect)
  if (!window.matchMedia)
    window.matchMedia = ((q: string) => ({ matches: false, media: q, onchange: null, addEventListener() {}, removeEventListener() {}, addListener() {}, removeListener() {}, dispatchEvent: () => false })) as unknown as typeof window.matchMedia
})
afterEach(cleanup)

const wrap = (ui: React.ReactNode, locale: 'ka' | 'en' = 'en') => render(<I18nProvider initial={locale}>{ui}</I18nProvider>)

const hero: DashboardHero = {
  days_in_month: 31,
  days_elapsed: 13,
  days: Array.from({ length: 13 }, (_, i) => ({ date: `2026-12-${String(i + 1).padStart(2, '0')}`, spent_minor: (i % 4) * 4000, cumulative_minor: 10000 * (i + 1) })),
  even_daily_minor: 9725,
  pace: Array.from({ length: 31 }, (_, i) => ({ date: `2026-12-${String(i + 1).padStart(2, '0')}`, budget_cumulative_minor: 9725 * (i + 1) })),
  forecast_month_end_minor: 310000,
  forecast: Array.from({ length: 19 }, (_, i) => ({ date: `2026-12-${String(i + 13).padStart(2, '0')}`, cumulative_minor: 130000 + i * 10000 })),
}
const emptyHero: DashboardHero = { ...hero, days: [], forecast: [], forecast_month_end_minor: 0, days_elapsed: 0 }

const cats = [
  { slug: 'groceries', color_slot: 1, name_ka: 'სურსათი', name_en: 'Groceries', limit_minor: 45000, carried_minor: 14750, spent_minor: 17730, pct: 30, status: 'ok' as const },
  { slug: 'utilities', color_slot: 2, name_ka: 'კომუნალურები', name_en: 'Utilities', limit_minor: 140000, carried_minor: 0, spent_minor: 124500, pct: 89, status: 'warning' as const },
  { slug: 'transport', color_slot: 3, name_ka: 'ტრანსპორტი', name_en: 'Transport', limit_minor: 20000, carried_minor: 0, spent_minor: 21000, pct: 105, status: 'over' as const },
  { slug: 'health', color_slot: 6, name_ka: 'ჯანმრთელობა', name_en: 'Health', limit_minor: 0, carried_minor: 0, spent_minor: 0, pct: null, status: 'ok' as const },
]

const pace: PaceReport = {
  period: '2026-12',
  days_in_month: 31,
  today: '2026-12-13',
  budget_minor: 155000,
  spent_minor: 62200,
  days: hero.days.map((d) => ({ date: d.date, spent_minor: d.spent_minor, cumulative_minor: d.cumulative_minor })),
  budget_pace: hero.pace.map((p) => ({ date: p.date, cumulative_minor: p.budget_cumulative_minor })),
  forecast: { method: 'run_rate', month_end_minor: 148323, points: [{ date: '2026-12-13', cumulative_minor: 62200 }, { date: '2026-12-31', cumulative_minor: 148323 }] },
  status: 'on_pace',
  scope: 'all',
  currency: 'GEL',
  fx_rate_micros: 1000000,
}

const months: CashflowMonth[] = ['2026-07', '2026-08', '2026-09', '2026-10', '2026-11', '2026-12'].map((p, i) => ({
  period: p,
  income_minor: i * 60000,
  spending_minor: i * 10000,
  net_minor: i * 50000,
  is_past: i < 5,
  is_current: i === 5,
}))

function noNaN(container: HTMLElement) {
  expect(container.innerHTML).not.toMatch(/NaN|Infinity|undefined/)
}

describe('charts render', () => {
  for (const locale of ['ka', 'en'] as const)
    for (const metric of ['daily', 'pace'] as const)
      for (const type of ['area', 'line', 'bars'] as const)
        it(`HeroChart ${locale} ${metric} ${type}`, () => {
          const { container } = wrap(<HeroChart hero={hero} metric={metric} type={type} currency="GEL" />, locale)
          expect(container.querySelector('svg')).not.toBeNull()
          expect(container.querySelector('table')).not.toBeNull()
          noNaN(container)
          const plot = container.querySelector('.ch__plot') as HTMLElement
          fireEvent.keyDown(plot, { key: 'ArrowLeft' })
          expect(container.querySelector('.ch-cross')).not.toBeNull()
          noNaN(container)
        })

  it('HeroChart future month (no days)', () => {
    for (const metric of ['daily', 'pace'] as const) {
      const { container, unmount } = wrap(<HeroChart hero={emptyHero} metric={metric} type="area" currency="USD" />)
      expect(screen.getAllByText(/No data yet|Forecast/).length).toBeGreaterThan(0)
      noNaN(container)
      unmount()
    }
  })

  it('PaceChart from report and from hero; empty month', () => {
    let r = wrap(<PaceChart data={paceFromReport(pace)} currency="GEL" />)
    expect(r.container.textContent).toContain('Today')
    expect(r.container.textContent).toContain('Forecast')
    noNaN(r.container)
    r.unmount()
    r = wrap(<PaceChart data={paceFromHero(hero, '2026-12-13')} currency="GEL" />)
    noNaN(r.container)
    r.unmount()
    r = wrap(<PaceChart data={paceFromHero(emptyHero, '2026-11-02')} currency="GEL" />)
    noNaN(r.container)
  })

  it('SegmentedBudgetBar + hover readout', () => {
    const { container } = wrap(<SegmentedBudgetBar categories={cats} currency="GEL" caption="caption" />)
    expect(container.textContent).toContain('caption')
    const part = container.querySelector('.ch-seg__part') as HTMLElement
    fireEvent.pointerEnter(part)
    expect(container.textContent).toContain('Groceries')
    noNaN(container)
  })

  it('BudgetVsActual handles pct null / over', () => {
    const { container } = wrap(<BudgetVsActual items={cats} currency="GEL" />, 'ka')
    expect(container.textContent).toContain('—')
    noNaN(container)
  })

  it('IncomeVsSpending selects months', () => {
    const onSelect = vi.fn()
    const { container } = wrap(<IncomeVsSpending months={months} currency="GEL" onSelect={onSelect} />)
    expect(container.textContent).toContain('December 2026')
    const plot = container.querySelector('.ch__plot') as HTMLElement
    fireEvent.keyDown(plot, { key: 'Home' })
    fireEvent.keyDown(plot, { key: 'Enter' })
    expect(onSelect).toHaveBeenCalledWith('2026-07')
    noNaN(container)
    cleanup()
    noNaN(wrap(<IncomeVsSpending months={[]} currency="GEL" />).container)
  })

  it('GoalRing and Sparkline', () => {
    const { container } = wrap(
      <>
        <GoalRing saved_minor={300000} target_minor={600000} currency="GEL" color_slot={3} title="Vacation" />
        <GoalRing saved_minor={0} target_minor={0} currency="GEL" />
        <Sparkline values={[1, 5, 3]} title="Trend" />
        <Sparkline values={[]} title="Empty" />
        <Sparkline values={[4]} title="One" />
      </>,
    )
    expect(screen.getByRole('img', { name: /Vacation: 50%/ })).toBeTruthy()
    noNaN(container)
  })
})

describe('primitives render', () => {
  it('Money sizes', () => {
    const { container } = wrap(
      <>
        <Money minor={552188} currency="GEL" size="xl" />
        <Money minor={-1250} currency="USD" size="lg" signed />
        <Money minor={100} currency="EUR" />
      </>,
      'ka',
    )
    expect(container.querySelectorAll('.money__vis span').length).toBeGreaterThan(3)
    expect(container.textContent).toContain('5 521,88 ₾')
    expect(container.textContent).toContain('€1,00')
  })

  it('controls', () => {
    const onChange = vi.fn()
    const { container } = wrap(
      <MemoryRouter>
        <Button variant="primary" icon="plus">Add</Button>
        <CategoryBadge colorSlot={1} icon="cart" label="Groceries" />
        <CategoryBadge income />
        <CategoryBadge slug="unknown" icon="does-not-exist" />
        <StatusPill status="warning" />
        <StatusPill status="on_track" label="On track" withIcon />
        <Segmented label="ws" value="all" onChange={onChange} options={[{ value: 'all', label: 'All' }, { value: 'personal', label: 'Personal' }]} />
        <Field label="Merchant" error="required">
          <Input />
        </Field>
        <Switch checked={false} onChange={onChange} label="Budget card" />
        <EmptyState title="Nothing" />
      </MemoryRouter>,
    )
    fireEvent.click(screen.getByRole('radio', { name: 'Personal' }))
    expect(onChange).toHaveBeenCalledWith('personal')
    expect(screen.getByRole('textbox')).toHaveProperty('ariaInvalid', 'true')
    expect(screen.getByText('Close to limit')).toBeTruthy()
    fireEvent.click(screen.getByRole('switch'))
    expect(onChange).toHaveBeenCalledWith(true)
    noNaN(container)
  })

  it('Modal opens, closes on Esc', async () => {
    const onClose = vi.fn()
    wrap(
      <Modal open onClose={onClose} title="Add entry">
        <input aria-label="amount" />
      </Modal>,
    )
    expect(screen.getByRole('dialog', { name: 'Add entry' })).toBeTruthy()
    fireEvent.keyDown(document, { key: 'Escape' })
    expect(onClose).toHaveBeenCalled()
  })

  it('Toast with undo', async () => {
    const undo = vi.fn(() => Promise.resolve())
    wrap(<ToastHost />)
    act(() => {
      showToast({ message: 'Entry added', undo })
    })
    expect(screen.getByText('Entry added')).toBeTruthy()
    await act(async () => {
      fireEvent.click(screen.getByRole('button', { name: /Undo/ }))
    })
    expect(undo).toHaveBeenCalled()
  })
})
