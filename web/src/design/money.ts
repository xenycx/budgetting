// Money formatting and parsing (docs/CONVENTIONS.md › Money). Mirrors Go internal/money:
//   formatMoney ⇔ money.Format, parseAmount ⇔ money.ParseMinor (scale 2, half-even).
// Integer / string arithmetic only — never floats for money.

export type Currency = 'GEL' | 'USD' | 'EUR'
export type MoneyLocale = 'ka' | 'en'

export const CURRENCIES: readonly Currency[] = ['GEL', 'USD', 'EUR']

const NBSP = ' '
const MINUS = '−'

export function currencySymbol(c: Currency | string): string {
  switch (c) {
    case 'GEL':
      return '₾'
    case 'USD':
      return '$'
    case 'EUR':
      return '€'
  }
  return c
}

/** True when the symbol is written before the number ($, €); GEL's ₾ is a suffix. */
export function isPrefixCurrency(c: Currency | string): boolean {
  return c === 'USD' || c === 'EUR'
}

function separators(locale: MoneyLocale | string): { group: string; dec: string } {
  return locale === 'ka' ? { group: NBSP, dec: ',' } : { group: ',', dec: '.' }
}

/** Splits |minor| into whole-unit digits and the 2-digit fraction, using string arithmetic. */
function splitMinor(minor: number): { neg: boolean; whole: string; frac: string } {
  let m = minor
  if (!Number.isFinite(m)) m = 0
  if (!Number.isInteger(m)) m = Math.round(m) // defensive: API always sends integers
  const neg = m < 0
  const digits = String(Math.abs(m)).padStart(3, '0')
  return { neg, whole: digits.slice(0, -2).replace(/^0+(?=\d)/, ''), frac: digits.slice(-2) }
}

/** Splits a digit string into groups of three from the right: "1234567" → ["1","234","567"]. */
export function digitGroups(whole: string): string[] {
  const out: string[] = []
  for (let i = whole.length; i > 0; i -= 3) out.unshift(whole.slice(Math.max(0, i - 3), i))
  return out.length ? out : ['0']
}

/**
 * Formats integer minor units exactly like Go money.Format:
 *   ka: "3 572,60 ₾", "$3 572,60" (NBSP groups, comma decimals)
 *   en: "3,572.60 ₾", "$3,572.60"
 * NBSP before ₾ in both locales; negative gets a leading U+2212 before any prefix ("−$12.50").
 * `signed` adds "+" to positive amounts (not part of Go's Format).
 */
export function formatMoney(minor: number, currency: Currency | string, locale: MoneyLocale | string, opts?: { signed?: boolean }): string {
  const { group, dec } = separators(locale)
  const { neg, whole, frac } = splitMinor(minor)
  const body = digitGroups(whole).join(group) + dec + frac
  const sign = neg ? MINUS : opts?.signed && minor > 0 ? '+' : ''
  if (isPrefixCurrency(currency)) return sign + currencySymbol(currency) + body
  return sign + body + NBSP + currencySymbol(currency)
}

/** Whole units rounded half-even, grouped, no currency: axis labels ("3 573" / "3,573"). */
export function formatWhole(minor: number, locale: MoneyLocale | string): string {
  const { group } = separators(locale)
  const { neg, whole, frac } = splitMinor(minor)
  let w = BigInt(whole)
  const f = Number(frac)
  if (f > 50 || (f === 50 && w % 2n === 1n)) w += 1n
  const s = digitGroups(w.toString()).join(group)
  return (neg && w > 0n ? MINUS : '') + s
}

/** Parts for the large digit-group rendering used by <Money size="lg|xl">. */
export interface MoneyParts {
  sign: string // "", "−" or "+"
  prefix: string // "$", "€" or ""
  groups: string[] // ["3", "572"]
  groupSep: string // "" for ka (rendered as a margin), "," for en
  decimals: string // ",60" / ".60"
  suffix: string // "₾" or ""
  text: string // the full formatMoney string (for aria-label / copy)
}

export function moneyParts(minor: number, currency: Currency | string, locale: MoneyLocale | string, opts?: { signed?: boolean }): MoneyParts {
  const { dec } = separators(locale)
  const { neg, whole, frac } = splitMinor(minor)
  const prefix = isPrefixCurrency(currency) ? currencySymbol(currency) : ''
  return {
    sign: neg ? MINUS : opts?.signed && minor > 0 ? '+' : '',
    prefix,
    groups: digitGroups(whole),
    groupSep: locale === 'ka' ? '' : ',',
    decimals: dec + frac,
    suffix: prefix ? '' : currencySymbol(currency),
    text: formatMoney(minor, currency, locale, opts),
  }
}

/**
 * Parses a user-typed decimal amount into minor units (scale 2), mirroring Go money.ParseDecimal:
 * - spaces, NBSP, U+202F and "_" are ignored as group separators;
 * - "." or "," is the decimal separator; when both appear, the last one is decimal;
 *   more than one "," without a "." is invalid ("1,2,3");
 * - more than 2 decimals are rounded half-even ("0.015" → 2, "0.025" → 2);
 * - exponents, fractions and anything non-decimal → null.
 * A leading sign is accepted (as in Go); callers check `> 0` where needed.
 * Returns null for invalid input or values outside the safe-integer range.
 */
export function parseAmount(input: string): number | null {
  let s = input.trim().replace(/[   _]/g, '')
  if (s === '') return null
  const lastDot = s.lastIndexOf('.')
  const lastComma = s.lastIndexOf(',')
  if (lastDot >= 0 && lastComma >= 0) {
    if (lastDot > lastComma) s = s.replace(/,/g, '')
    else s = s.replace(/\./g, '').replace(',', '.')
  } else if (lastComma >= 0) {
    if (s.indexOf(',') !== lastComma) return null
    s = s.replace(',', '.')
  }
  const m = /^([+-]?)(\d*)(?:\.(\d*))?$/.exec(s)
  if (!m) return null
  const [, sign, intPart, fracPart = ''] = m
  if (intPart === '' && fracPart === '') return null
  const kept = (fracPart + '00').slice(0, 2)
  const rest = fracPart.slice(2)
  let v = BigInt((intPart || '0') + kept)
  if (rest.length) {
    const first = rest.charCodeAt(0) - 48
    const tail = /[1-9]/.test(rest.slice(1))
    if (first > 5 || (first === 5 && (tail || v % 2n === 1n))) v += 1n
  }
  if (sign === '-') v = -v
  if (v > BigInt(Number.MAX_SAFE_INTEGER) || v < -BigInt(Number.MAX_SAFE_INTEGER)) return null
  const n = Number(v)
  return Object.is(n, -0) ? 0 : n
}

/** Minor units → plain machine decimal ("1234.50"), e.g. to prefill an input. */
export function minorToDecimal(minor: number, locale: MoneyLocale | string = 'en'): string {
  const { neg, whole, frac } = splitMinor(minor)
  return (neg ? '-' : '') + whole + (locale === 'ka' ? ',' : '.') + frac
}
