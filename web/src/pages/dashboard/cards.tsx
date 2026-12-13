import { useState } from 'react'
import { Link } from 'react-router-dom'
import type { Dashboard } from '../../api/dashboard'
import type { FxRates } from '../../api/fx'
import { formatRate } from '../../api/fx'
import type { ChartMetric, ChartType } from '../../api/prefs'
import { HeroChart, PaceChart, SegmentedBudgetBar, paceFromHero } from '../../charts'
import { Button, CategoryBadge, Segmented, EmptyState, Glass, Icon, INK, Money, Skeleton, StatusPill, categoryColor, formatMoney, useAnimatedNumber } from '../../design'
import { useI18n } from '../../i18n'
import { mapRecent, mapUpcoming, safeView, topCategories } from './model'

// ── Safe-to-Spend hero ───────────────────────────────────────────────────
export function SafeCard({ data, metric, type, showChart, rates, index }: { data: Dashboard; metric: ChartMetric; type: ChartType; showChart: boolean; rates: FxRates | null; index: number }) {
  const { t } = useI18n()
  const d = t.dashboard
  const s = data.safe_to_spend
  const shown = useAnimatedNumber(s.safe_minor, { durationMs: 1100 })
  const v = safeView(s)
  const cur = data.currency
  const days = s.days_to_payday
  const fx = rates?.rates.filter((r) => r.code === 'USD' || r.code === 'EUR') ?? []
  return (
    <Glass as="section" pad="md" glow animateIn index={index} className="dash-hero" aria-labelledby="dash-safe-h">
      <div className="dash-card__head">
        <h2 id="dash-safe-h" className="ui-card__title">
          {d.safe}
        </h2>
        <StatusPill status="good" label={d.basis} outlined />
      </div>
      <div className="dash-hero__body">
        <div className="dash-hero__figure">
          <Money minor={shown} currency={cur} size="xl" tone={v.tone === 'over' ? 'over' : undefined} />
          <div className="dash-hero__perday">
            <Money minor={s.per_day_minor} currency={cur} size="inherit" style={{ color: 'var(--text)' }} /> {s.payday_known ? d.perDay(days) : d.perDayMonthEnd(days)}
          </div>
          {v.tone === 'over' && <StatusPill status="over" label={d.negative} withIcon />}
        </div>
        {showChart && (
          <div className="dash-hero__chart">
            <HeroChart hero={data.hero} metric={metric} type={type} currency={cur} />
          </div>
        )}
      </div>
      <div className="dash-fundsbar" aria-hidden="true">
        <div className="bar-anim" style={{ width: `${v.safePct}%`, background: INK.good }} />
        <div className="bar-anim" style={{ width: `${v.billPct}%`, background: INK.warn, opacity: 0.8 }} />
      </div>
      <dl className="dash-breakdown">
        <div>
          <dt>{d.funds}</dt>
          <dd>
            <Money minor={s.funds_minor} currency={cur} />
          </dd>
        </div>
        <div>
          <dt>− {s.payday_known ? d.bills : d.billsMonthEnd}</dt>
          <dd>
            <Money minor={s.bills_minor} currency={cur} style={{ color: INK.warn }} />
          </dd>
        </div>
        <div>
          <dt>= {d.safe}</dt>
          <dd>
            <Money minor={s.safe_minor} currency={cur} style={{ color: s.safe_minor < 0 ? INK.over : INK.good }} />
          </dd>
        </div>
      </dl>
      {fx.length > 0 && (
        <div className="dash-rates">
          {d.rates} · <span className="num">{fx.map((r) => `${r.code} ${formatRate(r.rate_micros)}`).join(' · ')}</span>
        </div>
      )}
    </Glass>
  )
}

// ── Monthly budget ───────────────────────────────────────────────────────
export function BudgetCard({ data, index }: { data: Dashboard; index: number }) {
  const { t, locale } = useI18n()
  const d = t.dashboard
  const b = data.budget
  const cur = data.currency
  const total = b.limit_minor + b.carried_minor
  const top = topCategories(b.categories, locale)
  const hasBudget = total > 0 || b.spent_minor > 0
  const [view, setView] = useState<'cats' | 'pace'>('cats')
  return (
    <Glass as="section" pad="md" animateIn index={index} className="dash-budget" aria-labelledby="dash-budget-h">
      <div className="dash-card__head">
        <h2 id="dash-budget-h" className="ui-card__title">
          {d.budget}
          {total > 0 && <span className="num dim"> · {b.pct}%</span>}
        </h2>
        {hasBudget && (
          <Segmented<'cats' | 'pace'>
            label={d.budgetView}
            variant="inset"
            size="sm"
            value={view}
            onChange={setView}
            options={[
              { value: 'cats', label: d.viewCategories },
              { value: 'pace', label: d.viewPace },
            ]}
          />
        )}
      </div>
      {!hasBudget ? (
        <EmptyState
          compact
          icon="target"
          title={d.noBudget}
          body={d.noBudgetBody}
          action={
            <Link to="/budgets" className="ui-btn ui-btn--ghost ui-btn--sm">
              {d.setBudgets}
            </Link>
          }
        />
      ) : (
        <>
          <div className="dash-budget__figure">
            <Money minor={b.remaining_minor} currency={cur} size="lg" tone={b.remaining_minor < 0 ? 'over' : undefined} />
            <span className="muted" style={{ fontSize: 13 }}>
              {b.remaining_minor < 0 ? d.overBy : d.remaining}
              {b.days_left > 0 && <span className="dim"> · {d.daysLeft(b.days_left)}</span>}
            </span>
          </div>
          <SegmentedBudgetBar
            categories={b.categories}
            currency={cur}
            caption={d.spentOf(formatMoney(b.spent_minor, cur, locale), formatMoney(total, cur, locale))}
          />
          {view === 'pace' ? (
            <PaceChart data={paceFromHero(data.hero, data.today)} currency={cur} hideTitle height={76} className="dash-pace fade-in" />
          ) : (
          <ul className="dash-cats">
            {top.map((c) => (
              <li key={c.slug}>
                <div className="dash-cats__top">
                  <span className="dash-cats__name">{c.name}</span>
                  <span className="num dash-cats__pct" style={{ color: c.tone === 'good' ? INK.muted : INK[c.tone] }}>
                    {c.tone !== 'good' && <Icon name="alert" size={11} strokeWidth={2.2} title={t.shell.status[c.tone]} />}
                    {c.pct}%
                  </span>
                </div>
                <div className="dash-cats__track">
                  <div className="bar-anim" style={{ width: `${c.width}%`, background: c.tone === 'good' ? categoryColor(c.colorSlot) : INK[c.tone] }} />
                </div>
              </li>
            ))}
          </ul>
          )}
        </>
      )}
    </Glass>
  )
}

// ── Recent transactions ──────────────────────────────────────────────────
export function RecentCard({ data, newId, onAdd, onOpen, index }: { data: Dashboard; newId: string | null; onAdd: () => void; onOpen?: (tx: Dashboard['recent'][number]) => void; index: number }) {
  const { t, locale } = useI18n()
  const d = t.dashboard
  const rows = data.recent.map((tx) => mapRecent(tx, { currency: data.currency, locale, today: data.today, t }))
  return (
    <Glass as="section" pad="list" animateIn index={index} className="dash-recent" aria-labelledby="dash-recent-h">
      <div className="dash-list__head">
        <h2 id="dash-recent-h" className="ui-card__title">
          {d.recent}
        </h2>
      </div>
      {rows.length === 0 ? (
        <EmptyState
          icon="wallet"
          title={d.noRecent}
          body={d.noRecentBody}
          action={
            <Button size="sm" icon="plus" onClick={onAdd}>
              {d.add}
            </Button>
          }
        />
      ) : (
        <ul className="dash-list">
          {rows.map((r, k) => {
            const body = (
              <>
                <CategoryBadge colorSlot={r.categorySlot} icon={r.categoryIcon} income={r.income && r.categorySlot == null} />
                <div className="dash-row__text">
                  <div className="dash-row__title">{r.title}</div>
                  <div className="dash-row__sub">{r.sub}</div>
                </div>
                <div className="dash-row__amt">
                  <div className="num" style={{ color: r.income ? INK.good : INK.text }}>
                    {r.amount}
                  </div>
                  {r.original && <div className="num dash-row__orig">{r.original}</div>}
                </div>
              </>
            )
            return (
              <li key={r.id} className={`dash-row${r.id === newId ? ' row-in' : ''}${onOpen ? ' dash-row--btn' : ''}`}>
                {onOpen ? (
                  <button type="button" className="dash-row__btn" onClick={() => onOpen(data.recent[k])} aria-label={d.editRow(r.title)}>
                    {body}
                  </button>
                ) : (
                  body
                )}
              </li>
            )
          })}
        </ul>
      )}
    </Glass>
  )
}

// ── Next 14 days ─────────────────────────────────────────────────────────
export function UpcomingCard({ data, index }: { data: Dashboard; index: number }) {
  const { t, locale } = useI18n()
  const d = t.dashboard
  const rows = data.upcoming.map((u, i) => mapUpcoming(u, i, { currency: data.currency, locale, t }))
  return (
    <Glass as="section" pad="list" animateIn index={index} className="dash-upcoming" aria-labelledby="dash-up-h">
      <div className="dash-list__head">
        <h2 id="dash-up-h" className="ui-card__title">
          {d.upcoming}
        </h2>
      </div>
      {rows.length === 0 ? (
        <EmptyState compact icon="calendar" title={d.noUpcoming} />
      ) : (
        <ul className="dash-list">
          {rows.map((u) => (
            <li key={u.key} className="dash-row" style={{ opacity: u.dimmed ? 0.55 : 1 }}>
              <div className="dash-date" aria-hidden="true">
                <div className="dash-date__m">{u.month}</div>
                <div className="num dash-date__d">{u.day}</div>
              </div>
              <div className="dash-row__text">
                <div className="dash-row__title" style={{ display: 'flex', alignItems: 'center', gap: 6 }}>
                  {u.kind === 'event' && <Icon name="calendar" size={13} strokeWidth={2} color={categoryColor('tickets')} title={d.event} />}
                  <span className="sr-only">{`${u.day} ${u.month} · `}</span>
                  <span style={{ overflow: 'hidden', textOverflow: 'ellipsis' }}>{u.title}</span>
                </div>
                <div className="dash-row__sub">{u.sub}</div>
              </div>
              {u.amount && (
                <div className="num dash-row__amt" style={{ fontSize: 13, color: u.tone === 'warn' ? INK.warn : INK.muted }}>
                  {u.amount}
                </div>
              )}
            </li>
          ))}
        </ul>
      )}
    </Glass>
  )
}

// ── Loading skeleton ─────────────────────────────────────────────────────
export function DashboardSkeleton() {
  const row = (i: number) => (
    <div key={i} className="dash-row">
      <Skeleton width={32} height={32} radius={16} />
      <div className="dash-row__text" style={{ display: 'flex', flexDirection: 'column', gap: 6 }}>
        <Skeleton width="45%" height={12} />
        <Skeleton width="30%" height={10} />
      </div>
      <Skeleton width={70} height={12} />
    </div>
  )
  return (
    <div className="dash-grid" aria-busy="true">
      <div className="dash-rowset">
        <Glass pad="md" className="dash-hero">
          <Skeleton width={140} height={12} />
          <Skeleton width={280} height={58} />
          <Skeleton width={200} height={12} />
          <Skeleton height={6} />
          <Skeleton height={36} />
        </Glass>
        <Glass pad="md" className="dash-budget">
          <Skeleton width={120} height={12} />
          <Skeleton width={180} height={36} />
          <Skeleton height={6} />
          <Skeleton height={60} />
        </Glass>
      </div>
      <div className="dash-rowset">
        <Glass pad="list" className="dash-recent">
          {[0, 1, 2, 3, 4].map(row)}
        </Glass>
        <Glass pad="list" className="dash-upcoming">
          {[0, 1, 2, 3].map(row)}
        </Glass>
      </div>
    </div>
  )
}
