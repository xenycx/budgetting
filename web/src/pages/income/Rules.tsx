// Static income: recurring rules (monthly / bi-weekly) with auto or 1-click confirm, upcoming paydays,
// and the create / edit modal.
import { useEffect, useState } from 'react'
import { ApiError } from '../../api/client'
import { createRule, deactivateRule, tbilisiToday, toGelMinor, updateRule, type Cadence, type IncomeRule, type IncomeRuleInput, type Occurrence } from '../../api/income'
import type { Scope } from '../../api/ledger'
import { AmountInput, Button, CURRENCIES, dayMonth, EmptyState, Field, formatMoney, Glass, IconButton, Input, minorToDecimal, Modal, Money, parseAmount, Segmented, Select, showToast, Skeleton, Switch, type Currency } from '../../design'
import { useI18n } from '../../i18n'

export function cadenceText(r: Pick<IncomeRule, 'cadence' | 'anchor_day' | 'anchor_date'>, t: ReturnType<typeof useI18n>['t']): string {
  if (r.cadence === 'monthly') return t.income.monthly(r.anchor_day ?? 1)
  return t.income.biweekly(r.anchor_date ? dayMonth(r.anchor_date, t.shell) : '—')
}

export interface RulesCardProps {
  rules: IncomeRule[] | null
  upcoming: Occurrence[] | null
  showInactive: boolean
  onShowInactive: (v: boolean) => void
  rateOf: (code: string) => number | null
  onChanged: () => void
}

export function RulesCard({ rules, upcoming, showInactive, onShowInactive, rateOf, onChanged }: RulesCardProps) {
  const { t, locale } = useI18n()
  const s = t.income
  const [editing, setEditing] = useState<IncomeRule | 'new' | null>(null)
  const [local, setLocal] = useState<Record<string, boolean>>({})

  const toggleAuto = async (r: IncomeRule) => {
    const v = !(local[r.id] ?? r.auto_confirm)
    setLocal((x) => ({ ...x, [r.id]: v }))
    try {
      await updateRule(r.id, { auto_confirm: v })
      showToast({ message: v ? s.autoOn : s.autoOff, tone: 'info', durationMs: 2500 })
      onChanged()
    } catch {
      setLocal((x) => ({ ...x, [r.id]: !v }))
      showToast({ message: s.failed, tone: 'over' })
    }
  }

  return (
    <Glass as="section" pad="md" className="inc-rules in" style={{ ['--i' as string]: 2 }} aria-labelledby="inc-rules-title">
      <div className="inc-head">
        <div>
          <h2 id="inc-rules-title" className="inc-h2">
            {s.static}
          </h2>
          <span className="inc-hint">{s.staticHint}</span>
        </div>
        <div className="inc-head__actions">
          <Switch checked={showInactive} onChange={onShowInactive} label={<span className="inc-hint">{s.showInactive}</span>} className="inc-inline-switch" />
          <Button size="sm" icon="plus" onClick={() => setEditing('new')}>
            {s.addRule}
          </Button>
        </div>
      </div>

      {rules === null ? (
        <>
          <Skeleton height={68} radius={12} />
          <Skeleton height={68} radius={12} />
        </>
      ) : rules.length === 0 ? (
        <EmptyState icon="repeat" title={s.noRulesTitle} body={s.noRulesBody} action={<Button size="sm" icon="plus" onClick={() => setEditing('new')}>{s.addRule}</Button>} />
      ) : (
        <ul className="inc-rules__list">
          {rules.map((r) => {
            const auto = local[r.id] ?? r.auto_confirm
            const rate = r.currency !== 'GEL' ? rateOf(r.currency) : null
            return (
              <li key={r.id} className="inc-rule" data-inactive={!r.active || undefined}>
                <div className="inc-rule__main">
                  <div className="inc-rule__name">
                    {r.source}
                    <span className="ui-tag">{r.scope === 'personal' ? s.personal : s.household}</span>
                    {!r.active && <span className="ui-tag">{s.inactive}</span>}
                  </div>
                  <div className="inc-rule__when">
                    {cadenceText(r, t)}
                    {r.next_due_date && (
                      <>
                        {' · '}
                        {s.next} <span className="num">{dayMonth(r.next_due_date, t.shell)}</span>
                      </>
                    )}
                  </div>
                </div>
                <div className="inc-rule__amt">
                  <Money minor={r.amount_minor} currency={r.currency} size="inherit" className="inc-rule__money" />
                  {rate && (
                    <div className="num inc-rule__conv">
                      ≈ {formatMoney(toGelMinor(r.amount_minor, rate), 'GEL', locale)} · {s.nbg}
                    </div>
                  )}
                </div>
                {r.active && (
                  <Switch checked={auto} onChange={() => void toggleAuto(r)} ariaLabel={s.autoLabel(r.source)} label={<span className="inc-rule__mode">{auto ? s.auto : s.manual}</span>} className="inc-rule__switch" />
                )}
                <IconButton icon="edit" size="sm" label={`${s.edit}: ${r.source}`} onClick={() => setEditing(r)} />
              </li>
            )
          })}
        </ul>
      )}

      <div className="inc-upcoming">
        <h3 className="ui-card__title">{s.upcoming}</h3>
        {upcoming === null ? (
          <Skeleton height={36} />
        ) : upcoming.length === 0 ? (
          <p className="inc-hint">{s.noUpcoming}</p>
        ) : (
          <ul>
            {upcoming.slice(0, 5).map((o) => (
              <li key={o.id}>
                <span className="inc-upcoming__date num">{dayMonth(o.due_date, t.shell)}</span>
                <span className="inc-upcoming__src">{o.source}</span>
                <span className="inc-upcoming__tag">{s.expectedTag}</span>
                <Money minor={o.amount_minor} currency={o.currency} muted />
              </li>
            ))}
          </ul>
        )}
      </div>

      <RuleModal rule={editing} onClose={() => setEditing(null)} onSaved={onChanged} />
    </Glass>
  )
}

function RuleModal({ rule, onClose, onSaved }: { rule: IncomeRule | 'new' | null; onClose: () => void; onSaved: () => void }) {
  const { t, locale } = useI18n()
  const s = t.income
  const f = s.ruleForm
  const r = rule && rule !== 'new' ? rule : null
  const today = tbilisiToday()
  const [source, setSource] = useState('')
  const [amount, setAmount] = useState('')
  const [currency, setCurrency] = useState<Currency>('GEL')
  const [cadence, setCadence] = useState<Cadence>('monthly')
  const [day, setDay] = useState(1)
  const [anchor, setAnchor] = useState(today)
  const [auto, setAuto] = useState(false)
  const [scope, setScope] = useState<Scope>('household')
  const [errs, setErrs] = useState<Record<string, string>>({})
  const [busy, setBusy] = useState(false)
  const [confirmOff, setConfirmOff] = useState(false)

  useEffect(() => {
    if (!rule) return
    setErrs({})
    setConfirmOff(false)
    if (rule === 'new') {
      setSource('')
      setAmount('')
      setCurrency('GEL')
      setCadence('monthly')
      setDay(Number(today.slice(8, 10)))
      setAnchor(today)
      setAuto(false)
      setScope('household')
    } else {
      setSource(rule.source)
      setAmount(minorToDecimal(rule.amount_minor, locale))
      setCurrency(rule.currency)
      setCadence(rule.cadence)
      setDay(rule.anchor_day ?? 1)
      setAnchor(rule.anchor_date ?? today)
      setAuto(rule.auto_confirm)
      setScope(rule.scope)
    }
  }, [rule, locale, today])

  const save = async () => {
    const e: Record<string, string> = {}
    const amt = parseAmount(amount)
    if (!source.trim()) e.source = f.required
    if (amt === null || amt <= 0) e.amount = f.invalidAmount
    if (cadence === 'biweekly' && !anchor) e.anchor = f.required
    setErrs(e)
    if (Object.keys(e).length) return
    const full: IncomeRuleInput = {
      source: source.trim(),
      amount_minor: amt!,
      currency,
      cadence,
      auto_confirm: auto,
      scope,
      ...(cadence === 'monthly' ? { anchor_day: day } : { anchor_date: anchor }),
    }
    // PATCH only what changed: cadence / anchor changes rebuild future occurrences server-side.
    let body: IncomeRuleInput = full
    if (r) {
      body = {}
      if (full.source !== r.source) body.source = full.source
      if (full.amount_minor !== r.amount_minor) body.amount_minor = full.amount_minor
      if (full.currency !== r.currency) body.currency = full.currency
      if (full.auto_confirm !== r.auto_confirm) body.auto_confirm = full.auto_confirm
      if (full.scope !== r.scope) body.scope = full.scope
      if (cadence !== r.cadence || (cadence === 'monthly' ? day !== r.anchor_day : anchor !== r.anchor_date)) {
        body.cadence = cadence
        if (cadence === 'monthly') body.anchor_day = day
        else body.anchor_date = anchor
      }
    }
    setBusy(true)
    try {
      if (r) {
        if (Object.keys(body).length) await updateRule(r.id, body)
        showToast({ message: f.saved })
      } else {
        await createRule(full)
        showToast({ message: f.created })
      }
      onSaved()
      onClose()
    } catch (err) {
      if (err instanceof ApiError && err.fields) {
        const x = err.fields
        setErrs({
          ...(x.source ? { source: f.required } : {}),
          ...(x.amount_minor || x.amount ? { amount: f.invalidAmount } : {}),
          ...(x.anchor_date ? { anchor: f.required } : {}),
        })
      }
      showToast({ message: err instanceof ApiError && err.status === 403 ? t.common.error : s.failed, tone: 'over' })
    } finally {
      setBusy(false)
    }
  }

  const deactivate = async () => {
    if (!r) return
    setBusy(true)
    try {
      await deactivateRule(r.id)
      showToast({ message: f.deactivated, tone: 'info' })
      onSaved()
      onClose()
    } catch {
      showToast({ message: s.failed, tone: 'over' })
    } finally {
      setBusy(false)
    }
  }

  const reactivate = async () => {
    if (!r) return
    setBusy(true)
    try {
      await updateRule(r.id, { active: true })
      showToast({ message: f.saved })
      onSaved()
      onClose()
    } catch {
      showToast({ message: s.failed, tone: 'over' })
    } finally {
      setBusy(false)
    }
  }

  return (
    <Modal
      open={!!rule}
      onClose={onClose}
      title={r ? f.editTitle : f.newTitle}
      footer={
        <>
          {r && r.active && !confirmOff && (
            <Button variant="danger" onClick={() => setConfirmOff(true)} disabled={busy} className="inc-modal__left">
              {f.deactivate}
            </Button>
          )}
          {r && !r.active && (
            <Button onClick={reactivate} disabled={busy} className="inc-modal__left">
              {f.reactivate}
            </Button>
          )}
          <Button onClick={onClose}>{t.common.cancel}</Button>
          <Button variant="primary" onClick={save} loading={busy}>
            {r ? f.save : f.create}
          </Button>
        </>
      }
    >
      <form
        className="inc-form"
        onSubmit={(e) => {
          e.preventDefault()
          void save()
        }}
      >
        {confirmOff && r && (
          <div className="inc-warn" role="alert">
            <p>{f.deactivateBody}</p>
            <div className="inc-warn__btns">
              <Button size="sm" onClick={() => setConfirmOff(false)}>
                {t.common.cancel}
              </Button>
              <Button size="sm" variant="danger" onClick={deactivate} loading={busy}>
                {f.deactivate}
              </Button>
            </div>
          </div>
        )}
        <Field label={f.source} error={errs.source}>
          <Input data-autofocus value={source} maxLength={120} placeholder={f.sourcePh} onChange={(e) => setSource(e.target.value)} />
        </Field>
        <div className="inc-form__row">
          <Field label={f.amount} error={errs.amount} className="inc-form__grow">
            <AmountInput size="md" value={amount} onChange={setAmount} currency={currency} />
          </Field>
          <div className="ui-field">
            <span className="ui-field__label">{f.currency}</span>
            <Segmented<Currency> label={f.currency} variant="inset" value={currency} onChange={setCurrency} itemClassName="num" options={CURRENCIES.map((c) => ({ value: c, label: c }))} />
          </div>
        </div>
        <div className="ui-field">
          <span className="ui-field__label">{f.cadence}</span>
          <Segmented<Cadence>
            label={f.cadence}
            variant="inset"
            block
            value={cadence}
            onChange={setCadence}
            options={[
              { value: 'monthly', label: f.monthlyOpt },
              { value: 'biweekly', label: f.biweeklyOpt },
            ]}
          />
        </div>
        {cadence === 'monthly' ? (
          <Field label={f.day} hint={f.dayHint}>
            <Select value={String(day)} onChange={(e) => setDay(Number(e.target.value))} options={Array.from({ length: 31 }, (_, i) => ({ value: String(i + 1), label: String(i + 1) }))} />
          </Field>
        ) : (
          <Field label={f.anchor} error={errs.anchor}>
            <Input type="date" value={anchor} onChange={(e) => setAnchor(e.target.value)} />
          </Field>
        )}
        <div className="ui-field">
          <span className="ui-field__label">{f.scope}</span>
          <Segmented<Scope>
            label={f.scope}
            variant="inset"
            value={scope}
            onChange={setScope}
            options={[
              { value: 'household', label: s.household },
              { value: 'personal', label: s.personal },
            ]}
          />
        </div>
        <Switch checked={auto} onChange={setAuto} label={f.auto} description={f.autoDesc} />
        <button type="submit" hidden aria-hidden="true" tabIndex={-1} />
      </form>
    </Modal>
  )
}
