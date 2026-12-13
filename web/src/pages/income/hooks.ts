// Small hooks shared by the Budgets and Income pages (owner: A10).
import { useCallback, useEffect, useRef, useState } from 'react'
import { LEDGER_CHANGED } from '../../api/agent'
import { getFxRates } from '../../api/fx'
import { fromGelMinor } from '../../api/income'
import type { Currency } from '../../design'

/** Runs `cb` when the agent (or another page) reports a ledger change. */
export function useLedgerChanged(cb: () => void) {
  const ref = useRef(cb)
  ref.current = cb
  useEffect(() => {
    const on = () => ref.current()
    window.addEventListener(LEDGER_CHANGED, on)
    return () => window.removeEventListener(LEDGER_CHANGED, on)
  }, [])
}

let ratesPromise: Promise<Record<string, number>> | null = null

/** Today's NBG rates (micros), fetched once per page load; failures retry on next use. */
function loadRates(): Promise<Record<string, number>> {
  if (!ratesPromise) {
    ratesPromise = getFxRates()
      .then((r) => Object.fromEntries(r.rates.map((x) => [x.code, x.rate_micros])))
      .catch((e) => {
        ratesPromise = null
        throw e
      })
  }
  return ratesPromise
}

/**
 * GEL → display currency at today's NBG rate (half-even), like the reports API does at the edge.
 * Until rates load (or if they fail) GEL figures stay in GEL, so a number is never shown in the
 * wrong currency.
 */
export function useDisplayMoney(display: Currency) {
  const [rates, setRates] = useState<Record<string, number> | null>(null)
  useEffect(() => {
    if (display === 'GEL') return
    let live = true
    loadRates()
      .then((r) => live && setRates(r))
      .catch(() => undefined)
    return () => {
      live = false
    }
  }, [display])
  const rate = display === 'GEL' ? 1_000_000 : (rates?.[display] ?? null)
  const fromGel = useCallback(
    (gelMinor: number): { minor: number; currency: Currency } => (rate && display !== 'GEL' ? { minor: fromGelMinor(gelMinor, rate), currency: display } : { minor: gelMinor, currency: 'GEL' }),
    [rate, display],
  )
  const rateOf = useCallback((code: string) => (code === 'GEL' ? 1_000_000 : (rates?.[code] ?? null)), [rates])
  return { fromGel, rateOf, ensureRates: () => loadRates().then(setRates).catch(() => undefined) }
}

/** `?month=YYYY-MM` is valid. */
export function isMonth(v: string | null): v is string {
  return !!v && /^\d{4}-(0[1-9]|1[0-2])$/.test(v)
}
