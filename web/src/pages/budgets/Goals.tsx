// Savings goals (sinking funds): rings, quick +50 contribution with undo, create/edit, contributions.
import { useCallback, useEffect, useState } from 'react'
import { ApiError } from '../../api/client'
import { contribute, createGoal, listContributions, listGoals, updateGoal, type Contribution, type Goal } from '../../api/goals'
import { tbilisiToday } from '../../api/income'
import { GoalRing } from '../../charts'
import {
  AmountInput,
  Button,
  CATEGORY_PALETTE,
  CURRENCIES,
  currencySymbol,
  dayMonth,
  EmptyState,
  Field,
  formatMoney,
  Glass,
  Input,
  Modal,
  Money,
  minorToDecimal,
  monthShort,
  parseAmount,
  Segmented,
  showToast,
  Skeleton,
  StatusPill,
  Switch,
  type Currency,
} from '../../design'
import { useI18n } from '../../i18n'

const QUICK = 5000 // +50 in the goal's currency

export function GoalsCard() {
  const { t, locale } = useI18n()
  const b = t.budgets
  const [goals, setGoals] = useState<Goal[] | null>(null)
  const [failed, setFailed] = useState(false)
  const [archived, setArchived] = useState(false)
  const [editing, setEditing] = useState<Goal | 'new' | null>(null)
  const [bumped, setBumped] = useState<string | null>(null)

  const load = useCallback(() => {
    setFailed(false)
    listGoals({ include_archived: archived })
      .then(setGoals)
      .catch(() => setFailed(true))
  }, [archived])
  useEffect(load, [load])

  const replace = (g: Goal) => setGoals((xs) => (xs ?? []).map((x) => (x.id === g.id ? g : x)))

  const quickAdd = async (g: Goal) => {
    try {
      const r = await contribute(g.id, { amount_minor: QUICK, note: `+${minorToDecimal(QUICK, 'en')} ${g.currency}` })
      replace(r.goal)
      setBumped(g.id)
      window.setTimeout(() => setBumped(null), 500)
      showToast({
        message: b.contributed(formatMoney(QUICK, g.currency, locale), g.name),
        undo: async () => {
          const u = await contribute(g.id, { amount_minor: -QUICK, note: 'undo' })
          replace(u.goal)
        },
      })
    } catch {
      showToast({ message: t.common.error, tone: 'over' })
    }
  }

  return (
    <Glass as="section" pad="md" className="bd-goals in" style={{ ['--i' as string]: 5 }} aria-labelledby="bd-goals-title">
      <div className="bd-goals__head">
        <div>
          <h2 id="bd-goals-title" className="ui-card__title">
            {b.goals}
          </h2>
          <div className="bd-sub">{b.goalsSub}</div>
        </div>
        <div className="bd-goals__actions">
          <Switch checked={archived} onChange={setArchived} label={<span className="bd-sub">{b.showArchived}</span>} className="bd-goals__arch" />
          <Button size="sm" icon="plus" onClick={() => setEditing('new')}>
            {b.addGoal}
          </Button>
        </div>
      </div>
      {goals === null ? (
        failed ? (
          <EmptyState compact icon="alert" title={b.loadFailed} action={<Button size="sm" onClick={load}>{t.common.retry}</Button>} />
        ) : (
          <>
            <Skeleton height={64} radius={12} />
            <Skeleton height={64} radius={12} />
          </>
        )
      ) : goals.length === 0 ? (
        <EmptyState icon="target" title={b.noGoals} body={b.noGoalsBody} action={<Button size="sm" icon="plus" onClick={() => setEditing('new')}>{b.addGoal}</Button>} />
      ) : (
        <ul className="bd-goals__list">
          {goals.map((g) => (
            <li key={g.id} className="bd-goal" data-archived={g.archived || undefined}>
              <GoalRing saved_minor={g.saved_minor} target_minor={g.target_minor} currency={g.currency} color_slot={g.color_slot} size={52} stroke={5} title={g.name} />
              <div className="bd-goal__main">
                <button type="button" className="bd-goal__name" onClick={() => setEditing(g)}>
                  {g.name}
                </button>
                <div className="num bd-goal__amt">
                  <span className={bumped === g.id ? 'bump bd-goal__saved' : 'bd-goal__saved'}>{formatMoney(g.saved_minor, g.currency, locale)}</span> / {formatMoney(g.target_minor, g.currency, locale)}
                </div>
                <div className="bd-goal__line">
                  {g.status === 'done' ? (
                    <StatusPill status="done" label={b.goalStatus.done} withIcon />
                  ) : (
                    <>
                      <span>
                        {g.monthly_needed_minor !== null && g.target_date ? (
                          <>
                            <span className="num bd-goal__need">{formatMoney(g.monthly_needed_minor, g.currency, locale)}</span>
                            {' '}
                            {b.perMonth(`${monthShort(g.target_date, t.shell)} ${g.target_date.slice(0, 4)}`)}
                          </>
                        ) : (
                          b.noDate
                        )}
                      </span>
                      {g.target_date && <StatusPill status={g.status} label={b.goalStatus[g.status]} />}
                    </>
                  )}
                  {g.archived && <span className="ui-tag">{b.archived}</span>}
                </div>
              </div>
              {!g.archived && g.status !== 'done' && (
                <button type="button" className="bd-quick" onClick={() => void quickAdd(g)} aria-label={b.quickAdd(formatMoney(QUICK, g.currency, locale), g.name)}>
                  + <span className="num">50</span> <span className="latin">{currencySymbol(g.currency)}</span>
                </button>
              )}
            </li>
          ))}
        </ul>
      )}
      <GoalModal
        goal={editing}
        onClose={() => setEditing(null)}
        onSaved={(g, created) => {
          if (created) setGoals((xs) => [...(xs ?? []), g])
          else if (g.archived && !archived) setGoals((xs) => (xs ?? []).filter((x) => x.id !== g.id))
          else replace(g)
        }}
      />
    </Glass>
  )
}

function GoalModal({ goal, onClose, onSaved }: { goal: Goal | 'new' | null; onClose: () => void; onSaved: (g: Goal, created: boolean) => void }) {
  const { t, locale } = useI18n()
  const b = t.budgets
  const f = b.goalForm
  const isNew = goal === 'new'
  const g = goal && goal !== 'new' ? goal : null
  const [name, setName] = useState('')
  const [target, setTarget] = useState('')
  const [currency, setCurrency] = useState<Currency>('GEL')
  const [date, setDate] = useState('')
  const [slot, setSlot] = useState(1)
  const [errs, setErrs] = useState<Record<string, string>>({})
  const [busy, setBusy] = useState(false)
  const today = tbilisiToday()

  useEffect(() => {
    if (!goal) return
    setErrs({})
    if (goal === 'new') {
      setName('')
      setTarget('')
      setCurrency('GEL')
      setDate('')
      setSlot(1)
    } else {
      setName(goal.name)
      setTarget(minorToDecimal(goal.target_minor, locale))
      setCurrency(goal.currency)
      setDate(goal.target_date ?? '')
      setSlot(goal.color_slot)
    }
  }, [goal, locale])

  const save = async () => {
    const e: Record<string, string> = {}
    const amt = parseAmount(target)
    if (!name.trim()) e.name = f.required
    if (amt === null || amt <= 0) e.target = f.required
    if (date && date < today && (!g || date !== g.target_date)) e.date = f.pastDate
    setErrs(e)
    if (Object.keys(e).length) return
    setBusy(true)
    try {
      if (isNew) {
        const created = await createGoal({ name: name.trim(), target_minor: amt!, currency, color_slot: slot, ...(date ? { target_date: date } : {}) })
        onSaved(created, true)
        showToast({ message: f.created })
      } else if (g) {
        const saved = await updateGoal(g.id, { name: name.trim(), target_minor: amt!, color_slot: slot, target_date: date || null })
        onSaved(saved, false)
        showToast({ message: f.saved })
      }
      onClose()
    } catch (err) {
      if (err instanceof ApiError && err.fields) {
        setErrs({
          ...(err.fields.name ? { name: err.fields.name } : {}),
          ...(err.fields.target_minor ? { target: err.fields.target_minor } : {}),
          ...(err.fields.target_date ? { date: f.pastDate } : {}),
        })
      } else showToast({ message: t.common.error, tone: 'over' })
    } finally {
      setBusy(false)
    }
  }

  const toggleArchive = async () => {
    if (!g) return
    setBusy(true)
    try {
      const saved = await updateGoal(g.id, { archived: !g.archived })
      onSaved(saved, false)
      if (saved.archived) showToast({ message: f.archivedToast })
      onClose()
    } catch {
      showToast({ message: t.common.error, tone: 'over' })
    } finally {
      setBusy(false)
    }
  }

  return (
    <Modal
      open={!!goal}
      onClose={onClose}
      title={isNew ? f.newTitle : f.editTitle}
      size={isNew ? 'md' : 'lg'}
      footer={
        <>
          {g && (
            <Button variant="subtle" onClick={toggleArchive} disabled={busy} className="bd-modal__left">
              {g.archived ? f.unarchive : f.archive}
            </Button>
          )}
          <Button onClick={onClose}>{t.common.cancel}</Button>
          <Button variant="primary" onClick={save} loading={busy}>
            {isNew ? f.create : f.save}
          </Button>
        </>
      }
    >
      <form
        className="bd-form"
        onSubmit={(e) => {
          e.preventDefault()
          void save()
        }}
      >
        <Field label={f.name} error={errs.name}>
          <Input data-autofocus value={name} maxLength={80} placeholder={f.namePh} onChange={(e) => setName(e.target.value)} />
        </Field>
        <div className="bd-form__row">
          <Field label={f.target} error={errs.target} className="bd-form__grow">
            <AmountInput size="md" value={target} onChange={setTarget} currency={currency} />
          </Field>
          <div className="ui-field">
            <span className="ui-field__label">{f.currency}</span>
            <Segmented<Currency>
              label={f.currency}
              variant="inset"
              value={currency}
              onChange={(c) => isNew && setCurrency(c)}
              itemClassName="num"
              options={CURRENCIES.map((c) => ({ value: c, label: c, disabled: !isNew && c !== currency }))}
            />
            {!isNew && <span className="ui-field__hint">{f.currencyLocked}</span>}
          </div>
        </div>
        <Field label={f.date} aside={f.optional} error={errs.date}>
          <Input type="date" value={date} min={today} onChange={(e) => setDate(e.target.value)} />
        </Field>
        <div className="ui-field">
          <span className="ui-field__label" id="bd-slot-l">
            {f.color}
          </span>
          <div className="bd-slots" role="group" aria-labelledby="bd-slot-l">
            {CATEGORY_PALETTE.map((c) => (
              <button key={c.slot} type="button" className="bd-slot" aria-pressed={slot === c.slot} aria-label={f.colorN(c.slot)} style={{ background: c.color }} onClick={() => setSlot(c.slot)} />
            ))}
          </div>
        </div>
        <button type="submit" hidden aria-hidden="true" tabIndex={-1} />
      </form>
      {g && <Contributions goal={g} onGoal={(x) => onSaved(x, false)} />}
    </Modal>
  )
}

function Contributions({ goal, onGoal }: { goal: Goal; onGoal: (g: Goal) => void }) {
  const { t, locale } = useI18n()
  const c = t.budgets.contrib
  const [items, setItems] = useState<Contribution[] | null>(null)
  const [amount, setAmount] = useState('')
  const [note, setNote] = useState('')
  const [err, setErr] = useState<string | null>(null)
  const [busy, setBusy] = useState<'in' | 'out' | null>(null)
  const [fresh, setFresh] = useState<string | null>(null)

  useEffect(() => {
    listContributions(goal.id)
      .then(setItems)
      .catch(() => setItems([]))
  }, [goal.id])

  const run = async (sign: 1 | -1) => {
    const v = parseAmount(amount)
    if (v === null || v <= 0) {
      setErr(t.budgets.goalForm.required)
      return
    }
    setErr(null)
    setBusy(sign > 0 ? 'in' : 'out')
    try {
      const r = await contribute(goal.id, { amount_minor: sign * v, note: note.trim() || undefined })
      onGoal(r.goal)
      setItems((xs) => [r.contribution, ...(xs ?? [])])
      setFresh(r.contribution.id)
      setAmount('')
      setNote('')
      showToast({ message: sign > 0 ? t.budgets.contributed(formatMoney(v, goal.currency, locale), goal.name) : c.withdrawn(formatMoney(v, goal.currency, locale)) })
    } catch (e) {
      setErr(e instanceof ApiError && e.status === 422 ? c.tooMuch : e instanceof ApiError && e.status === 409 ? c.archivedNote : t.common.error)
    } finally {
      setBusy(null)
    }
  }

  return (
    <section className="bd-contrib" aria-labelledby="bd-contrib-title">
      <div className="bd-contrib__head">
        <h3 id="bd-contrib-title" className="ui-card__title">
          {c.title}
        </h3>
        <GoalRing saved_minor={goal.saved_minor} target_minor={goal.target_minor} currency={goal.currency} color_slot={goal.color_slot} size={40} stroke={4} title={goal.name} />
      </div>
      {goal.archived ? (
        <p className="bd-sub">{c.archivedNote}</p>
      ) : (
        <div className="bd-form__row bd-contrib__form">
          <Field label={c.amount} error={err ?? undefined} className="bd-contrib__amt">
            <AmountInput size="md" value={amount} onChange={setAmount} currency={goal.currency} />
          </Field>
          <Field label={c.note} className="bd-form__grow">
            <Input value={note} maxLength={500} onChange={(e) => setNote(e.target.value)} />
          </Field>
          <div className="bd-contrib__btns">
            <Button icon="minus" onClick={() => void run(-1)} loading={busy === 'out'} disabled={!!busy}>
              {c.withdraw}
            </Button>
            <Button variant="primary" icon="plus" onClick={() => void run(1)} loading={busy === 'in'} disabled={!!busy}>
              {c.deposit}
            </Button>
          </div>
        </div>
      )}
      <div className="bd-contrib__list" aria-label={c.history}>
        {items === null ? (
          <Skeleton height={36} />
        ) : items.length === 0 ? (
          <p className="bd-sub">{c.empty}</p>
        ) : (
          <ul>
            {items.slice(0, 8).map((x) => (
              <li key={x.id} className={fresh === x.id ? 'row-in' : undefined}>
                <span className="dim">{dayMonth(x.created_at, t.shell)}</span>
                <span className="bd-contrib__note">{x.note}</span>
                <Money minor={x.amount_minor} currency={x.currency} signed tone={x.amount_minor < 0 ? 'over' : 'good'} />
              </li>
            ))}
          </ul>
        )}
      </div>
    </section>
  )
}
