// First-run guide: a popup stepper (balance, salary, bills, budgets, family, Calendar), every step
// skippable. Opens by itself for a new user until finished or hidden; Settings and the sidebar card
// open it again. Progress is read from real data, so work done elsewhere counts as done.
import { useCallback, useEffect, useRef, useState } from 'react'
import { useLocation } from 'react-router-dom'
import { notifyLedgerChanged } from '../api/agent'
import { getCalendarStatus } from '../api/calendar'
import { getSmsStatus } from '../api/sms'
import { SmsImportPanel } from '../components/SmsImport'
import { ApiError } from '../api/client'
import { createRule, listRules, tbilisiToday, updateRule, type IncomeRule } from '../api/income'
import { createBill, deleteBill, getEnvelopes, listBills, listCategories, putEnvelopes, suggestBudgets, budgetFacts, updateBill, type Bill, type BudgetSuggestion, type Category, type Currency, type Envelope } from '../api/ledger'
import { inviteMember, listMembers } from '../api/members'
import { getHousehold, putHousehold, type Household } from '../api/setup'
import { useSession } from '../app/session'
import { AmountInput, Button, CURRENCIES, currencySymbol, Field, formatMoney, Icon, IconButton, Input, minorToDecimal, Modal, parseAmount, Select, setOnboardingDone, showToast, Skeleton, Spinner, usePreferences } from '../design'
import { useI18n } from '../i18n'
import { isEmail, inviteLink } from '../pages/family/model'
import { ShareBody } from '../pages/family/Share'
import { GUIDE_OPEN } from './events'
import { BILL_PRESETS, buildSteps, firstOpen, parseBills, parseDay, planBills, progress, suggestedLimit, type BillRow, type GuideFacts, type GuideStep, type StepId } from './model'
import { laterThisSession, setGuideProgress } from './store'
import './guide.css'

interface Loaded {
  facts: GuideFacts
  household: Household | null
  categories: Category[]
  envelopes: Envelope[]
  bills: Bill[]
  rules: IncomeRule[]
}

async function loadFacts(role: 'ADMIN' | 'MEMBER'): Promise<Loaded> {
  const admin = role === 'ADMIN'
  const period = tbilisiToday().slice(0, 7)
  const [household, rules, bills, env, members, cal, categories, sms] = await Promise.all([
    admin ? getHousehold().catch(() => null) : Promise.resolve(null),
    listRules({ scope: 'all' }).catch(() => []),
    admin ? listBills({ scope: 'all', active: true }).catch(() => []) : Promise.resolve([]),
    admin ? getEnvelopes({ period, scope: 'household' }).catch(() => null) : Promise.resolve(null),
    admin ? listMembers().catch(() => []) : Promise.resolve([]),
    getCalendarStatus().catch(() => null),
    admin ? listCategories().catch(() => []) : Promise.resolve([]),
    getSmsStatus().catch(() => null),
  ])
  return {
    household,
    categories,
    envelopes: env?.items ?? [],
    bills,
    rules,
    facts: {
      role,
      openingBalanceMinor: household?.opening_balance_minor ?? null,
      incomeRules: rules.length,
      bills: bills.length,
      budgetLimitMinor: (env?.items ?? []).reduce((a, e) => a + e.limit_minor, 0),
      people: members.length,
      calendarConnected: !!cal?.connected,
      smsReceived: !!sms?.enabled && sms.messages.length > 0,
    },
  }
}

export function OnboardingGuide() {
  const { me } = useSession()
  const { loaded, onboardingDone } = usePreferences()
  const [open, setOpen] = useState(false)
  const [data, setData] = useState<Loaded | null>(null)
  const [steps, setSteps] = useState<GuideStep[]>([])
  const [i, setI] = useState(0)
  const role = me?.role
  const doneRef = useRef(onboardingDone)
  doneRef.current = onboardingDone

  const refresh = useCallback(async () => {
    if (!role) return null
    const d = await loadFacts(role)
    const st = buildSteps(d.facts)
    setData(d)
    setSteps(st)
    // The sidebar card shows only while the guide is unfinished (not when reopened from Settings).
    setGuideProgress(doneRef.current ? null : progress(st))
    return st
  }, [role])

  // Load progress for the sidebar card while the guide is not finished; open it once per session.
  useEffect(() => {
    if (!loaded || !role) return
    if (onboardingDone) {
      setGuideProgress(null)
      return
    }
    let live = true
    void refresh().then((st) => {
      if (!live || !st) return
      if (!laterThisSession.get()) {
        setI(firstOpen(st))
        setOpen(true)
      }
    })
    return () => {
      live = false
    }
  }, [loaded, onboardingDone, role, refresh])

  useEffect(() => {
    const on = (e: Event) => {
      const restart = !!(e as CustomEvent<{ restart?: boolean }>).detail?.restart
      void refresh().then((st) => st && setI(restart ? 0 : firstOpen(st)))
      setOpen(true)
    }
    window.addEventListener(GUIDE_OPEN, on)
    return () => window.removeEventListener(GUIDE_OPEN, on)
  }, [refresh])

  if (!open || !me) return null
  const close = () => {
    laterThisSession.set()
    setOpen(false)
  }
  const finish = async () => {
    setOpen(false)
    setGuideProgress(null)
    try {
      await setOnboardingDone(true)
    } catch {
      /* the card stays; harmless */
    }
  }
  const next = async () => {
    const st = (await refresh()) ?? steps
    if (i >= st.length - 1) return finish()
    setI(i + 1)
  }

  return (
    <GuideModal
      steps={steps}
      index={i}
      data={data}
      onIndex={setI}
      onNext={() => void next()}
      onBack={() => setI(Math.max(0, i - 1))}
      onLater={close}
      onFinish={() => void finish()}
    />
  )
}

interface GuideModalProps {
  steps: GuideStep[]
  index: number
  data: Loaded | null
  onIndex: (i: number) => void
  onNext: () => void
  onBack: () => void
  onLater: () => void
  onFinish: () => void
}

function GuideModal({ steps, index, data, onIndex, onNext, onBack, onLater, onFinish }: GuideModalProps) {
  const { t } = useI18n()
  const g = t.onboarding
  const step = steps[index]
  const last = index >= steps.length - 1
  const [saving, setSaving] = useState(false)
  const [save, setSave] = useState<(() => Promise<boolean>) | null>(null)

  // Each step registers its save action; "Save and continue" runs it, "Skip" does not.
  // (Child effects run before this component's, so each step clears its own action on unmount.)
  const register = useCallback((fn: (() => Promise<boolean>) | null) => setSave(() => fn), [])

  const saveNext = async () => {
    if (!save) return onNext()
    setSaving(true)
    try {
      if (await save()) onNext()
    } finally {
      setSaving(false)
    }
  }

  return (
    <Modal
      open
      onClose={onLater}
      size="lg"
      className="guide"
      title={g.title}
      description={step ? g.stepOf(index + 1, steps.length) : undefined}
      footer={
        <div className="guide__foot">
          <Button variant="subtle" onClick={onFinish} className="guide__hide">
            {g.hide}
          </Button>
          <span className="guide__spacer" />
          {index > 0 && (
            <Button onClick={onBack} icon="chevron-left">
              {g.back}
            </Button>
          )}
          {!last && (
            <Button onClick={onNext} disabled={saving}>
              {g.skip}
            </Button>
          )}
          {last ? (
            <Button variant="primary" onClick={save ? () => void saveNext() : onFinish} loading={saving} icon="check">
              {g.finish}
            </Button>
          ) : (
            <Button variant="primary" onClick={() => void saveNext()} loading={saving}>
              {save ? g.saveNext : g.next}
            </Button>
          )}
        </div>
      }
    >
      <ol className="guide__steps" aria-label={g.stepsLabel}>
        {steps.map((s, k) => (
          <li key={s.id}>
            <button type="button" className={['guide__dot', k === index && 'is-on', s.done && 'is-done'].filter(Boolean).join(' ')} aria-current={k === index ? 'step' : undefined} onClick={() => onIndex(k)}>
              <span className="guide__dot-n num" aria-hidden="true">
                {s.done ? <Icon name="check" size={12} strokeWidth={2.4} /> : k + 1}
              </span>
              <span className="guide__dot-l">{g.names[s.id]}</span>
              {s.done && <span className="sr-only">{g.done}</span>}
            </button>
          </li>
        ))}
      </ol>
      {!data || !step ? (
        <div className="guide__body guide__loading" aria-busy="true" />
      ) : (
        <div className="guide__body" key={step.id}>
          <StepBody id={step.id} done={step.done} data={data} register={register} />
        </div>
      )}
    </Modal>
  )
}

type Register = (fn: (() => Promise<boolean>) | null) => void

function StepBody({ id, done, data, register }: { id: StepId; done: boolean; data: Loaded; register: Register }) {
  switch (id) {
    case 'balance':
      return <BalanceStep data={data} register={register} />
    case 'salary':
      return <SalaryStep done={done} data={data} register={register} />
    case 'bills':
      return <BillsStep data={data} register={register} />
    case 'budgets':
      return <BudgetsStep data={data} register={register} />
    case 'sms':
      return <SmsStep />
    case 'family':
      return <FamilyStep />
    case 'calendar':
      return <CalendarStep done={done} />
  }
}

function StepHead({ title, body }: { title: string; body: string }) {
  return (
    <div className="guide__head">
      <h3 className="guide__title">{title}</h3>
      <p className="guide__text">{body}</p>
    </div>
  )
}

function useSaveError() {
  const { t } = useI18n()
  return useCallback((e: unknown) => showToast({ message: e instanceof ApiError && e.message ? `${t.onboarding.saveError} (${e.message})` : t.onboarding.saveError, tone: 'over' }), [t])
}

function BalanceStep({ data, register }: { data: Loaded; register: Register }) {
  const { t, locale } = useI18n()
  const g = t.onboarding.balance
  const h = data.household
  const [v, setV] = useState(h?.opening_balance_minor ? minorToDecimal(h.opening_balance_minor, locale) : '')
  const [err, setErr] = useState<string | null>(null)
  const fail = useSaveError()
  useEffect(() => {
    register(async () => {
      if (!v.trim() || !h) return true
      const minor = parseAmount(v)
      if (minor == null) {
        setErr(t.setup.invalidAmount)
        return false
      }
      if (minor === h.opening_balance_minor) return true
      try {
        await putHousehold({ primary_currency: h.primary_currency, default_locale: h.default_locale, opening_balance_minor: minor })
        notifyLedgerChanged('guide')
        return true
      } catch (e) {
        fail(e)
        return false
      }
    })
    return () => register(null)
  }, [v, h, register, t.setup.invalidAmount, fail])
  return (
    <>
      <StepHead title={g.title} body={g.body} />
      <Field label={g.label} error={err ?? undefined}>
        <AmountInput
          value={v}
          onChange={(x) => {
            setV(x)
            setErr(null)
          }}
          currency={h?.primary_currency ?? 'GEL'}
          autoFocus
        />
      </Field>
    </>
  )
}

/** Compact GEL / USD / EUR picker for an amount field. */
function CurrencySelect({ value, onChange, label }: { value: Currency; onChange: (c: Currency) => void; label: string }) {
  return (
    <Select
      className="guide__cur num"
      aria-label={label}
      value={value}
      onChange={(e) => onChange(e.target.value as Currency)}
      options={CURRENCIES.map((c) => ({ value: c, label: `${currencySymbol(c)} ${c}` }))}
    />
  )
}

/** Amount field with its currency picker; Field's id / aria props go to the amount input. */
function AmountCur(p: {
  id?: string
  'aria-invalid'?: boolean
  'aria-describedby'?: string
  'aria-label'?: string
  value: string
  onChange: (v: string) => void
  currency: Currency
  onCurrency: (c: Currency) => void
  curLabel: string
  autoFocus?: boolean
}) {
  return (
    <div className="guide__amt">
      <AmountInput size="md" id={p.id} aria-invalid={p['aria-invalid']} aria-describedby={p['aria-describedby']} aria-label={p['aria-label']} value={p.value} onChange={p.onChange} currency={p.currency} autoFocus={p.autoFocus} />
      <CurrencySelect value={p.currency} onChange={p.onCurrency} label={p.curLabel} />
    </div>
  )
}

function SalaryStep({ done, data, register }: { done: boolean; data: Loaded; register: Register }) {
  const { t, locale } = useI18n()
  const g = t.onboarding.salary
  // Going through the guide again edits the existing monthly salary instead of adding another one.
  const rule = data.rules.find((r) => r.active && r.cadence === 'monthly') ?? null
  const [source, setSource] = useState(rule?.source ?? g.sourceDefault)
  const [amount, setAmount] = useState(rule ? minorToDecimal(rule.amount_minor, locale) : '')
  const [cur, setCur] = useState<Currency>(rule?.currency ?? 'GEL')
  const [day, setDay] = useState(rule?.anchor_day ? String(rule.anchor_day) : '')
  const [err, setErr] = useState<{ amount?: string; day?: string }>({})
  const fail = useSaveError()
  useEffect(() => {
    register(async () => {
      if (!amount.trim() && !day.trim()) return true
      const minor = parseAmount(amount)
      const d = parseDay(day)
      const e = { amount: minor == null || minor <= 0 ? g.amountError : undefined, day: d == null ? g.dayError : undefined }
      setErr(e)
      if (e.amount || e.day) return false
      const name = source.trim() || g.sourceDefault
      try {
        if (rule) {
          if (rule.source === name && rule.amount_minor === minor && rule.currency === cur && rule.anchor_day === d) return true
          await updateRule(rule.id, { source: name, amount_minor: minor!, currency: cur, anchor_day: d! })
        } else {
          await createRule({ source: name, amount_minor: minor!, currency: cur, cadence: 'monthly', anchor_day: d!, scope: 'household' })
        }
        notifyLedgerChanged('guide')
        return true
      } catch (x) {
        fail(x)
        return false
      }
    })
    return () => register(null)
  }, [source, amount, day, cur, rule, register, g, fail])
  return (
    <>
      <StepHead title={g.title} body={g.body} />
      {done && <p className="guide__ok"><Icon name="check" size={14} /> {rule ? g.editing : t.onboarding.done}</p>}
      <div className="guide__grid guide__grid--salary">
        <Field label={g.source}>
          <Input value={source} onChange={(e) => setSource(e.target.value)} maxLength={120} />
        </Field>
        <Field label={g.amount} error={err.amount}>
          <AmountCur value={amount} onChange={setAmount} currency={cur} onCurrency={setCur} curLabel={t.onboarding.currency} autoFocus />
        </Field>
        <Field label={g.day} error={err.day}>
          <Input inputMode="numeric" mono value={day} onChange={(e) => setDay(e.target.value.replace(/\D/g, '').slice(0, 2))} placeholder="25" />
        </Field>
      </div>
    </>
  )
}

const emptyBill = (): BillRow => ({ name: '', amount: '', currency: 'GEL', day: '' })

function BillsStep({ data, register }: { data: Loaded; register: Register }) {
  const { t, locale } = useI18n()
  const g = t.onboarding.bills
  const saved = data.bills
  // Saved bills come back as editable rows (with their id); one empty row to add a new one.
  const [rows, setRows] = useState<BillRow[]>(() => [
    ...saved.map((b) => ({ id: b.id, name: b.name, amount: minorToDecimal(b.amount_minor, locale), currency: b.currency, day: String(b.due_day) })),
    emptyBill(),
    ...(saved.length ? [] : [emptyBill()]),
  ])
  const [errors, setErrors] = useState<Record<number, 'name' | 'amount' | 'day'>>({})
  const fail = useSaveError()
  const set = (k: number, patch: Partial<BillRow>) => {
    setRows((rs) => rs.map((r, j) => (j === k ? { ...r, ...patch } : r)))
    setErrors((e) => {
      const n = { ...e }
      delete n[k]
      return n
    })
  }
  const removeRow = (k: number) => {
    setRows((rs) => {
      const next = rs.filter((_, j) => j !== k)
      return next.length ? next : [emptyBill()]
    })
    setErrors({})
  }
  const addPreset = (name: string) =>
    setRows((rs) => {
      if (rs.some((r) => r.name === name)) return rs
      const empty = rs.findIndex((r) => !r.id && !r.name.trim() && !r.amount.trim() && !r.day.trim())
      return empty >= 0 ? rs.map((r, j) => (j === empty ? { ...r, name } : r)) : [...rs, { ...emptyBill(), name }]
    })
  useEffect(() => {
    register(async () => {
      const { bills, errors: e } = parseBills(rows)
      setErrors(e)
      if (Object.keys(e).length) return false
      const plan = planBills(bills, saved)
      try {
        for (const id of plan.remove) await deleteBill(id)
        for (const u of plan.update) await updateBill(u.id, u.patch)
        for (const b of plan.create) await createBill({ ...b, scope: 'household' })
        if (plan.remove.length || plan.update.length || plan.create.length) notifyLedgerChanged('guide')
        return true
      } catch (x) {
        fail(x)
        return false
      }
    })
    return () => register(null)
  }, [rows, saved, register, fail])
  return (
    <>
      <StepHead title={g.title} body={g.body} />
      <div className="guide__chips">
        <span className="guide__chips-l">{g.quick}</span>
        {BILL_PRESETS.map((p) => (
          <button key={p} type="button" className="guide__chip" onClick={() => addPreset(g.presets[p])}>
            <Icon name="plus" size={12} strokeWidth={2} />
            {g.presets[p]}
          </button>
        ))}
      </div>
      <div className="guide__bills">
        {rows.map((r, k) => (
          <div key={r.id ?? `new-${k}`} className="guide__grid guide__grid--bill">
            <Field label={k === 0 ? g.name : undefined} error={errors[k] === 'name' ? g.errors.name : undefined}>
              <Input value={r.name} onChange={(e) => set(k, { name: e.target.value })} aria-label={`${g.name} ${k + 1}`} maxLength={120} />
            </Field>
            <Field label={k === 0 ? g.amount : undefined} error={errors[k] === 'amount' ? g.errors.amount : undefined}>
              <AmountCur value={r.amount} onChange={(v) => set(k, { amount: v })} currency={r.currency ?? 'GEL'} onCurrency={(c) => set(k, { currency: c })} aria-label={`${g.amount} ${k + 1}`} curLabel={`${t.onboarding.currency} ${k + 1}`} />
            </Field>
            <Field label={k === 0 ? g.day : undefined} error={errors[k] === 'day' ? g.errors.day : undefined}>
              <Input inputMode="numeric" mono value={r.day} onChange={(e) => set(k, { day: e.target.value.replace(/\D/g, '').slice(0, 2) })} aria-label={`${g.day} ${k + 1}`} placeholder="1" />
            </Field>
            <IconButton icon="trash" label={g.remove(r.name || String(k + 1))} onClick={() => removeRow(k)} className="guide__del" />
          </div>
        ))}
        <div className="guide__bills-foot">
          {rows.length < 12 && (
            <Button size="sm" icon="plus" onClick={() => setRows((rs) => [...rs, emptyBill()])} className="guide__more">
              {g.more}
            </Button>
          )}
          {saved.length > 0 && <span className="guide__hint">{g.savedHint}</span>}
        </div>
      </div>
    </>
  )
}

function BudgetsStep({ data, register }: { data: Loaded; register: Register }) {
  const { t, locale } = useI18n()
  const g = t.onboarding.budgets
  const fail = useSaveError()
  const hasSaved = data.envelopes.some((e) => e.limit_minor > 0)
  const [vals, setVals] = useState<Record<string, string>>(() =>
    Object.fromEntries(
      data.categories.map((c) => {
        const e = data.envelopes.find((x) => x.category_id === c.id)
        return [c.id, e && e.limit_minor > 0 ? minorToDecimal(e.limit_minor, locale) : '']
      }),
    ),
  )
  const [sug, setSug] = useState<BudgetSuggestion | null>(null)
  const [facts, setFacts] = useState<BudgetSuggestion | null>(null)
  const [factsFailed, setFactsFailed] = useState(false)
  const [busy, setBusy] = useState(false)

  // Ask the AI (or the built-in split) for limits; fills the form, saves nothing.
  const suggest = useCallback(async () => {
    setBusy(true)
    try {
      const r = await suggestBudgets(locale)
      setSug(r)
      setVals(Object.fromEntries(data.categories.map((c) => [c.id, minorToDecimal(r.items.find((x) => x.category_id === c.id)?.limit_minor ?? suggestedLimit(c.slug), locale)])))
    } catch {
      setVals((v) => Object.fromEntries(data.categories.map((c) => [c.id, v[c.id] || minorToDecimal(suggestedLimit(c.slug), locale)])))
      showToast({ message: g.suggestError, tone: 'over' })
    } finally {
      setBusy(false)
    }
  }, [data.categories, locale, g.suggestError])

  // First visit: suggest right away. Saved budgets are shown as they are; "Suggest again" resets them.
  useEffect(() => {
    if (!hasSaved) void suggest()
    else
      budgetFacts()
        .then(setFacts)
        .catch(() => setFactsFailed(true))
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [])

  const total = Object.values(vals).reduce((a, v) => a + Math.max(0, parseAmount(v) ?? 0), 0)
  useEffect(() => {
    register(async () => {
      const items = data.categories.map((c) => ({
        category_id: c.id,
        limit_minor: Math.max(0, parseAmount(vals[c.id] ?? '') ?? 0),
        rollover: data.envelopes.find((x) => x.category_id === c.id)?.rollover ?? true,
      }))
      try {
        await putEnvelopes(items, { period: tbilisiToday().slice(0, 7), scope: 'household' })
        notifyLedgerChanged('guide')
        return true
      } catch (x) {
        fail(x)
        return false
      }
    })
    return () => register(null)
  }, [vals, data, register, fail])

  const money = (m: number) => formatMoney(m, 'GEL', locale)
  const income = (sug ?? facts)?.income_minor ?? null
  const bills = (sug ?? facts)?.bills_minor ?? 0
  const left = income != null && income > 0 ? income - bills - total : null
  // Old numbers are hidden while the AI works or the saved-budget figures load.
  const waiting = busy || (hasSaved && !sug && !facts && !factsFailed)
  const sugText = (s: BudgetSuggestion) =>
    s.source === 'ai' ? s.note?.trim() || g.fromAI : g.fromRules(g.reasons[s.reason as keyof typeof g.reasons] ?? g.reasons.ai_error)
  const pending = <Skeleton width={88} height={13} radius={6} />
  return (
    <>
      <StepHead title={g.title} body={g.body} />
      <div className="guide__sug">
        {busy ? (
          <span className="guide__sug-t" role="status">
            <Spinner size={14} />
            <span>{g.thinking}</span>
          </span>
        ) : sug ? (
          <span className="guide__sug-t">
            <Icon name={sug.source === 'ai' ? 'sparkle' : 'info'} size={14} color={sug.source === 'ai' ? 'var(--accent)' : undefined} />
            <span>{sugText(sug)}</span>
          </span>
        ) : (
          <span className="guide__sug-t dim">{g.savedNote}</span>
        )}
        <Button size="sm" icon="sparkle" onClick={() => void suggest()} loading={busy}>
          {sug || hasSaved ? g.again : g.suggest}
        </Button>
      </div>
      <div className="guide__budgets" aria-busy={busy || undefined}>
        {data.categories.map((c) => (
          <label key={c.id} className="guide__budget">
            <span className="guide__budget-name">
              <span className="guide__budget-dot" style={{ background: `var(--cat-${c.slug})` }} aria-hidden="true" />
              {locale === 'ka' ? c.name_ka : c.name_en}
            </span>
            {busy ? (
              <Skeleton height={50} radius={12} />
            ) : (
              <AmountInput size="md" aria-label={locale === 'ka' ? c.name_ka : c.name_en} value={vals[c.id] ?? ''} onChange={(v) => setVals((s) => ({ ...s, [c.id]: v }))} currency="GEL" />
            )}
          </label>
        ))}
      </div>
      {waiting ? (
        <dl className="guide__sum" aria-busy="true">
          <div>
            <dt>{g.income}</dt>
            <dd>{pending}</dd>
          </div>
          <div>
            <dt>− {g.bills}</dt>
            <dd>{pending}</dd>
          </div>
          <div>
            <dt>− {g.total}</dt>
            <dd>{busy ? pending : <span className="num">{money(total)}</span>}</dd>
          </div>
          <div className="guide__left is-wait">
            <dt>{g.calculating}</dt>
            <dd>{pending}</dd>
          </div>
        </dl>
      ) : (
        <dl className="guide__sum">
          {income != null && income > 0 && (
            <>
              <div>
                <dt>{g.income}</dt>
                <dd className="num">{money(income)}</dd>
              </div>
              <div>
                <dt>− {g.bills}</dt>
                <dd className="num">{money(bills)}</dd>
              </div>
            </>
          )}
          <div>
            <dt>{income != null && income > 0 ? '− ' : ''}{g.total}</dt>
            <dd className="num">{money(total)}</dd>
          </div>
          {left != null && (
            <div className={`guide__left${left < 0 ? ' is-over' : ''}`} aria-live="polite">
              <dt>{left < 0 ? g.over : g.left}</dt>
              <dd className="num">{money(Math.abs(left))}</dd>
            </div>
          )}
        </dl>
      )}
      {!waiting && income === 0 && <p className="guide__hint">{g.noIncome}</p>}
    </>
  )
}

function SmsStep() {
  const { t } = useI18n()
  return (
    <>
      <StepHead title={t.sms.title} body={t.onboarding.smsBody} />
      <SmsImportPanel />
    </>
  )
}

function FamilyStep() {
  const { t } = useI18n()
  const g = t.onboarding.family
  const f = t.family
  const [email, setEmail] = useState('')
  const [err, setErr] = useState<string | null>(null)
  const [busy, setBusy] = useState(false)
  const [invited, setInvited] = useState<string | null>(null)
  const submit = async () => {
    const v = email.trim().toLowerCase()
    if (!isEmail(v)) return setErr(f.emailInvalid)
    setBusy(true)
    try {
      const m = await inviteMember(v)
      setInvited(m.email)
      setEmail('')
    } catch (e) {
      setErr(e instanceof ApiError && e.status === 409 ? f.emailExists : t.common.error)
    } finally {
      setBusy(false)
    }
  }
  const link = inviteLink(window.location.origin)
  return (
    <>
      <StepHead title={g.title} body={g.body} />
      <form
        className="guide__invite"
        noValidate
        onSubmit={(e) => {
          e.preventDefault()
          void submit()
        }}
      >
        <Field label={g.email} error={err ?? undefined}>
          <Input
            type="email"
            inputMode="email"
            autoComplete="off"
            placeholder={f.emailPh}
            value={email}
            onChange={(e) => {
              setEmail(e.target.value)
              setErr(null)
            }}
          />
        </Field>
        <Button type="submit" variant="primary" icon="plus" loading={busy} disabled={!email.trim()}>
          {g.invite}
        </Button>
      </form>
      {invited && (
        <div className="guide__shared">
          <p className="guide__text">{g.invited(invited)}</p>
          <ShareBody message={f.message(link, invited)} link={link} />
        </div>
      )}
    </>
  )
}

function CalendarStep({ done }: { done: boolean }) {
  const { t } = useI18n()
  const g = t.onboarding.calendar
  const loc = useLocation()
  return (
    <>
      <StepHead title={g.title} body={g.body} />
      {done ? (
        <p className="guide__ok">
          <Icon name="check" size={14} /> {g.connected}
        </p>
      ) : (
        <div>
          <a className="ui-btn ui-btn--ghost" href={'/auth/google/login?calendar=1&next=' + encodeURIComponent(loc.pathname)}>
            <Icon name="calendar" size={15} />
            {g.connect}
          </a>
        </div>
      )}
      <div className="guide__allset">
        <Icon name="sparkle" size={16} color="var(--accent)" />
        <div>
          <div className="guide__allset-t">{t.onboarding.allSet}</div>
          <p className="guide__text">{t.onboarding.allSetBody}</p>
        </div>
      </div>
    </>
  )
}
