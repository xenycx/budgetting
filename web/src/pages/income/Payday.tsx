// Payday card (Income.dc.html): the oldest unconfirmed payday due so far with one-click confirm,
// "different amount", "not received", inline undo + toast undo; Safe-to-Spend counter beside it.
import { useEffect, useRef, useState } from 'react'
import { ApiError } from '../../api/client'
import { confirmOccurrence, skipOccurrence, tbilisiToday, unconfirmOccurrence, type Occurrence } from '../../api/income'
import { notifyLedgerChanged } from '../../api/agent'
import { AmountInput, Button, dayMonth, Field, formatMoney, Glass, Icon, Input, minorToDecimal, Modal, Money, parseAmount, showToast, Textarea, useAnimatedNumber, type Currency } from '../../design'
import { useI18n } from '../../i18n'

interface Done {
  occ: Occurrence
  kind: 'confirmed' | 'skipped'
  amount: number
}

export interface PaydayCardProps {
  due: Occurrence[]
  next: Occurrence | null
  hasRules: boolean
  safe: { minor: number; currency: Currency } | null
  onChanged: () => void
}

export function PaydayCard({ due, next, hasRules, safe, onChanged }: PaydayCardProps) {
  const { t, locale } = useI18n()
  const s = t.income
  const [done, setDone] = useState<Done | null>(null)
  const [busy, setBusy] = useState<'confirm' | 'skip' | 'undo' | null>(null)
  const [modal, setModal] = useState(false)
  const today = tbilisiToday()
  const occ = due[0] ?? null

  // Safe-to-Spend counter: animates from the last value on every change (1.1 s ease-out-quart).
  const first = useRef<number | null>(null)
  if (safe && first.current === null) first.current = safe.minor
  const shown = useAnimatedNumber(safe?.minor ?? 0, { from: first.current ?? 0 })
  const [up, setUp] = useState(false)
  const prev = useRef<number | null>(null)
  useEffect(() => {
    if (!safe) return
    if (prev.current !== null && safe.minor > prev.current) setUp(true)
    if (prev.current !== null && safe.minor < prev.current) setUp(false)
    prev.current = safe.minor
  }, [safe])

  // With more paydays waiting, move on to the next one once the undo window has passed.
  useEffect(() => {
    if (!done || due.length === 0) return
    const id = window.setTimeout(() => setDone(null), 6000)
    return () => window.clearTimeout(id)
  }, [done, due.length])

  const fail = (e: unknown) => {
    if (e instanceof ApiError && e.status === 409 && e.code === 'conflict') showToast({ message: s.alreadyConfirmed, tone: 'warn' })
    else if (e instanceof ApiError && e.code === 'upstream') showToast({ message: s.fxFailed, tone: 'over' })
    else showToast({ message: s.failed, tone: 'over' })
    onChanged()
  }

  const undo = async (o: Occurrence) => {
    await unconfirmOccurrence(o.id)
    setDone(null)
    notifyLedgerChanged('income')
    onChanged()
  }

  const confirm = async (o: Occurrence, body?: { amount_minor?: number; occurred_at?: string; note?: string }) => {
    setBusy('confirm')
    try {
      const r = await confirmOccurrence(o.id, body ?? {})
      const amount = r.transaction?.amount_minor ?? r.occurrence.amount_minor
      setDone({ occ: r.occurrence, kind: 'confirmed', amount })
      setModal(false)
      showToast({ message: s.confirmedToast(formatMoney(amount, o.currency, locale)), undo: () => undo(r.occurrence) })
      notifyLedgerChanged('income')
      onChanged()
    } catch (e) {
      fail(e)
    } finally {
      setBusy(null)
    }
  }

  const skip = async (o: Occurrence) => {
    setBusy('skip')
    try {
      const r = await skipOccurrence(o.id)
      setDone({ occ: r.occurrence, kind: 'skipped', amount: o.amount_minor })
      showToast({ message: s.skippedToast, tone: 'info', undo: () => undo(r.occurrence) })
      onChanged()
    } catch (e) {
      fail(e)
    } finally {
      setBusy(null)
    }
  }

  const inlineUndo = async () => {
    if (!done) return
    setBusy('undo')
    try {
      await undo(done.occ)
    } catch {
      showToast({ message: t.shell.toast.undoFailed, tone: 'over' })
    } finally {
      setBusy(null)
    }
  }

  const amountText = (o: Occurrence, minor = o.amount_minor) => formatMoney(minor, o.currency, locale)
  let title: string
  let body: string
  if (done) {
    title = done.kind === 'confirmed' ? s.payDone(done.occ.source) : s.paySkipped(done.occ.source)
    body = done.kind === 'confirmed' ? s.payDoneBody(amountText(done.occ, done.amount)) : due.length ? s.morePaydays(due.length) : s.nextPaydayBody
  } else if (occ) {
    title = s.payTitle(occ.source)
    body = occ.due_date === today ? s.payBodyToday(amountText(occ)) : s.payBodyLate(amountText(occ), dayMonth(occ.due_date, t.shell))
    if (due.length > 1) body += ' ' + s.morePaydays(due.length - 1) + '.'
  } else if (next) {
    title = s.nextPayday(next.source, dayMonth(next.due_date, t.shell))
    body = s.nextPaydayBody
  } else {
    title = hasRules ? s.noUpcoming : s.noRulesTitle
    body = hasRules ? s.nextPaydayBody : s.noRulesBody
  }

  const good = done?.kind === 'confirmed'
  return (
    <Glass as="section" className={['inc-pay', 'in', good && 'glow-card inc-pay--done'].filter(Boolean).join(' ')} style={{ ['--i' as string]: 1 }} aria-labelledby="inc-pay-title" aria-live="polite">
      <span className="inc-pay__icon" aria-hidden="true">
        <Icon name={good ? 'check' : 'income'} size={20} color="var(--good)" strokeWidth={1.8} />
      </span>
      <div className="inc-pay__text">
        <h2 id="inc-pay-title" className="inc-pay__title">
          {title}
        </h2>
        <p className="inc-pay__body">{body}</p>
      </div>
      <div className="inc-pay__s2s">
        <div className="inc-pay__s2s-l">{s.s2s}</div>
        {safe ? <Money minor={shown} currency={safe.currency} size="md" tone={up ? 'good' : shown < 0 ? 'over' : undefined} /> : <span className="dim">—</span>}
      </div>
      <div className="inc-pay__actions">
        {done ? (
          <Button size="lg" icon="undo" onClick={inlineUndo} loading={busy === 'undo'}>
            {s.undo}
          </Button>
        ) : occ ? (
          <>
            <Button size="lg" variant="subtle" onClick={() => void skip(occ)} disabled={!!busy} loading={busy === 'skip'}>
              {s.skip}
            </Button>
            <Button size="lg" variant="ghost" onClick={() => setModal(true)} disabled={!!busy}>
              {s.otherAmount}
            </Button>
            <Button size="lg" variant="primary" onClick={() => void confirm(occ)} loading={busy === 'confirm'} disabled={!!busy}>
              {s.received}
            </Button>
          </>
        ) : null}
      </div>
      {occ && <ConfirmModal open={modal} occ={occ} busy={busy === 'confirm'} onClose={() => setModal(false)} onConfirm={(b) => void confirm(occ, b)} />}
    </Glass>
  )
}

function ConfirmModal({ open, occ, busy, onClose, onConfirm }: { open: boolean; occ: Occurrence; busy: boolean; onClose: () => void; onConfirm: (b: { amount_minor: number; occurred_at: string; note?: string }) => void }) {
  const { t, locale } = useI18n()
  const s = t.income
  const today = tbilisiToday()
  const [amount, setAmount] = useState('')
  const [date, setDate] = useState(today)
  const [note, setNote] = useState('')
  const [err, setErr] = useState<string | null>(null)
  useEffect(() => {
    if (!open) return
    setAmount(minorToDecimal(occ.amount_minor, locale))
    setDate(occ.due_date <= today ? occ.due_date : today)
    setNote('')
    setErr(null)
  }, [open, occ, locale, today])
  const submit = () => {
    const v = parseAmount(amount)
    if (v === null || v <= 0) return setErr(s.ruleForm.invalidAmount)
    onConfirm({ amount_minor: v, occurred_at: date, note: note.trim() || undefined })
  }
  return (
    <Modal
      open={open}
      onClose={onClose}
      title={s.confirmTitle}
      description={s.payTitle(occ.source)}
      footer={
        <>
          <Button onClick={onClose}>{t.common.cancel}</Button>
          <Button variant="primary" onClick={submit} loading={busy}>
            {s.received}
          </Button>
        </>
      }
    >
      <form
        className="inc-form"
        onSubmit={(e) => {
          e.preventDefault()
          submit()
        }}
      >
        <Field label={s.confirmAmount} error={err ?? undefined}>
          <AmountInput data-autofocus value={amount} onChange={setAmount} currency={occ.currency} />
        </Field>
        <Field label={s.confirmDate}>
          <Input type="date" value={date} max={today} onChange={(e) => setDate(e.target.value)} />
        </Field>
        <Field label={s.confirmNote}>
          <Textarea rows={2} maxLength={1000} placeholder={s.confirmNotePh} value={note} onChange={(e) => setNote(e.target.value)} />
        </Field>
        <button type="submit" hidden aria-hidden="true" tabIndex={-1} />
      </form>
    </Modal>
  )
}
