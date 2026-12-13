// Admin Household page inside the app: Members (whitelist) and Household settings tabs.
import { useEffect, useState } from 'react'
import { useNavigate } from 'react-router-dom'
import { getHousehold, type Household } from '../../api/setup'
import { AppShell } from '../../components'
import { Button, dayMonth, Glass, showToast, Tabs } from '../../design'
import { useI18n } from '../../i18n'
import { HouseholdForm } from './HouseholdForm'
import { InviteList } from './InviteList'

type Tab = 'members' | 'household'

export function HouseholdPage({ tab }: { tab: Tab }) {
  const { t } = useI18n()
  const s = t.setup
  const navigate = useNavigate()
  const [hh, setHh] = useState<Household | null>(null)

  useEffect(() => {
    document.title = `${s.pageTitle} · ${t.shell.brand}`
  }, [s.pageTitle, t.shell.brand])
  useEffect(() => {
    getHousehold()
      .then(setHh)
      .catch(() => undefined)
  }, [])

  return (
    <AppShell
      toolbar={
        <>
          <h1 className="pg-title">{s.pageTitle}</h1>
          <Tabs<Tab>
            label={s.tabsLabel}
            value={tab}
            onChange={(v) => navigate(`/setup?tab=${v}`, { replace: true })}
            options={[
              { value: 'members', label: s.tabs.members, icon: 'users' },
              { value: 'household', label: s.tabs.household, icon: 'settings' },
            ]}
          />
        </>
      }
    >
      <div className="hh-wrap" role="tabpanel">
        {tab === 'members' ? (
          <Glass as="section" pad="md" animateIn className="hh-card" aria-labelledby="hh-members-title">
            <div>
              <h2 id="hh-members-title" className="hh-card__title">
                {s.membersTitle}
              </h2>
              <p className="hh-card__sub">{s.membersSub}</p>
            </div>
            <InviteList label={s.inviteLabel} />
          </Glass>
        ) : (
          <Glass as="section" pad="md" animateIn className="hh-card" aria-labelledby="hh-house-title">
            <div>
              <h2 id="hh-house-title" className="hh-card__title">
                {s.householdTitle}
              </h2>
              <p className="hh-card__sub">{s.householdSub}</p>
              {hh?.setup_completed_at && <p className="hh-card__sub dim">{s.completedAt(dayMonth(hh.setup_completed_at, t.shell) + ' ' + hh.setup_completed_at.slice(0, 4))}</p>}
            </div>
            <HouseholdForm
              mode="settings"
              onSaved={(h) => {
                setHh(h)
                showToast({ message: s.saved })
              }}
              renderFooter={({ saving, submit }) => (
                <div className="su-foot su-foot--end">
                  <Button variant="primary" loading={saving} onClick={submit}>
                    {t.common.save}
                  </Button>
                </div>
              )}
            />
          </Glass>
        )}
      </div>
    </AppShell>
  )
}
