// Dynamic (ad-hoc) income: kind chips, amount + source, POST /api/income with a 5 s undo
// (ledger soft delete), and this month's income list.
import { useState } from 'react'
import { ApiError } from '../../api/client'
import { notifyLedgerChanged } from '../../api/agent'
import { logIncome, tbilisiToday } from '../../api/income'
import { deleteTransaction, type Scope, type Transaction } from '../../api/ledger'
import { AmountInput, Button, CURRENCIES, EmptyState, Field, formatMoney, Glass, Icon, Input, Money, parseAmount, relativeDay, Segmented, showToast, Skeleton, type Currency } from '../../design'
import { useI18n } from '../../i18n'

export function DynamicCard({ items, onChanged }: { items: Transaction[] | null; onChanged: () => void }) {
  const { t, locale } = useI18n()
  const s = t.income
  const today = tbilisiToday()
  const [kind, setKind] = useState(0)
  const [amount, setAmount] = useState('')
  const [currency, setCurrency] = useState<Currency>('GEL')
  const [source, setSource] = useState('')
  const [date, setDate] = useState(today)
  const [scope, setScope] = useState<Scope>('household')
  const [err, setErr] = useState<string | null>(null)
  const [busy, setBusy] = useState(false)
  const [fresh, setFresh] = useState<string | null>(null)
  const [hidden, setHidden] = useState<Set<string>>(new Set())

  const amt = parseAmount(amount)
  const valid = amt !== null && amt > 0

  const submit = async () => {
    if (!valid) {
      setErr(s.ruleForm.invalidAmount)
      return
    }
    setErr(null)
    setBusy(true)
    const label = s.kinds[kind]
    try {
      const tx = await logIncome({ amount_minor: amt!, currency, source: source.trim() || label, occurred_at: date, scope, note: label })
      setFresh(tx.id)
      setAmount('')
      setSource('')
      showToast({
        message: s.logged(formatMoney(tx.amount_minor, tx.currency, locale)),
        undo: async () => {
          await deleteTransaction(tx.id)
          setHidden((h) => new Set(h).add(tx.id))
          notifyLedgerChanged('income')
          onChanged()
        },
      })
      notifyLedgerChanged('income')
      onChanged()
    } catch (e) {
      setErr(e instanceof ApiError && e.code === 'upstream' ? s.fxFailed : e instanceof ApiError && e.fields?.occurred_at ? s.dateInvalid : s.failed)
    } finally {
      setBusy(false)
    }
  }

  const list = (items ?? []).filter((x) => !hidden.has(x.id))

  return (
    <Glass as="section" pad="md" className="inc-dyn in" style={{ ['--i' as string]: 3 }} aria-labelledby="inc-dyn-title">
      <h2 id="inc-dyn-title" className="inc-h2">
        {s.dynamic}
      </h2>
      <form
        className="inc-form"
        onSubmit={(e) => {
          e.preventDefault()
          void submit()
        }}
      >
        <div className="inc-kinds" role="radiogroup" aria-label={s.kindLabel}>
          {s.kinds.map((k, i) => (
            <button key={k} type="button" role="radio" aria-checked={kind === i} tabIndex={kind === i ? 0 : -1} className="ui-chip" onClick={() => setKind(i)} onKeyDown={(e) => {
              const d = e.key === 'ArrowRight' ? 1 : e.key === 'ArrowLeft' ? -1 : 0
              if (!d) return
              e.preventDefault()
              const n = (i + d + s.kinds.length) % s.kinds.length
              setKind(n)
              ;((e.currentTarget.parentElement?.children[n] as HTMLElement | undefined) ?? null)?.focus()
            }}>
              {k}
            </button>
          ))}
        </div>
        <div className="inc-form__row">
          <Field label={s.amount} error={err ?? undefined} className="inc-dyn__amt">
            <AmountInput size="md" value={amount} onChange={setAmount} currency={currency} />
          </Field>
          <div className="ui-field">
            <span className="ui-field__label">{s.ruleForm.currency}</span>
            <Segmented<Currency> label={s.ruleForm.currency} variant="inset" size="sm" value={currency} onChange={setCurrency} itemClassName="num" options={CURRENCIES.map((c) => ({ value: c, label: c }))} />
          </div>
        </div>
        <div className="inc-form__row">
          <Field label={s.ruleForm.source} className="inc-form__grow">
            <Input value={source} maxLength={120} placeholder={s.source} onChange={(e) => setSource(e.target.value)} />
          </Field>
          <Field label={s.date} className="inc-dyn__date">
            <Input type="date" value={date} max={today} onChange={(e) => setDate(e.target.value || today)} />
          </Field>
        </div>
        <Segmented<Scope>
          label={s.ruleForm.scope}
          variant="subtle"
          size="sm"
          value={scope}
          onChange={setScope}
          options={[
            { value: 'household', label: s.household },
            { value: 'personal', label: s.personal },
          ]}
        />
        <Button type="submit" variant="primary" size="lg" block loading={busy} disabled={!valid}>
          {s.log}
        </Button>
      </form>

      <div className="inc-list">
        <h3 className="ui-card__title">{s.thisMonth}</h3>
        {items === null ? (
          <Skeleton height={44} radius={10} />
        ) : list.length === 0 ? (
          <EmptyState compact icon="income" title={s.noIncome} />
        ) : (
          <ul>
            {list.slice(0, 6).map((x) => (
              <li key={x.id} className={fresh === x.id ? 'row-in' : undefined}>
                <span className="inc-list__icon" aria-hidden="true">
                  <Icon name={x.source === 'income_rule' ? 'repeat' : 'income'} size={14} color="var(--good)" />
                </span>
                <div className="inc-list__text">
                  <div className="inc-list__src">{x.merchant || s.kinds[3]}</div>
                  <div className="inc-list__meta">
                    {x.source === 'income_rule' ? s.payday : x.note || s.kinds[3]} · {relativeDay(x.occurred_at, today, t.shell)}
                  </div>
                </div>
                <Money minor={x.amount_minor} currency={x.currency} signed tone="good" />
              </li>
            ))}
          </ul>
        )}
      </div>
    </Glass>
  )
}
