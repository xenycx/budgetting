// /insights — month vs last month, spending by category over months, spending calendar,
// top places and savings per goal. Month and "whose spending" live in the URL like /budgets.
import { useCallback, useEffect, useState, type ReactNode } from 'react'
import { Link, useSearchParams } from 'react-router-dom'
import {
  getCategoriesByMonth,
  getCompare,
  getGoalsHistory,
  getPaceReport,
  getTopMerchants,
  type CategoriesByMonthReport,
  type CompareReport,
  type GoalsHistoryReport,
  type PaceReport,
  type TopMerchantsReport,
} from '../../api/fx'
import { tbilisiToday } from '../../api/income'
import type { ScopeFilter } from '../../api/ledger'
import { CategoryMonthsChart, GoalHistoryChart, MerchantBars, MonthCompare, SpendingCalendar } from '../../charts'
import { AppShell, useShell } from '../../components'
import { addMonths, Button, EmptyState, Glass, IconButton, monthLabel, Segmented, Skeleton, Tabs, usePreferences, type Currency } from '../../design'
import { useI18n } from '../../i18n'
import { isMonth, useLedgerChanged } from '../income/hooks'
import './insights.css'

interface Data {
  compare: CompareReport
  cats: CategoriesByMonthReport
  pace: PaceReport
  places: TopMerchantsReport
  goals: GoalsHistoryReport
}

type Range = '6' | '12'

export default function InsightsPage() {
  const { t } = useI18n()
  const s = t.insights
  const b = t.budgets
  const [params, setParams] = useSearchParams()
  const { prefs } = usePreferences()
  const cur: Currency = prefs.display_currency
  const today = tbilisiToday()
  const thisMonth = today.slice(0, 7)
  const period = isMonth(params.get('month')) ? params.get('month')! : thisMonth
  const scopeParam = params.get('scope')
  const scope: ScopeFilter = scopeParam === 'personal' || scopeParam === 'household' ? scopeParam : 'all'
  const range: Range = params.get('range') === '12' ? '12' : '6'
  const [data, setData] = useState<Data | null>(null)
  const [failed, setFailed] = useState(false)

  useEffect(() => {
    document.title = `${s.title} · ${t.shell.brand}`
  }, [s.title, t.shell.brand])

  const load = useCallback(() => {
    setFailed(false)
    Promise.all([
      getCompare({ period, scope, cur }),
      getCategoriesByMonth({ months: Number(range), end: period, scope, cur }),
      getPaceReport({ period, scope, cur }),
      getTopMerchants({ period, scope, cur, limit: 8 }),
      getGoalsHistory({ months: Number(range), cur }),
    ])
      .then(([compare, cats, pace, places, goals]) => setData({ compare, cats, pace, places, goals }))
      .catch(() => setFailed(true))
  }, [period, scope, cur, range])
  useEffect(() => setData(null), [period, scope, cur, range])
  useEffect(load, [load])
  useLedgerChanged(load)

  const go = (p: { month?: string; scope?: ScopeFilter; range?: Range }) => {
    const next = new URLSearchParams(params)
    if (p.month) next.set('month', p.month)
    if (p.scope) next.set('scope', p.scope)
    if (p.range) next.set('range', p.range)
    setParams(next, { replace: true })
  }

  const empty = data && data.cats.categories.length === 0 && data.compare.total.current_minor === 0 && data.compare.total.previous_minor === 0

  return (
    <AppShell
      toolbar={
        <>
          <div className="ins-titlebar">
            <h1 className="pg-title">{s.title}</h1>
            <span className="ins-titlebar__month">{monthLabel(period, t.shell)}</span>
          </div>
          <div className="ins-tools">
            <div className="ins-month glass" role="group" aria-label={s.monthLabel}>
              <IconButton icon="chevron-left" size="sm" label={s.prevMonth} onClick={() => go({ month: addMonths(period, -1) })} />
              <span className="ins-month__label">{monthLabel(period, t.shell)}</span>
              <IconButton icon="chevron-right" size="sm" label={s.nextMonth} disabled={period >= thisMonth} onClick={() => go({ month: addMonths(period, 1) })} />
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
      {failed && !data ? (
        <Glass pad="md">
          <EmptyState icon="alert" title={s.loadFailed} action={<Button onClick={load}>{t.common.retry}</Button>} />
        </Glass>
      ) : empty ? (
        <EmptyInsights />
      ) : (
        <div className="ins-grid">
          <Card index={0} className="ins-card--compare" hint={s.hints.compare}>
            {data ? <MonthCompare report={data.compare} /> : <Skeleton height={260} radius={10} />}
          </Card>
          <Card
            index={1}
            className="ins-card--wide"
            hint={s.hints.categories}
            aside={
              <Segmented<Range>
                label={s.range}
                size="sm"
                value={range}
                onChange={(v) => go({ range: v })}
                options={[
                  { value: '6', label: s.months(6) },
                  { value: '12', label: s.months(12) },
                ]}
              />
            }
          >
            {data ? <CategoryMonthsChart report={data.cats} height={260} /> : <Skeleton height={300} radius={10} />}
          </Card>
          <Card index={2} hint={s.hints.calendar}>
            {data ? <SpendingCalendar month={period} days={data.pace.days} today={today} currency={data.pace.currency} /> : <Skeleton height={260} radius={10} />}
          </Card>
          <Card index={3} hint={s.hints.merchants}>
            {data ? <MerchantBars report={data.places} /> : <Skeleton height={260} radius={10} />}
          </Card>
          <Card index={4} hint={data && data.goals.goals.length ? s.hints.goals : undefined}>
            {!data ? (
              <Skeleton height={260} radius={10} />
            ) : data.goals.goals.length ? (
              <GoalHistoryChart report={data.goals} height={230} />
            ) : (
              <EmptyState compact icon="target" title={t.shell.charts.goalsHistoryTitle} body={s.noGoals} action={<Link className="ui-btn ui-btn--ghost ui-btn--sm" to="/budgets">{s.toBudgets}</Link>} />
            )}
          </Card>
        </div>
      )}
    </AppShell>
  )
}

function Card({ index, className, hint, aside, children }: { index: number; className?: string; hint?: string; aside?: ReactNode; children: ReactNode }) {
  return (
    <Glass as="section" pad="md" className={['ins-card', 'in', className].filter(Boolean).join(' ')} style={{ ['--i' as string]: index }}>
      {aside && <div className="ins-card__aside">{aside}</div>}
      {children}
      {hint && <p className="ins-hint">{hint}</p>}
    </Glass>
  )
}

function EmptyInsights() {
  const { t } = useI18n()
  const s = t.insights
  const { openAdd } = useShell()
  return (
    <Glass pad="md">
      <EmptyState
        icon="chart"
        title={s.emptyTitle}
        body={s.emptyBody}
        action={
          <Button variant="primary" icon="plus" onClick={() => openAdd()}>
            {s.add}
          </Button>
        }
      />
    </Glass>
  )
}
