// /setup — wizard (Setup.dc.html) while no admin exists or the household is unfinished. Afterwards
// the old Household page links go to /family (?tab=members) and /settings (anything else).
import { useEffect, useState } from 'react'
import { Navigate, useSearchParams } from 'react-router-dom'
import { useSession } from '../../app/session'
import { Spinner } from '../../design'
import { useI18n } from '../../i18n'
import { Wizard } from './Wizard'
import './setup.css'

export default function SetupPage() {
  const { t } = useI18n()
  const { status, me, loading } = useSession()
  const [params] = useSearchParams()
  // Once step 3 is saved the session flips to household_configured; keep the wizard's "ready" screen.
  const [finished, setFinished] = useState(false)

  // The Household page sets its own title; only the wizard / loading states use the setup title.
  const wizard = !status || status.needs_setup || !status.household_configured || finished
  useEffect(() => {
    if (wizard) document.title = t.setup.title
  }, [wizard, t.setup.title])

  if (!status) {
    return (
      <div className="app-bg su-center">
        <Spinner size={20} label={t.app.loading} />
      </div>
    )
  }
  if (status.needs_setup) return <Wizard mode="fresh" initialStep={params.get('step') === '2' ? 2 : 1} />
  if (loading && !me) return <div className="app-bg" />
  if (!me) return <Navigate to={`/login?next=${encodeURIComponent('/setup' + (params.toString() ? '?' + params.toString() : ''))}`} replace />
  if (me.role !== 'ADMIN') return <Navigate to="/" replace />
  if (!status.household_configured || finished) return <Wizard mode="admin" initialStep={params.get('step') === '2' ? 2 : 3} onFinished={() => setFinished(true)} />
  return <Navigate to={params.get('tab') === 'members' ? '/family' : '/settings'} replace />
}
