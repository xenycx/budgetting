// Dashboard (design/canvas/Main.dc.html): month selector + workspace tabs, Safe-to-Spend hero,
// monthly budget, recent transactions, next 14 days, Add Entry (undo toast), Customize panel.
import { useEffect, useRef, useState } from 'react'
import { useSearchParams } from 'react-router-dom'
import { ApiError } from '../../api/client'
import { LEDGER_CHANGED } from '../../api/agent'
import type { BudgetCategory } from '../../api/dashboard'
import type { Scope, ScopeFilter } from '../../api/ledger'
import { AppShell, useShell } from '../../components'
import { Button, EmptyState, Glass, Icon, IconButton, Tabs, monthLabel, usePreferences } from '../../design'
import { useI18n } from '../../i18n'
import { BudgetCard, DashboardSkeleton, RecentCard, SafeCard, UpcomingCard } from './cards'
import { InsightsRow } from './InsightsRow'
import { CustomizeDrawer } from './CustomizeDrawer'
import { isMonth, isScope, monthNav, scopeForTab, tbilisiMonth, tbilisiToday } from './model'
import { useDashboard, useFxRates } from './useDashboard'
import './dashboard.css'

export default function DashboardPage() {
  const { t } = useI18n()
  const d = t.dashboard
  const [params, setParams] = useSearchParams()
  const monthParam = params.get('month')
  const scopeParam = params.get('scope')
  const scope: ScopeFilter = isScope(scopeParam) ? scopeParam : 'all'
  const { prefs, loaded } = usePreferences()
  const dash = useDashboard(isMonth(monthParam) ? monthParam : undefined, scope, loaded ? prefs.display_currency : undefined)
  const rates = useFxRates()
  const [cust, setCust] = useState(false)
  const [newId, setNewId] = useState<string | null>(null)

  const data = dash.data
  const today = data?.today ?? tbilisiToday()
  const current = today.slice(0, 7) || tbilisiMonth()
  const month = isMonth(monthParam) ? monthParam : current
  const nav = monthNav(month, current)

  useEffect(() => {
    document.title = `${d.title} · ${t.app.name}`
  }, [d.title, t.app.name])

  const setParam = (k: 'month' | 'scope', v: string | null) => {
    const next = new URLSearchParams(params)
    if (v == null || (k === 'scope' && v === 'all') || (k === 'month' && v === current)) next.delete(k)
    else next.set(k, v)
    setParams(next, { replace: true })
  }

  // The undo toast outlives this render: always reload with the latest month/scope/currency.
  const reloadRef = useRef(dash.reload)
  useEffect(() => {
    reloadRef.current = dash.reload
  }, [dash.reload])

  // Quick-add, the agent drawer and the income page announce ledger changes; refresh the numbers
  // and highlight a row that was just added.
  useEffect(() => {
    const on = (e: Event) => {
      const tx = (e as CustomEvent<{ tx?: { id: string } }>).detail?.tx
      setNewId(tx?.id ?? null)
      void reloadRef.current()
    }
    window.addEventListener(LEDGER_CHANGED, on)
    return () => window.removeEventListener(LEDGER_CHANGED, on)
  }, [])

  const w = prefs.widgets
  const toolbar = (
    <>
      <div className="dash-toolbar__left">
        <div className="dash-month">
          <IconButton icon="chevron-left" label={d.prevMonth} disabled={!nav.prev} onClick={() => nav.prev && setParam('month', nav.prev)} />
          <h1 className="dash-month__label" aria-live="polite">
            {monthLabel(month, t.shell)}
          </h1>
          <IconButton icon="chevron-right" label={d.nextMonth} disabled={!nav.next} onClick={() => nav.next && setParam('month', nav.next)} />
        </div>
        <Tabs<ScopeFilter>
          label={d.wsLabel}
          value={scope}
          onChange={(v) => setParam('scope', v)}
          options={[
            { value: 'all', label: d.ws.all },
            { value: 'personal', label: d.ws.personal },
            { value: 'household', label: d.ws.household },
          ]}
        />
        {!nav.isCurrent && <span className="dash-asof fade-in">{d.asOfToday}</span>}
      </div>
      <div className="dash-toolbar__right">
        <Button variant="glass" onClick={() => setCust(true)} className="dash-cust-btn">
          <Icon name="palette" size={15} strokeWidth={1.8} color="var(--accent)" />
          {d.customize}
        </Button>
        <AddButton scope={scopeForTab(scope)} categories={data?.budget.categories} disabled={!data} />
      </div>
    </>
  )

  let body
  if (!data && dash.error) {
    const msg = dash.error instanceof ApiError ? dash.error.message : ''
    body = (
      <Glass pad="md" className="in">
        <EmptyState
          icon="alert"
          title={d.loadError}
          body={msg || t.common.error}
          action={
            <Button size="sm" icon="undo" onClick={() => void dash.reload()}>
              {t.common.retry}
            </Button>
          }
        />
      </Glass>
    )
  } else if (!data) {
    body = <DashboardSkeleton />
  } else {
    let i = 0
    body = (
      <div className="dash-grid" aria-busy={dash.loading || undefined}>
        <div className="dash-rowset">
          <SafeCard data={data} metric={prefs.chart.metric} type={prefs.chart.type} showChart={w.hero} rates={rates} index={++i} />
          {w.budget && <BudgetCard data={data} index={++i} />}
        </div>
        {(w.recent || w.upcoming) && (
          <div className="dash-rowset dash-rowset--lists">
            {w.recent && <RecentWithAdd data={data} newId={newId} scope={scopeForTab(scope)} index={++i} />}
            {w.upcoming && <UpcomingCard data={data} index={++i} />}
          </div>
        )}
        <InsightsRow data={data} index={++i} />
        {dash.error != null && (
          <p className="ui-field__error" role="alert" style={{ margin: 0 }}>
            {dash.error instanceof ApiError ? dash.error.message : t.common.error}
          </p>
        )}
      </div>
    )
  }

  return (
    <AppShell toolbar={toolbar} mainClassName="dash-main">
      {body}
      <CustomizeDrawer open={cust} onClose={() => setCust(false)} />
    </AppShell>
  )
}

// Rendered inside <AppShell>, so they can reach the shell's quick-add form.
function AddButton({ scope, categories, disabled }: { scope: Scope; categories?: BudgetCategory[]; disabled?: boolean }) {
  const { t } = useI18n()
  const { openAdd } = useShell()
  return (
    <Button variant="primary" icon="plus" className="dash-add" onClick={() => openAdd({ scope, categories })} aria-label={t.dashboard.add} disabled={disabled}>
      {t.dashboard.addShort}
    </Button>
  )
}

function RecentWithAdd({ data, newId, scope, index }: { data: Parameters<typeof RecentCard>[0]['data']; newId: string | null; scope: Scope; index: number }) {
  const { openAdd, openEdit } = useShell()
  return (
    <RecentCard
      data={data}
      newId={newId}
      onAdd={() => openAdd({ scope, categories: data.budget.categories })}
      onOpen={(tx) => openEdit(tx, { scope, categories: data.budget.categories })}
      index={index}
    />
  )
}
