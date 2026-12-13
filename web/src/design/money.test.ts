import { describe, expect, it } from 'vitest'
import { digitGroups, formatMoney, formatWhole, minorToDecimal, moneyParts, parseAmount } from './money'

const NBSP = ' '

// Vectors ported from internal/money/money_test.go (TestFormat).
describe('formatMoney (mirrors Go money.Format)', () => {
  const cases: [number, string, string, string][] = [
    [357260, 'GEL', 'ka', `3${NBSP}572,60${NBSP}₾`],
    [357260, 'GEL', 'en', `3,572.60${NBSP}₾`],
    [357260, 'USD', 'en', '$3,572.60'],
    [357260, 'EUR', 'ka', `€3${NBSP}572,60`],
    [-1250, 'GEL', 'en', `−12.50${NBSP}₾`],
    [5, 'USD', 'en', '$0.05'],
    [123456789, 'GEL', 'en', `1,234,567.89${NBSP}₾`],
    [0, 'GEL', 'ka', `0,00${NBSP}₾`],
  ]
  it.each(cases)('%i %s %s', (m, c, l, want) => {
    expect(formatMoney(m, c, l)).toBe(want)
  })

  it('puts the sign before a prefix symbol', () => {
    expect(formatMoney(-1250, 'USD', 'en')).toBe('−$12.50')
  })

  it('signed adds + to positives only', () => {
    expect(formatMoney(100, 'GEL', 'en', { signed: true })).toBe(`+1.00${NBSP}₾`)
    expect(formatMoney(0, 'GEL', 'en', { signed: true })).toBe(`0.00${NBSP}₾`)
    expect(formatMoney(-100, 'GEL', 'en', { signed: true })).toBe(`−1.00${NBSP}₾`)
  })

  it('handles large safe integers exactly', () => {
    expect(formatMoney(900719925474099, 'USD', 'en')).toBe('$9,007,199,254,740.99')
  })
})

describe('moneyParts', () => {
  it('splits for the large rendering', () => {
    const ka = moneyParts(552188, 'GEL', 'ka')
    expect(ka).toMatchObject({ sign: '', prefix: '', groups: ['5', '521'], groupSep: '', decimals: ',88', suffix: '₾' })
    const en = moneyParts(-123456789, 'USD', 'en')
    expect(en).toMatchObject({ sign: '−', prefix: '$', groups: ['1', '234', '567'], groupSep: ',', decimals: '.89', suffix: '' })
  })
  it('digitGroups', () => {
    expect(digitGroups('0')).toEqual(['0'])
    expect(digitGroups('1234567')).toEqual(['1', '234', '567'])
  })
})

describe('formatWhole (half-even)', () => {
  it('rounds to whole units', () => {
    expect(formatWhole(357260, 'en')).toBe('3,573')
    expect(formatWhole(250, 'en')).toBe('2') // 2.50 → 2 (even)
    expect(formatWhole(350, 'en')).toBe('4') // 3.50 → 4 (even)
    expect(formatWhole(100000000, 'ka')).toBe(`1${NBSP}000${NBSP}000`)
    expect(formatWhole(-49, 'en')).toBe('0')
  })
})

// Vectors ported from internal/money/money_test.go (TestParseMinor).
describe('parseAmount (mirrors Go money.ParseMinor)', () => {
  const ok: [string, number][] = [
    ['12', 1200],
    ['12.5', 1250],
    ['12,50', 1250],
    ['1 234.56', 123456],
    ['1,234.56', 123456],
    ['1.234,56', 123456],
    ['-3.40', -340],
    ['0.005', 0],
    ['0.015', 2],
    ['0.025', 2],
    ['0.0251', 3],
    ['-0.015', -2],
    ['-0.025', -2],
    [`1${NBSP}234,5`, 123450],
    ['1 234,56', 123456],
    ['1_000', 100000],
    ['  7  ', 700],
    ['.5', 50],
  ]
  it.each(ok)('%s → %i', (s, want) => {
    expect(parseAmount(s)).toBe(want)
  })

  const bad = ['', 'abc', '1e5', '1,2,3', '99999999999999999999', '12a', '--1', '1/2', '0x10', '.', '−5']
  it.each(bad)('%s → null', (s) => {
    expect(parseAmount(s)).toBeNull()
  })

  it('round-trips with minorToDecimal', () => {
    expect(parseAmount(minorToDecimal(123456))).toBe(123456)
    expect(parseAmount(minorToDecimal(-5, 'ka'))).toBe(-5)
  })
})
