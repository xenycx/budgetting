import { describe, expect, it } from 'vitest'
import { buildSteps, firstOpen, parseBills, parseDay, progress, suggestedLimit, type GuideFacts } from './model'

const empty: GuideFacts = { role: 'ADMIN', openingBalanceMinor: 0, incomeRules: 0, bills: 0, budgetLimitMinor: 0, people: 1, calendarConnected: false }

describe('buildSteps', () => {
  it('admin sees six steps, none done on an empty household', () => {
    const s = buildSteps(empty)
    expect(s.map((x) => x.id)).toEqual(['balance', 'salary', 'bills', 'budgets', 'family', 'calendar'])
    expect(s.every((x) => !x.done)).toBe(true)
    expect(progress(s)).toEqual({ done: 0, total: 6, pct: 0 })
    expect(firstOpen(s)).toBe(0)
  })

  it('derives done steps from data', () => {
    const s = buildSteps({ ...empty, openingBalanceMinor: 250000, incomeRules: 1, bills: 2, people: 2 })
    expect(s.filter((x) => x.done).map((x) => x.id)).toEqual(['balance', 'salary', 'bills', 'family'])
    expect(progress(s)).toEqual({ done: 4, total: 6, pct: 67 })
    expect(firstOpen(s)).toBe(3) // budgets
  })

  it('a negative opening balance still counts as set; null does not', () => {
    expect(buildSteps({ ...empty, openingBalanceMinor: -500 })[0].done).toBe(true)
    expect(buildSteps({ ...empty, openingBalanceMinor: null })[0].done).toBe(false)
  })

  it('members only get salary and calendar', () => {
    const s = buildSteps({ ...empty, role: 'MEMBER', calendarConnected: true })
    expect(s).toEqual([
      { id: 'salary', done: false },
      { id: 'calendar', done: true },
    ])
    expect(firstOpen(s)).toBe(0)
  })

  it('firstOpen points at the last step when everything is done', () => {
    const s = buildSteps({ ...empty, role: 'MEMBER', incomeRules: 1, calendarConnected: true })
    expect(firstOpen(s)).toBe(1)
    expect(progress(s).pct).toBe(100)
  })
})

describe('parseBills', () => {
  it('ignores empty rows and parses ka/en amounts', () => {
    const r = parseBills([
      { name: 'ქირა', amount: '1 200,50', day: '1' },
      { name: '', amount: '', day: '' },
      { name: 'Internet', amount: '45', day: '18' },
    ])
    expect(r.errors).toEqual({})
    expect(r.bills).toEqual([
      { name: 'ქირა', amount_minor: 120050, due_day: 1 },
      { name: 'Internet', amount_minor: 4500, due_day: 18 },
    ])
  })

  it('reports the first problem per row', () => {
    const r = parseBills([
      { name: '', amount: '10', day: '1' },
      { name: 'Gas', amount: '0', day: '5' },
      { name: 'Water', amount: '12', day: '32' },
      { name: 'Phone', amount: 'abc', day: '' },
    ])
    expect(r.errors).toEqual({ 0: 'name', 1: 'amount', 2: 'day', 3: 'amount' })
    expect(r.bills).toEqual([])
  })
})

describe('helpers', () => {
  it('parseDay accepts 1–31 only', () => {
    expect(parseDay('25')).toBe(25)
    expect(parseDay(' 1 ')).toBe(1)
    expect(parseDay('0')).toBeNull()
    expect(parseDay('32')).toBeNull()
    expect(parseDay('2.5')).toBeNull()
    expect(parseDay('')).toBeNull()
  })

  it('suggests a limit for every category, with a fallback', () => {
    expect(suggestedLimit('groceries')).toBe(60000)
    expect(suggestedLimit('unknown')).toBe(10000)
  })
})
