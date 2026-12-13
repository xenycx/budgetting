import { createContext, useCallback, useContext, useEffect, useState, type ReactNode } from 'react'
import { Navigate, useLocation } from 'react-router-dom'
import { ApiError, get, post } from '../api/client'

// Shapes from docs/api/setup-auth.md
export interface SetupStatus {
  needs_setup: boolean
  google: { configured: boolean; source: string; redirect_uri: string }
  ai: { configured: boolean; provider: string; source: string; model: string }
  household_configured: boolean
  fake_google: boolean
}

export interface Me {
  id: string
  email: string
  name: string
  role: 'ADMIN' | 'MEMBER'
  locale: 'ka' | 'en'
  avatar_url: string
}

interface SessionValue {
  status: SetupStatus | null
  me: Me | null
  loading: boolean
  refresh: () => Promise<void>
  logout: () => Promise<void>
}

const Ctx = createContext<SessionValue | null>(null)

export function SessionProvider({ children }: { children: ReactNode }) {
  const [status, setStatus] = useState<SetupStatus | null>(null)
  const [me, setMe] = useState<Me | null>(null)
  const [loading, setLoading] = useState(true)

  const refresh = useCallback(async () => {
    setLoading(true)
    try {
      const st = await get<SetupStatus>('/api/setup/status')
      setStatus(st)
      if (st.needs_setup) {
        setMe(null)
      } else {
        try {
          setMe(await get<Me>('/api/me'))
        } catch (e) {
          if (e instanceof ApiError && (e.status === 401 || e.status === 409)) setMe(null)
          else throw e
        }
      }
    } finally {
      setLoading(false)
    }
  }, [])

  const logout = useCallback(async () => {
    try {
      await post('/auth/logout')
    } finally {
      setMe(null)
      window.location.assign('/login')
    }
  }, [])

  useEffect(() => {
    refresh().catch(() => setLoading(false))
  }, [refresh])

  return <Ctx.Provider value={{ status, me, loading, refresh, logout }}>{children}</Ctx.Provider>
}

export function useSession(): SessionValue {
  const v = useContext(Ctx)
  if (!v) throw new Error('useSession outside SessionProvider')
  return v
}

/** Route guard: no admin yet → /setup; signed out → /login; household not configured (admin) → /setup?step=3. */
export function RequireAuth({ children }: { children: ReactNode }) {
  const { status, me, loading } = useSession()
  const loc = useLocation()
  if (loading && !me) return null // wait until /api/me has answered, not just setup status
  if (status?.needs_setup) return <Navigate to="/setup" replace />
  if (!me) return <Navigate to={`/login?next=${encodeURIComponent(loc.pathname + loc.search)}`} replace />
  if (me.role === 'ADMIN' && status && !status.household_configured) return <Navigate to="/setup?step=3" replace />
  return <>{children}</>
}
