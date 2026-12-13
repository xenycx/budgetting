import type { CSSProperties } from 'react'
import { useI18n } from '../i18n'
import { formatMoney, moneyParts, type Currency } from './money'
import type { Tone } from './palette'

export type MoneySize = 'inherit' | 'sm' | 'md' | 'lg' | 'xl'

export interface MoneyProps {
  /** Integer minor units (tetri / cents). */
  minor: number
  currency: Currency | (string & {})
  /**
   * inherit = current font size; sm 14px; md 22px — plain mono string.
   * lg 32px / xl 58px — digit groups as separate spans, small muted decimals, symbol in Inter (§6.1).
   */
  size?: MoneySize
  /** Muted grey figure (e.g. expected income, original currency line). */
  muted?: boolean
  /** Prefix positive amounts with "+". Negative amounts always get "−". */
  signed?: boolean
  /** Status ink for the whole figure. */
  tone?: Tone
  /** Override the UI locale (defaults to the i18n locale). */
  locale?: 'ka' | 'en'
  className?: string
  style?: CSSProperties
}

/** Formatted money. Screen readers get the full formatMoney string; the visual parts are aria-hidden. */
export function Money({ minor, currency, size = 'sm', muted, signed, tone, locale, className, style }: MoneyProps) {
  const { locale: uiLocale } = useI18n()
  const loc = locale ?? uiLocale
  const cls = ['money', size !== 'inherit' && `money--${size}`, muted && 'money--muted', tone && `money--${tone}`, className].filter(Boolean).join(' ')

  if (size !== 'lg' && size !== 'xl') {
    return (
      <span className={cls} style={style}>
        {formatMoney(minor, currency, loc, { signed })}
      </span>
    )
  }

  const p = moneyParts(minor, currency, loc, { signed })
  return (
    <span className={cls} style={style}>
      <span className="money__vis" aria-hidden="true">
        {(p.sign || p.prefix) && <span className="money__pre">{p.sign + p.prefix}</span>}
        {p.groups.map((g, i) => (
          <span key={i} style={i && !p.groupSep ? { marginLeft: '0.22em' } : undefined}>
            {i ? p.groupSep + g : g}
          </span>
        ))}
        <span className="money__dec">{p.decimals}</span>
        {p.suffix && <span className="money__sym">{p.suffix}</span>}
      </span>
      <span className="sr-only">{p.text}</span>
    </span>
  )
}
