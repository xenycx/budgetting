// First-run guide: a popup stepper (balance, salary, bills, budgets, family, Calendar), every step
// skippable. Opens by itself for a new user until finished or hidden; Settings and the sidebar card
// open it again. Progress is read from real data, so work done elsewhere counts as done.
import { useCallback, useEffect, useRef, useState } from 'react'
import { useLocation } from 'react-router-dom'
import { notifyLedgerChanged } from '../api/agent'
import { getCalendarStatus } from '../api/calendar'
import { ApiError } from '../api/client'
import { createRule, listRules, tbilisiToday } from '../api/income'
import { createBill, getEnvelopes, listBills, listCategories, putEnvelopes, type Category, type Envelope } from '../api/ledger'
import { inviteMember, listMembers } from '../api/members'
import { getHousehold, putHousehold, type Household } from '../api/setup'
import { useSession } from '../app/session'
import { AmountInput, Button, Field, Icon, Input, minorToDecimal, Modal, parseAmount, setOnboardingDone, showToast, usePreferences } from '../design'
import { useI18n } from '../i18n'
import { isEmail, inviteLink } from '../pages/family/model'
import { ShareBody } from '../pages/family/Share'
import { GUIDE_OPEN } from './events'
import { BILL_PRESETS, buildSteps, firstOpen, parseBills, parseDay, progress, suggestedLimit, type BillRow, type GuideFacts, type GuideStep, type StepId } from './model'
import { laterThisSession, setGuideProgress } from './store'
import './guide.css'

interface Loaded {
  facts: GuideFacts
  household: Household | null
  categories: Category[]
  envelopes: Envelope[]
}

async function loadFacts(role: 'ADMIN' | 'MEMBER'): Promise<Loaded> {
  const admin = role === 'ADMIN'
  const period = tbilisiToday().slice(0, 7)
  const [household, rules, bills, env, members, cal, categories] = await Promise.all([
    admin ? getHousehold().catch(() => null) : Promise.resolve(null),
    listRules({ scope: 'all' }).catch(() => []),
    admin ? listBills({ scope: 'all', active: true }).catch(() => []) : Promise.resolve([]),
    admin ? getEnvelopes({ period, scope: 'household' }).catch(() => null) : Promise.resolve(null),
    admin ? listMembers().catch(() => []) : Promise.resolve([]),
    getCalendarStatus().catch(() => null),
    admin ? listCategories().catch(() => []) : Promise.resolve([]),
  ])
  return {
    household,
    categories,
    envelopes: env?.items ?? [],
    facts: {
      role,
      openingBalanceMinor: household?.opening_balance_minor ?? null,
      incomeRules: rules.length,
      bills: bills.length,
      budgetLimitMinor: (env?.items ?? []).reduce((a, e) => a + e.limit_minor, 0),
      people: members.length,
      calendarConnected: !!cal?.connected,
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
    const on = () => {
      void refresh().then((st) => st && setI(firstOpen(st)))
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
      return <SalaryStep done={done} register={register} />
    case 'bills':
      return <BillsStep register={register} />
    case 'budgets':
      return <BudgetsStep data={data} register={register} />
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

function SalaryStep({ done, register }: { done: boolean; register: Register }) {
  const { t } = useI18n()
  const g = t.onboarding.salary
  const [source, setSource] = useState(g.sourceDefault)
  const [amount, setAmount] = useState('')
  const [day, setDay] = useState('')
  const [err, setErr] = useState<{ amount?: string; day?: string }>({})
  const fail = useSaveError()
  const cur = 'GEL' as const
  useEffect(() => {
    register(async () => {
      if (!amount.trim() && !day.trim()) return true
      const minor = parseAmount(amount)
      const d = parseDay(day)
      const e = { amount: minor == null || minor <= 0 ? g.amountError : undefined, day: d == null ? g.dayError : undefined }
      setErr(e)
      if (e.amount || e.day) return false
      try {
        await createRule({ source: source.trim() || g.sourceDefault, amount_minor: minor!, currency: cur, cadence: 'monthly', anchor_day: d!, scope: 'household' })
        notifyLedgerChanged('guide')
        return true
      } catch (x) {
        fail(x)
        return false
      }
    })
    return () => register(null)
  }, [source, amount, day, cur, register, g, fail])
  return (
    <>
      <StepHead title={g.title} body={g.body} />
      {done && <p className="guide__ok"><Icon name="check" size={14} /> {t.onboarding.done}</p>}
      <div className="guide__grid guide__grid--salary">
        <Field label={g.source}>
          <Input value={source} onChange={(e) => setSource(e.target.value)} maxLength={120} />
        </Field>
        <Field label={g.amount} error={err.amount}>
          <AmountInput size="md" value={amount} onChange={setAmount} currency={cur} autoFocus />
        </Field>
        <Field label={g.day} error={err.day}>
          <Input inputMode="numeric" mono value={day} onChange={(e) => setDay(e.target.value.replace(/\D/g, '').slice(0, 2))} placeholder="25" />
        </Field>
      </div>
    </>
  )
}

function BillsStep({ register }: { register: Register }) {
  const { t } = useI18n()
  const g = t.onboarding.bills
  const [rows, setRows] = useState<BillRow[]>([{ name: '', amount: '', day: '' }, { name: '', amount: '', day: '' }])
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
  const addPreset = (name: string) =>
    setRows((rs) => {
      if (rs.some((r) => r.name === name)) return rs
      const empty = rs.findIndex((r) => !r.name.trim() && !r.amount.trim() && !r.day.trim())
      return empty >= 0 ? rs.map((r, j) => (j === empty ? { ...r, name } : r)) : [...rs, { name, amount: '', day: '' }]
    })
  useEffect(() => {
    register(async () => {
      const { bills, errors: e } = parseBills(rows)
      setErrors(e)
      if (Object.keys(e).length) return false
      try {
        for (const b of bills) await createBill({ ...b, scope: 'household' })
        if (bills.length) notifyLedgerChanged('guide')
        return true
      } catch (x) {
        fail(x)
        return false
      }
    })
    return () => register(null)
  }, [rows, register, fail])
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
          <div key={k} className="guide__grid guide__grid--bill">
            <Field label={k === 0 ? g.name : undefined} error={errors[k] === 'name' ? g.errors.name : undefined}>
              <Input value={r.name} onChange={(e) => set(k, { name: e.target.value })} aria-label={`${g.name} ${k + 1}`} maxLength={120} />
            </Field>
            <Field label={k === 0 ? g.amount : undefined} error={errors[k] === 'amount' ? g.errors.amount : undefined}>
              <AmountInput size="md" value={r.amount} onChange={(v) => set(k, { amount: v })} currency="GEL" aria-label={`${g.amount} ${k + 1}`} />
            </Field>
            <Field label={k === 0 ? g.day : undefined} error={errors[k] === 'day' ? g.errors.day : undefined}>
              <Input inputMode="numeric" mono value={r.day} onChange={(e) => set(k, { day: e.target.value.replace(/\D/g, '').slice(0, 2) })} aria-label={`${g.day} ${k + 1}`} placeholder="1" />
            </Field>
          </div>
        ))}
        {rows.length < 6 && (
          <Button size="sm" icon="plus" onClick={() => setRows((rs) => [...rs, { name: '', amount: '', day: '' }])} className="guide__more">
            {g.more}
          </Button>
        )}
      </div>
    </>
  )
}

function BudgetsStep({ data, register }: { data: Loaded; register: Register }) {
  const { t, locale } = useI18n()
  const g = t.onboarding.budgets
  const fail = useSaveError()
  const [vals, setVals] = useState<Record<string, string>>(() =>
    Object.fromEntries(
      data.categories.map((c) => {
        const e = data.envelopes.find((x) => x.category_id === c.id)
        return [c.id, minorToDecimal(e && e.limit_minor > 0 ? e.limit_minor : suggestedLimit(c.slug), locale)]
      }),
    ),
  )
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
  return (
    <>
      <StepHead title={g.title} body={g.body} />
      <div className="guide__budgets">
        {data.categories.map((c) => (
          <label key={c.id} className="guide__budget">
            <span className="guide__budget-name">
              <span className="guide__budget-dot" style={{ background: `var(--cat-${c.slug})` }} aria-hidden="true" />
              {locale === 'ka' ? c.name_ka : c.name_en}
            </span>
            <AmountInput size="md" value={vals[c.id] ?? ''} onChange={(v) => setVals((s) => ({ ...s, [c.id]: v }))} currency="GEL" />
          </label>
        ))}
      </div>
      <p className="guide__total">
        <span>{g.total}</span>
        <span className="num">{minorToDecimal(total, locale)} ₾</span>
      </p>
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
