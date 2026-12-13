// Household preferences (setup step 3 and the admin Household tab): primary currency, default
// language, opening cash balance. PUT /api/household.
import { useEffect, useState, type ReactNode } from 'react'
import { ApiError } from '../../api/client'
import { getHousehold, putHousehold, type Household } from '../../api/setup'
import { AmountInput, currencySymbol, CURRENCIES, Field, Input, minorToDecimal, parseAmount, Segmented, showToast, type Currency } from '../../design'
import { useI18n, type Locale } from '../../i18n'

export interface HouseholdFormProps {
  mode: 'wizard' | 'settings'
  onSaved: (h: Household) => void | Promise<void>
  renderFooter: (p: { saving: boolean; submit: () => void }) => ReactNode
}

/** Groups an integer with thin separators for the "stored as minor units" line. */
function groupInt(n: number, locale: Locale): string {
  const s = String(Math.abs(n))
  const g = s.replace(/\B(?=(\d{3})+(?!\d))/g, locale === 'ka' ? ' ' : ',')
  return (n < 0 ? '−' : '') + g
}

export function HouseholdForm({ mode, onSaved, renderFooter }: HouseholdFormProps) {
  const { t, locale } = useI18n()
  const s = t.setup
  const [cur, setCur] = useState<Currency>('GEL')
  const [lang, setLang] = useState<Locale>(locale)
  const [opening, setOpening] = useState('')
  const [openingAt, setOpeningAt] = useState('')
  const [err, setErr] = useState<string | null>(null)
  const [saving, setSaving] = useState(false)

  useEffect(() => {
    let live = true
    getHousehold()
      .then((h) => {
        if (!live) return
        setCur(h.primary_currency)
        if (h.configured || mode === 'settings') setLang(h.default_locale)
        if (h.opening_balance_minor) setOpening(minorToDecimal(h.opening_balance_minor, locale))
        if (h.opening_balance_at) setOpeningAt(h.opening_balance_at.slice(0, 10))
      })
      .catch(() => undefined)
    return () => {
      live = false
    }
  }, [])

  const minor = opening.trim() === '' ? 0 : parseAmount(opening)

  const submit = async () => {
    if (minor === null) {
      setErr(s.invalidAmount)
      return
    }
    setErr(null)
    setSaving(true)
    try {
      const h = await putHousehold({
        primary_currency: cur,
        default_locale: lang,
        opening_balance_minor: minor,
        ...(mode === 'settings' && openingAt ? { opening_balance_at: `${openingAt}T00:00:00+04:00` } : {}),
      })
      await onSaved(h)
    } catch (e) {
      if (e instanceof ApiError && e.fields?.opening_balance_minor) setErr(s.invalidAmount)
      else showToast({ message: e instanceof ApiError ? `${s.saveFailed} (${e.message})` : s.saveFailed, tone: 'over' })
    } finally {
      setSaving(false)
    }
  }

  return (
    <form
      className="su-form"
      onSubmit={(e) => {
        e.preventDefault()
        void submit()
      }}
    >
      <div className="su-field">
        <div className="su-field__label" id="su-cur-label">
          {s.currency}
        </div>
        <div className="su-curs" role="group" aria-labelledby="su-cur-label">
          {CURRENCIES.map((c) => (
            <button key={c} type="button" aria-pressed={cur === c} className="su-cur" onClick={() => setCur(c)}>
              <span className="su-cur__sym latin">{currencySymbol(c)}</span>
              <span className="num su-cur__code">{c}</span>
            </button>
          ))}
        </div>
      </div>

      <div className="su-field">
        <div className="su-field__label">{s.language}</div>
        <Segmented<Locale>
          label={s.language}
          variant="inset"
          value={lang}
          onChange={setLang}
          options={[
            { value: 'ka', label: 'ქართული' },
            { value: 'en', label: 'English' },
          ]}
        />
      </div>

      <Field label={s.opening} error={err ?? undefined} hint={<span className="num">{`${s.stored} ${groupInt(minor ?? 0, locale)} ${s.minorUnit[cur]}`}</span>}>
        <AmountInput value={opening} onChange={setOpening} currency={cur} placeholder={locale === 'ka' ? '0,00' : '0.00'} />
      </Field>

      {mode === 'settings' && (
        <Field label={s.openingAt}>
          <Input type="date" value={openingAt} onChange={(e) => setOpeningAt(e.target.value)} />
        </Field>
      )}

      {renderFooter({ saving, submit: () => void submit() })}
      <button type="submit" hidden aria-hidden="true" tabIndex={-1} />
    </form>
  )
}
