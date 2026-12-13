import { lazy, Suspense, useEffect } from 'react'
import { BrowserRouter, Route, Routes } from 'react-router-dom'
import { I18nProvider, useI18n } from './i18n'
import { RequireAuth, SessionProvider, useSession } from './app/session'

const DashboardPage = lazy(() => import('./pages/dashboard'))
const BudgetsPage = lazy(() => import('./pages/budgets'))
const IncomePage = lazy(() => import('./pages/income'))
const LoginPage = lazy(() => import('./pages/login'))
const SetupPage = lazy(() => import('./pages/setup'))

// Keep the UI language in step with the signed-in user's saved locale.
function LocaleSync() {
  const { me } = useSession()
  const { setLocale } = useI18n()
  useEffect(() => {
    if (me?.locale) setLocale(me.locale)
  }, [me?.locale, setLocale])
  return null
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
              <Route path="/" element={<RequireAuth><DashboardPage /></RequireAuth>} />
              <Route path="/budgets" element={<RequireAuth><BudgetsPage /></RequireAuth>} />
              <Route path="/income" element={<RequireAuth><IncomePage /></RequireAuth>} />
              <Route path="*" element={<RequireAuth><DashboardPage /></RequireAuth>} />
            </Routes>
          </Suspense>
        </SessionProvider>
      </BrowserRouter>
    </I18nProvider>
  )
}
