import { useCallback, useEffect, useRef, useState } from 'react'
import { getDashboard, type Dashboard } from '../../api/dashboard'
import { getFxRates, type FxRates } from '../../api/fx'
import type { Currency, ScopeFilter } from '../../api/ledger'

export interface DashboardState {
  data: Dashboard | null
  error: unknown
  loading: boolean
  /** Refetch (keeps the current data on screen while loading). */
  reload: () => Promise<void>
}

/** GET /api/dashboard for (month, scope, cur); stale responses are ignored. */
export function useDashboard(month: string | undefined, scope: ScopeFilter, cur: Currency | undefined): DashboardState {
  const [data, setData] = useState<Dashboard | null>(null)
  const [error, setError] = useState<unknown>(null)
  const [loading, setLoading] = useState(true)
  const req = useRef(0)

  const reload = useCallback(async () => {
    const id = ++req.current
    setLoading(true)
    try {
      const d = await getDashboard({ month, scope, cur })
      if (id === req.current) {
        setData(d)
        setError(null)
      }
    } catch (e) {
      if (id === req.current) setError(e)
    } finally {
      if (id === req.current) setLoading(false)
    }
  }, [month, scope, cur])

  useEffect(() => {
    void reload()
  }, [reload])

  return { data, error, loading, reload }
}

/** Today's NBG rates for the footnote (optional; failures are ignored). */
export function useFxRates(): FxRates | null {
  const [rates, setRates] = useState<FxRates | null>(null)
  useEffect(() => {
    let alive = true
    getFxRates()
      .then((r) => alive && setRates(r))
      .catch(() => undefined)
    return () => {
      alive = false
    }
  }, [])
  return rates
}
