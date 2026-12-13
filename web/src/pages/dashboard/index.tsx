// Dashboard (design/canvas/Main.dc.html): month selector + workspace tabs, Safe-to-Spend hero,
// monthly budget, recent transactions, next 14 days, Add Entry (undo toast), Customize panel.
import { useCallback, useEffect, useRef, useState } from 'react'
import { useSearchParams } from 'react-router-dom'
import { ApiError } from '../../api/client'
import { LEDGER_CHANGED } from '../../api/agent'
import { deleteTransaction, type ScopeFilter, type Transaction } from '../../api/ledger'
import { AppShell } from '../../components'
import { Button, EmptyState, Glass, Icon, IconButton, Tabs, formatMoney, monthLabel, usePreferences, useToast } from '../../design'
import { useI18n } from '../../i18n'
import { AddEntryModal } from './AddEntryModal'
import { BudgetCard, DashboardSkeleton, RecentCard, SafeCard, UpcomingCard } from './cards'
import { CustomizeDrawer } from './CustomizeDrawer'
import { isMonth, isScope, monthNav, scopeForTab, tbilisiMonth, tbilisiToday } from './model'
import { useDashboard, useFxRates } from './useDashboard'
import './dashboard.css'

export default function DashboardPage() {
  const { t, locale } = useI18n()
  const d = t.dashboard
  const [params, setParams] = useSearchParams()
  const monthParam = params.get('month')
  const scopeParam = params.get('scope')
  const scope: ScopeFilter = isScope(scopeParam) ? scopeParam : 'all'
  const { prefs, loaded } = usePreferences()
  const dash = useDashboard(isMonth(monthParam) ? monthParam : undefined, scope, loaded ? prefs.display_currency : undefined)
  const rates = useFxRates()
  const { show } = useToast()
  const [modal, setModal] = useState(false)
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

  // The agent drawer and income page announce ledger changes; refresh the numbers.
  useEffect(() => {
    const on = () => void reloadRef.current()
    window.addEventListener(LEDGER_CHANGED, on)
    return () => window.removeEventListener(LEDGER_CHANGED, on)
  }, [])

  const onSaved = useCallback(
    (tx: Transaction) => {
      setNewId(tx.id)
      void reloadRef.current()
      const signed = tx.kind === 'expense' ? -tx.amount_minor : tx.amount_minor
      show({
        message: (
          <>
            {d.toast.added} · <span className="num">{formatMoney(signed, tx.currency, locale, { signed: true })}</span>
          </>
        ),
        undo: async () => {
          await deleteTransaction(tx.id)
          setNewId(null)
          await reloadRef.current()
        },
      })
    },
    [d.toast.added, locale, show],
  )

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
        <Button variant="primary" icon="plus" onClick={() => setModal(true)} aria-label={d.add} disabled={!data}>
          {d.addShort}
        </Button>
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
            {w.recent && <RecentCard data={data} newId={newId} onAdd={() => setModal(true)} index={++i} />}
            {w.upcoming && <UpcomingCard data={data} index={++i} />}
          </div>
        )}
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
      <AddEntryModal
        open={modal}
        onClose={() => setModal(false)}
        onSaved={onSaved}
        categories={data?.budget.categories ?? []}
        defaultCurrency={prefs.display_currency}
        defaultScope={scopeForTab(scope)}
        today={today}
      />
      <CustomizeDrawer open={cust} onClose={() => setCust(false)} />
    </AppShell>
  )
}
