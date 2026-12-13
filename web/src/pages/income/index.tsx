// /income — Income.dc.html: payday confirmation, static rules (auto / 1-click), dynamic income,
// income by source, income vs spending, and how Safe-to-Spend counts income.
import { useCallback, useEffect, useState } from 'react'
import { getCashflow, type CashflowReport } from '../../api/fx'
import { getIncomeSummary, listIncome, listOccurrences, listRules, tbilisiToday, type IncomeRule, type IncomeSummary, type Occurrence } from '../../api/income'
import { getSafeToSpend, type SafeToSpendResponse, type Transaction } from '../../api/ledger'
import { IncomeVsSpending } from '../../charts'
import { AppShell } from '../../components'
import { addDays, Glass, Money, Skeleton, usePreferences, type Currency } from '../../design'
import { useI18n } from '../../i18n'
import { DynamicCard } from './Dynamic'
import { useDisplayMoney, useLedgerChanged } from './hooks'
import { PaydayCard } from './Payday'
import { RulesCard } from './Rules'
import './income.css'

export default function IncomePage() {
  const { t } = useI18n()
  const s = t.income
  const { prefs } = usePreferences()
  const cur = prefs.display_currency
  const { fromGel, rateOf, ensureRates } = useDisplayMoney(cur)
  const today = tbilisiToday()
  const month = today.slice(0, 7)

  const [due, setDue] = useState<Occurrence[] | null>(null)
  const [upcoming, setUpcoming] = useState<Occurrence[] | null>(null)
  const [rules, setRules] = useState<IncomeRule[] | null>(null)
  const [showInactive, setShowInactive] = useState(false)
  const [safe, setSafe] = useState<SafeToSpendResponse | null>(null)
  const [summary, setSummary] = useState<IncomeSummary | null>(null)
  const [income, setIncome] = useState<Transaction[] | null>(null)
  const [cash, setCash] = useState<CashflowReport | null>(null)

  useEffect(() => {
    document.title = `${s.title} · ${t.shell.brand}`
  }, [s.title, t.shell.brand])

  const load = useCallback(() => {
    const quiet = <T,>(p: Promise<T>, set: (v: T) => void) => p.then(set).catch(() => undefined)
    void quiet(listOccurrences({ status: 'expected', from: addDays(today, -35), to: today }), setDue)
    void quiet(listOccurrences({ status: 'expected', from: addDays(today, 1), to: addDays(today, 30) }), setUpcoming)
    void quiet(getSafeToSpend({ scope: 'all' }), setSafe)
    void quiet(getIncomeSummary({ month }), setSummary)
    void quiet(listIncome({ month, limit: 50 }), setIncome)
  }, [today, month])
  const loadRules = useCallback(() => listRules({ include_inactive: showInactive }).then(setRules).catch(() => setRules((r) => r ?? [])), [showInactive])
  const loadCash = useCallback(() => getCashflow({ period: month, cur, months: 6 }).then(setCash).catch(() => undefined), [month, cur])
  const reloadAll = useCallback(() => {
    load()
    void loadRules()
    void loadCash()
  }, [load, loadRules, loadCash])

  useEffect(load, [load])
  useEffect(() => {
    void loadRules()
  }, [loadRules])
  useEffect(() => {
    void loadCash()
  }, [loadCash])
  useLedgerChanged(reloadAll)
  const hasForeign = !!rules?.some((r) => r.currency !== 'GEL')
  useEffect(() => {
    if (hasForeign) void ensureRates()
  }, [hasForeign])

  const activeRules = rules?.filter((r) => r.active) ?? []
  const safeShown = safe ? fromGel(safe.safe_minor) : null
  const funds = safe ? fromGel(safe.funds_minor) : null
  const bills = safe ? fromGel(safe.bills_minor) : null
  const expectedTotal = summary ? fromGel(summary.expected_minor) : null

  return (
    <AppShell toolbar={<h1 className="pg-title">{s.title}</h1>}>
      {due === null ? (
        <Glass className="inc-pay">
          <Skeleton height={44} width={44} radius={12} />
          <div className="inc-pay__text">
            <Skeleton width="50%" height={16} />
            <Skeleton width="80%" height={12} style={{ marginTop: 8 }} />
          </div>
        </Glass>
      ) : (
        <PaydayCard due={due} next={upcoming?.[0] ?? null} hasRules={activeRules.length > 0} safe={safeShown} onChanged={reloadAll} />
      )}

      <div className="inc-grid">
        <RulesCard rules={rules} upcoming={upcoming} showInactive={showInactive} onShowInactive={setShowInactive} rateOf={rateOf} onChanged={reloadAll} />
        <DynamicCard items={income} onChanged={reloadAll} />
      </div>

      <div className="inc-grid">
        <Glass as="section" pad="md" className="inc-ivs in" style={{ ['--i' as string]: 4 }}>
          {cash ? <IncomeVsSpending months={cash.months} currency={cash.currency} title={s.ivs} /> : <Skeleton height={260} radius={10} />}
        </Glass>
        <Glass as="section" pad="md" className="inc-sum in" style={{ ['--i' as string]: 5 }} aria-labelledby="inc-sum-title">
          <h2 id="inc-sum-title" className="ui-card__title">
            {s.summary}
          </h2>
          {summary ? <SourceBars summary={summary} fromGel={fromGel} /> : <Skeleton height={120} radius={10} />}
        </Glass>
      </div>

      <Glass as="section" pad="md" className="inc-explain in" style={{ ['--i' as string]: 6 }}>
        <p className="inc-explain__text">
          <strong>{s.ruleTitle}</strong> {s.ruleBody}
        </p>
        <div className="inc-eq">
          <span className="inc-eq__chip inc-eq__chip--good">
            {s.confirmed}
            {funds && <Money minor={funds.minor} currency={funds.currency} />}
          </span>
          <span className="inc-eq__op" aria-hidden="true">
            −
          </span>
          <span className="inc-eq__chip inc-eq__chip--warn">
            {s.billsDue}
            {bills && <Money minor={bills.minor} currency={bills.currency} />}
          </span>
          <span className="inc-eq__op" aria-hidden="true">
            =
          </span>
          <span className="inc-eq__chip inc-eq__chip--total">
            {s.s2s}
            {safeShown && <Money minor={safeShown.minor} currency={safeShown.currency} />}
          </span>
          <span className="inc-eq__chip inc-eq__chip--expected">
            <s>{s.expected}</s>
            {expectedTotal && expectedTotal.minor > 0 && <Money minor={expectedTotal.minor} currency={expectedTotal.currency} muted />}
          </span>
        </div>
      </Glass>
    </AppShell>
  )
}

function SourceBars({ summary, fromGel }: { summary: IncomeSummary; fromGel: (m: number) => { minor: number; currency: Currency } }) {
  const { t } = useI18n()
  const s = t.income
  const max = Math.max(1, ...summary.by_source.map((x) => x.confirmed_minor + x.expected_minor))
  const conf = fromGel(summary.confirmed_minor)
  const exp = fromGel(summary.expected_minor)
  return (
    <div className="inc-src">
      <div className="inc-src__totals">
        <div>
          <div className="inc-hint">{s.confirmedL}</div>
          <Money minor={conf.minor} currency={conf.currency} size="md" tone="good" />
        </div>
        <div>
          <div className="inc-hint">{s.expectedL}</div>
          <Money minor={exp.minor} currency={exp.currency} size="md" muted />
        </div>
      </div>
      {summary.by_source.length === 0 ? (
        <p className="inc-hint">{s.noIncome}</p>
      ) : (
        <ul className="inc-src__list">
          {summary.by_source.slice(0, 6).map((x) => {
            const c = fromGel(x.confirmed_minor)
            const e = fromGel(x.expected_minor)
            return (
              <li key={x.source}>
                <div className="inc-src__row">
                  <span className="inc-src__name">{x.source}</span>
                  <span className="inc-src__amt">
                    {x.confirmed_minor > 0 && <Money minor={c.minor} currency={c.currency} />}
                    {x.expected_minor > 0 && (
                      <span className="dim">
                        {x.confirmed_minor > 0 ? ' + ' : ''}
                        <Money minor={e.minor} currency={e.currency} muted />
                      </span>
                    )}
                  </span>
                </div>
                <div className="inc-src__track">
                  <span className="bar-anim" style={{ width: `${(x.confirmed_minor * 100) / max}%`, background: 'var(--good)' }} />
                  <span className="bar-anim inc-src__exp" style={{ width: `${(x.expected_minor * 100) / max}%` }} />
                </div>
              </li>
            )
          })}
        </ul>
      )}
    </div>
  )
}
