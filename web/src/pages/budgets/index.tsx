// /budgets — Budgets.dc.html: summary tiles, category budgets (envelopes), pace + forecast,
// budget vs actual, income vs spending (6 months), savings goals.
import { useCallback, useEffect, useState } from 'react'
import { useSearchParams } from 'react-router-dom'
import { getBudgetVsActual, getCashflow, getCategoriesByMonth, getPaceReport, type BudgetVsActualReport, type CashflowReport, type CategoriesByMonthReport, type PaceReport } from '../../api/fx'
import { tbilisiToday } from '../../api/income'
import { getEnvelopes, getSafeToSpend, type EnvelopesResponse, type ScopeFilter } from '../../api/ledger'
import { BudgetVsActual, CategoryMonthsChart, IncomeVsSpending, PaceChart, paceFromReport } from '../../charts'
import { AppShell } from '../../components'
import { addMonths, Button, dayMonth, EmptyState, Glass, IconButton, Money, monthLabel, parseYMD, Skeleton, StatusPill, Tabs, usePreferences, type Currency } from '../../design'
import { useI18n } from '../../i18n'
import { isMonth, useLedgerChanged } from '../income/hooks'
import { EnvelopesCard } from './Envelopes'
import { GoalsCard } from './Goals'
import './budgets.css'

interface Reports {
  pace: PaceReport
  bva: BudgetVsActualReport
  cash: CashflowReport
  cats: CategoriesByMonthReport
}

export default function BudgetsPage() {
  const { t } = useI18n()
  const b = t.budgets
  const [params, setParams] = useSearchParams()
  const { prefs } = usePreferences()
  const cur: Currency = prefs.display_currency
  const thisMonth = tbilisiToday().slice(0, 7)
  const period = isMonth(params.get('month')) ? params.get('month')! : thisMonth
  const scopeParam = params.get('scope')
  const scope: ScopeFilter = scopeParam === 'all' || scopeParam === 'personal' ? scopeParam : 'household'

  const [env, setEnv] = useState<EnvelopesResponse | null>(null)
  const [rep, setRep] = useState<Reports | null>(null)
  const [payday, setPayday] = useState<string | null>(null)
  const [failed, setFailed] = useState(false)

  useEffect(() => {
    document.title = `${b.title} · ${t.shell.brand}`
  }, [b.title, t.shell.brand])

  const loadEnv = useCallback(() => getEnvelopes({ period, scope }).then(setEnv), [period, scope])
  const loadReports = useCallback(
    () =>
      Promise.all([
        getPaceReport({ period, scope, cur }),
        getBudgetVsActual({ period, scope, cur }),
        getCashflow({ period, scope, cur, months: 6 }),
        getCategoriesByMonth({ months: 6, end: period, scope, cur }),
      ]).then(([pace, bva, cash, cats]) => setRep({ pace, bva, cash, cats })),
    [period, scope, cur],
  )
  const loadAll = useCallback(() => {
    setFailed(false)
    Promise.all([loadEnv(), loadReports()]).catch(() => setFailed(true))
  }, [loadEnv, loadReports])

  useEffect(() => {
    setEnv(null)
  }, [period, scope])
  useEffect(() => {
    setRep(null)
  }, [period, scope, cur])
  useEffect(loadAll, [loadAll])
  useEffect(() => {
    if (period !== thisMonth) return setPayday(null)
    getSafeToSpend({ scope: scope === 'personal' ? 'personal' : 'all' })
      .then((s) => setPayday(s.payday_known ? s.next_payday : null))
      .catch(() => setPayday(null))
  }, [period, thisMonth, scope])
  useLedgerChanged(loadAll)

  const go = (p: { month?: string; scope?: ScopeFilter }) => {
    const next = new URLSearchParams(params)
    if (p.month) next.set('month', p.month)
    if (p.scope) next.set('scope', p.scope)
    setParams(next, { replace: true })
  }

  const today = rep?.pace.today
  const subtitle = [today ? b.sub(parseYMD(today).d, rep!.pace.days_in_month) : null, payday ? b.payday(dayMonth(payday, t.shell)) : null].filter(Boolean).join(' · ')

  return (
    <AppShell
      toolbar={
        <>
          <div className="bd-titlebar">
            <h1 className="pg-title">{b.title}</h1>
            <span className="bd-titlebar__month">{monthLabel(period, t.shell)}</span>
            {subtitle && <span className="bd-titlebar__sub">{subtitle}</span>}
          </div>
          <div className="bd-tools">
            <div className="bd-month glass" role="group" aria-label={b.monthLabel}>
              <IconButton icon="chevron-left" size="sm" label={b.prevMonth} onClick={() => go({ month: addMonths(period, -1) })} />
              <span className="bd-month__label">{monthLabel(period, t.shell)}</span>
              <IconButton icon="chevron-right" size="sm" label={b.nextMonth} onClick={() => go({ month: addMonths(period, 1) })} />
            </div>
            <Tabs<ScopeFilter>
              label={b.scope.label}
              size="sm"
              value={scope}
              onChange={(v) => go({ scope: v })}
              options={[
                { value: 'all', label: b.scope.all },
                { value: 'personal', label: b.scope.personal },
                { value: 'household', label: b.scope.household },
              ]}
            />
          </div>
        </>
      }
    >
      {failed && !env && !rep ? (
        <Glass pad="md">
          <EmptyState icon="alert" title={b.loadFailed} action={<Button onClick={loadAll}>{t.common.retry}</Button>} />
        </Glass>
      ) : (
        <>
          <Tiles rep={rep} period={period} />
          <div className="bd-grid">
            {env ? (
              <EnvelopesCard
                data={env}
                period={period}
                scope={scope}
                onSaved={(r) => {
                  setEnv(r)
                  void loadReports().catch(() => undefined)
                }}
              />
            ) : (
              <Glass className="bd-env">
                <div className="bd-skel">
                  {Array.from({ length: 6 }, (_, i) => (
                    <Skeleton key={i} height={52} radius={10} />
                  ))}
                </div>
              </Glass>
            )}
            <div className="bd-side">
              <Glass as="section" pad="md" className="in" style={{ ['--i' as string]: 2 }}>
                {rep ? (
                  <>
                    <div className="bd-card-head">
                      <h2 className="ui-card__title">{b.pace(monthLabel(period, t.shell))}</h2>
                      <StatusPill status={rep.pace.status} label={b.paceStatus[rep.pace.status]} />
                    </div>
                    <PaceChart data={paceFromReport(rep.pace)} currency={rep.pace.currency} title={b.pace(monthLabel(period, t.shell))} hideTitle height={220} />
                  </>
                ) : (
                  <Skeleton height={260} radius={10} />
                )}
              </Glass>
              <Glass as="section" pad="md" className="in" style={{ ['--i' as string]: 3 }}>
                {rep ? <BudgetVsActual items={rep.bva.items} currency={rep.bva.currency} title={b.bva} /> : <Skeleton height={240} radius={10} />}
              </Glass>
            </div>
          </div>
          <div className="bd-grid bd-grid--bottom">
            <Glass as="section" pad="md" className="bd-ivs in" style={{ ['--i' as string]: 4 }}>
              {rep ? (
                <>
                  <IncomeVsSpending months={rep.cash.months} currency={rep.cash.currency} selected={period} onSelect={(m) => go({ month: m })} title={b.ivs} />
                  <p className="bd-sub">{b.ivsHint}</p>
                </>
              ) : (
                <Skeleton height={260} radius={10} />
              )}
            </Glass>
            <GoalsCard />
          </div>
          <Glass as="section" pad="md" className="in" style={{ ['--i' as string]: 5 }}>
            {rep ? <CategoryMonthsChart report={rep.cats} height={220} /> : <Skeleton height={260} radius={10} />}
          </Glass>
          <Glass as="section" pad="md" className="bd-rules in" style={{ ['--i' as string]: 6 }}>
            {b.rules.map((r, i) => (
              <div key={i} className="bd-rule">
                <span className="bd-rule__dot" aria-hidden="true" />
                <div>
                  <div className="bd-rule__t">{r.t}</div>
                  <div className="bd-sub">{r.b}</div>
                </div>
              </div>
            ))}
          </Glass>
        </>
      )}
    </AppShell>
  )
}

function Tiles({ rep, period }: { rep: Reports | null; period: string }) {
  const { t } = useI18n()
  const b = t.budgets.tiles
  const [mounted, setMounted] = useState(false)
  useEffect(() => {
    const id = requestAnimationFrame(() => setMounted(true))
    return () => cancelAnimationFrame(id)
  }, [])
  if (!rep) {
    return (
      <div className="bd-tiles">
        {Array.from({ length: 4 }, (_, i) => (
          <Glass key={i} pad="sm">
            <Skeleton width="50%" height={12} />
            <Skeleton width="70%" height={26} />
            <Skeleton height={4} />
          </Glass>
        ))}
      </div>
    )
  }
  const currency = rep.bva.currency
  const income = rep.cash.months.find((m) => m.period === period)?.income_minor ?? 0
  const budgeted = rep.bva.totals.limit_minor + rep.bva.totals.carried_minor
  const spent = rep.bva.totals.spent_minor
  const left = income - budgeted
  const pctOf = (v: number) => (income > 0 ? Math.round((v * 100) / income) : null)
  const w = (v: number) => (mounted && income > 0 ? Math.max(0, Math.min(100, (v * 100) / income)) : 0)
  const tiles = [
    { label: b.income, value: income, width: mounted && income > 0 ? 100 : 0, color: 'var(--good)', hint: income > 0 ? b.incomeHint : b.noIncome },
    { label: b.budgeted, value: budgeted, width: w(budgeted), color: 'var(--accent)', hint: pctOf(budgeted) !== null ? `${pctOf(budgeted)}% ${b.ofIncome}` : '—' },
    { label: b.spent, value: spent, width: w(spent), color: 'var(--dim)', hint: pctOf(spent) !== null ? `${pctOf(spent)}% ${b.ofIncome}` : '—' },
    { label: b.left, value: left, width: w(left), color: left < 0 ? 'var(--over)' : 'var(--warn)', hint: b.leftHint },
  ]
  return (
    <div className="bd-tiles">
      {tiles.map((x, i) => (
        <Glass key={i} as="section" pad="sm" animateIn index={i} className="bd-tile" aria-label={x.label}>
          <div className="bd-tile__label">{x.label}</div>
          <Money minor={x.value} currency={currency} size="md" tone={x.value < 0 ? 'over' : undefined} />
          <div className="bd-track">
            <div className="bd-fill bar-anim" style={{ width: `${x.width}%`, background: x.color }} />
          </div>
          <div className="bd-tile__hint">{x.hint}</div>
        </Glass>
      ))}
    </div>
  )
}
