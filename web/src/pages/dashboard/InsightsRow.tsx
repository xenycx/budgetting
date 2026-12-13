// Dashboard: a row of small insight cards under the lists (this month vs last, spending calendar,
// top places). Scrolls below the fold on short screens; full charts live on /insights.
import { useCallback, useEffect, useState } from 'react'
import { Link } from 'react-router-dom'
import { getCompare, getTopMerchants, type CompareReport, type TopMerchantsReport } from '../../api/fx'
import type { Dashboard } from '../../api/dashboard'
import { MerchantBars, MonthCompare, SpendingCalendar } from '../../charts'
import { Glass, Icon, Skeleton } from '../../design'
import { useI18n } from '../../i18n'
import { useLedgerChanged } from '../income/hooks'

export function InsightsRow({ data, index }: { data: Dashboard; index: number }) {
  const { t } = useI18n()
  const [cmp, setCmp] = useState<CompareReport | null>(null)
  const [places, setPlaces] = useState<TopMerchantsReport | null>(null)
  const q = { period: data.month, scope: data.scope, cur: data.currency }
  const load = useCallback(() => {
    getCompare({ period: q.period, scope: q.scope, cur: q.cur })
      .then(setCmp)
      .catch(() => setCmp(null))
    getTopMerchants({ period: q.period, scope: q.scope, cur: q.cur, limit: 5 })
      .then(setPlaces)
      .catch(() => setPlaces(null))
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [q.period, q.scope, q.cur])
  useEffect(load, [load])
  useLedgerChanged(load)

  const more = (
    <Link to={`/insights?month=${data.month}&scope=${data.scope}`} className="dash-more">
      {t.dashboard.allInsights}
      <Icon name="chevron-right" size={14} />
    </Link>
  )
  return (
    <div className="dash-rowset dash-rowset--insights">
      <Glass as="section" pad="md" className="dash-ins in" style={{ ['--i' as string]: index }}>
        {cmp ? <MonthCompare report={cmp} limit={5} /> : <Skeleton height={220} radius={10} />}
        {more}
      </Glass>
      <Glass as="section" pad="md" className="dash-ins in" style={{ ['--i' as string]: index + 1 }}>
        <SpendingCalendar month={data.month} days={data.hero.days} today={data.today} currency={data.currency} />
      </Glass>
      <Glass as="section" pad="md" className="dash-ins dash-ins--wide-only in" style={{ ['--i' as string]: index + 2 }}>
        {places ? <MerchantBars report={places} /> : <Skeleton height={220} radius={10} />}
        {more}
      </Glass>
    </div>
  )
}
