import { lazy, Suspense, useEffect } from 'react'
import { BrowserRouter, Navigate, Route, Routes } from 'react-router-dom'
import { I18nProvider, useI18n } from './i18n'
import { RequireAuth, SessionProvider, useSession } from './app/session'

const DashboardPage = lazy(() => import('./pages/dashboard'))
const BudgetsPage = lazy(() => import('./pages/budgets'))
const IncomePage = lazy(() => import('./pages/income'))
const LoginPage = lazy(() => import('./pages/login'))
const LandingPage = lazy(() => import('./pages/landing'))
const SetupPage = lazy(() => import('./pages/setup'))
const FamilyPage = lazy(() => import('./pages/family'))
const InsightsPage = lazy(() => import('./pages/insights'))
const SettingsPage = lazy(() => import('./pages/settings'))

// Keep the UI language in step with the signed-in user's saved locale.
function LocaleSync() {
  const { me } = useSession()
  const { setLocale } = useI18n()
  useEffect(() => {
    if (me?.locale) setLocale(me.locale)
  }, [me?.locale, setLocale])
  return null
}

// `/`: the public landing page when signed out, the dashboard when signed in.
function Home() {
  const { status, me, loading } = useSession()
  if (loading && !me) return null
  if (!me && !status?.needs_setup) return <LandingPage />
  return (
    <RequireAuth>
      <DashboardPage />
    </RequireAuth>
  )
}

export function App() {
  return (
    <I18nProvider>
      <BrowserRouter>
        <SessionProvider>
          <LocaleSync />
          <Suspense fallback={<div className="app-bg" />}>
            <Routes>
              <Route path="/login" element={<LoginPage />} />
              <Route path="/setup" element={<SetupPage />} />
              <Route path="/" element={<Home />} />
              <Route path="/budgets" element={<RequireAuth><BudgetsPage /></RequireAuth>} />
              <Route path="/income" element={<RequireAuth><IncomePage /></RequireAuth>} />
              <Route path="/insights" element={<RequireAuth><InsightsPage /></RequireAuth>} />
              <Route path="/settings" element={<RequireAuth><SettingsPage /></RequireAuth>} />
              <Route path="/family" element={<RequireAuth><FamilyPage /></RequireAuth>} />
              <Route path="*" element={<Navigate to="/" replace />} />
            </Routes>
          </Suspense>
        </SessionProvider>
      </BrowserRouter>
    </I18nProvider>
  )
}
