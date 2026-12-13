import { describe, expect, it } from 'vitest'
import { en } from '../../i18n/en'
import { ka } from '../../i18n/ka'
import { dashboardFixture } from './fixture'
import { buildEntry, isMonth, isScope, mapApiErrors, mapRecent, mapUpcoming, monthNav, safeView, scopeForTab, topCategories, type EntryForm } from './model'

const NB = ' '
const d = dashboardFixture()

describe('safeView', () => {
  it('splits the funds bar into safe and bills', () => {
    const v = safeView(d.safe_to_spend)
    expect(v.billPct).toBeCloseTo(12.096, 2)
    expect(v.safePct).toBeGreaterThan(85)
    expect(v.safePct + v.billPct).toBeLessThanOrEqual(100)
    expect(v.tone).toBe('good')
  })
  it('negative safe → over, empty funds → full bills bar', () => {
    const v = safeView({ ...d.safe_to_spend, funds_minor: 0, bills_minor: 500, safe_minor: -500 })
    expect(v).toEqual({ safePct: 0, billPct: 100, tone: 'over' })
    expect(safeView({ ...d.safe_to_spend, funds_minor: 0, bills_minor: 0, safe_minor: 0 }).billPct).toBe(0)
  })
})

describe('topCategories', () => {
  it('sorts by % desc, skips unbudgeted and unspent, caps width at 100', () => {
    const top = topCategories(d.budget.categories, 'en')
    expect(top.map((c) => c.slug)).toEqual(['tickets', 'utilities', 'dining', 'groceries'])
    expect(top[0]).toMatchObject({ name: 'Tickets & Events', pct: 120, width: 100, tone: 'over' })
    expect(top[1].tone).toBe('warn')
    expect(topCategories(d.budget.categories, 'ka')[0].name).toBe('ბილეთები და გართობა')
    expect(topCategories(d.budget.categories, 'en', 6).some((c) => c.slug === 'health')).toBe(false)
  })
})

describe('mapRecent', () => {
  it('expense in a foreign currency shows the display amount and the original', () => {
    const r = mapRecent(d.recent[0], { currency: 'GEL', locale: 'en', today: d.today, t: en })
    expect(r).toMatchObject({ title: 'Cafe', sub: 'Dining · Today, 12:00', amount: '−32.34\u00a0₾', original: '$12.50', income: false, categorySlot: 4 })
  })
  it('income without category: note as title, personal tag, plus sign; ka formatting', () => {
    const r = mapRecent(d.recent[1], { currency: 'GEL', locale: 'ka', today: d.today, t: ka })
    expect(r.title).toBe('Freelance')
    expect(r.sub).toBe('შემოსავალი · გუშინ, 09:30 · პირადი')
    expect(r.amount).toBe(`+300,00${NB}₾`)
    expect(r.original).toBeNull()
    expect(r.income).toBe(true)
  })
})

describe('mapUpcoming', () => {
  const map = (i: number, t = en, locale: 'ka' | 'en' = 'en') => mapUpcoming(d.upcoming[i], i, { currency: 'GEL', locale, t })
  it('event: time and location, no amount', () => {
    expect(map(0)).toMatchObject({ day: 16, month: 'Dec', kind: 'event', sub: '11:00 · Aversi', amount: '', tone: 'muted', dimmed: false })
  })
  it('counted bill: warn ink and autopay', () => {
    expect(map(1)).toMatchObject({ sub: 'Autopay', amount: '−62.40\u00a0₾', tone: 'warn' })
  })
  it('paid bill is muted and says so', () => {
    expect(map(2)).toMatchObject({ sub: 'Paid · linked to expense', tone: 'muted' })
  })
  it('expected income is greyed and never counted', () => {
    expect(map(3)).toMatchObject({ sub: 'Not counted until received', amount: '+3,500.00\u00a0₾', dimmed: true })
    expect(map(3, ka, 'ka')).toMatchObject({ month: 'დეკ', sub: 'არ ითვლება ჩარიცხვამდე', amount: `+3${NB}500,00${NB}₾` })
  })
})

describe('buildEntry', () => {
  const base: EntryForm = { kind: 'expense', amount: '12,50', currency: 'GEL', category: 'groceries', merchant: ' Nikora ', note: '', date: '2026-12-13', scope: 'household' }
  it('builds an integer-minor POST body', () => {
    const { body, errors } = buildEntry(base, en)
    expect(errors).toEqual({})
    expect(body).toEqual({ kind: 'expense', amount_minor: 1250, currency: 'GEL', category: 'groceries', occurred_at: '2026-12-13', scope: 'household', merchant: 'Nikora' })
    expect(Number.isInteger(body!.amount_minor)).toBe(true)
  })
  it('parses grouped amounts without float error', () => {
    expect(buildEntry({ ...base, amount: '1 234,56' }, en).body!.amount_minor).toBe(123456)
    expect(buildEntry({ ...base, amount: '0.1' }, en).body!.amount_minor).toBe(10)
    expect(buildEntry({ ...base, amount: '2.675' }, en).body!.amount_minor).toBe(268)
  })
  it('validates amount, category (expense only) and date', () => {
    expect(buildEntry({ ...base, amount: '' }, en).errors.amount).toBe(en.dashboard.modal.amountError)
    expect(buildEntry({ ...base, amount: '0' }, en).errors.amount).toBeTruthy()
    expect(buildEntry({ ...base, amount: '-5' }, en).errors.amount).toBeTruthy()
    expect(buildEntry({ ...base, amount: 'abc' }, en).errors.amount).toBeTruthy()
    expect(buildEntry({ ...base, category: '' }, en).errors.category).toBe(en.dashboard.modal.categoryError)
    expect(buildEntry({ ...base, date: '' }, en).errors.date).toBeTruthy()
    const inc = buildEntry({ ...base, kind: 'income', category: 'groceries', merchant: '', note: 'Salary', scope: 'personal' }, en)
    expect(inc.errors).toEqual({})
    expect(inc.body).toEqual({ kind: 'income', amount_minor: 1250, currency: 'GEL', occurred_at: '2026-12-13', scope: 'personal', note: 'Salary' })
  })
})

describe('mapApiErrors', () => {
  it('maps API field names onto form fields', () => {
    expect(mapApiErrors({ amount_minor: 'must be > 0', category_id: 'unknown', occurred_at: 'bad date' }, 'invalid input')).toEqual({ amount: 'must be > 0', category: 'unknown', date: 'bad date' })
    expect(mapApiErrors({ bill_id: 'not found' }, 'invalid input')).toEqual({ form: 'bill_id: not found' })
    expect(mapApiErrors(undefined, 'Server error')).toEqual({ form: 'Server error' })
  })
})

describe('month / scope helpers', () => {
  it('monthNav stops at the current month and 24 months back', () => {
    expect(monthNav('2026-12', '2026-12')).toEqual({ prev: '2026-11', next: null, isCurrent: true })
    expect(monthNav('2026-01', '2026-12')).toEqual({ prev: '2025-12', next: '2026-02', isCurrent: false })
    expect(monthNav('2024-12', '2026-12').prev).toBeNull()
  })
  it('validates URL params', () => {
    expect(isMonth('2026-12')).toBe(true)
    expect(isMonth('2026-13')).toBe(false)
    expect(isMonth(null)).toBe(false)
    expect(isScope('personal')).toBe(true)
    expect(isScope('team')).toBe(false)
  })
  it('new entries go to the selected workspace (all → household)', () => {
    expect(scopeForTab('all')).toBe('household')
    expect(scopeForTab('personal')).toBe('personal')
    expect(scopeForTab('household')).toBe('household')
  })
})
