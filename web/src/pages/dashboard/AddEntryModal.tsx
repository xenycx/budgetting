import { useEffect, useRef, useState, type FormEvent } from 'react'
import { ApiError } from '../../api/client'
import { createTransaction, deleteTransaction, updateTransaction, type Currency, type Scope, type Transaction, type TransactionInput, type TxKind } from '../../api/ledger'
import { AmountInput, Button, CURRENCIES, Field, Icon, Input, Modal, Segmented, categoryColor, currencySymbol, minorToDecimal } from '../../design'
import { useI18n } from '../../i18n'
import { buildEntry, mapApiErrors, type EntryErrors, type EntryForm } from './model'

/** What the form needs from a category (dashboard budget rows and /api/categories both fit). */
export interface EntryCategory {
  slug: string
  color_slot: number
  name_ka: string
  name_en: string
}

export interface AddEntryModalProps {
  open: boolean
  onClose: () => void
  /** Called with the created transaction (show the undo toast, refresh). */
  onSaved: (tx: Transaction) => void
  categories: EntryCategory[]
  defaultCurrency: Currency
  defaultScope: Scope
  today: string
  /** Edit this entry instead of adding one (the form starts from its values; Delete is offered). */
  editing?: Transaction | null
  /** Called after the edited entry was deleted (show an undo toast). */
  onDeleted?: (tx: Transaction) => void
}

/** The entry's calendar date (occurred_at carries the Tbilisi offset). */
const dateOf = (iso: string) => iso.slice(0, 10)

/** 2-click entry: open → type the amount (category preselected) → Save / Enter. */
export function AddEntryModal({ open, onClose, onSaved, categories, defaultCurrency, defaultScope, today, editing, onDeleted }: AddEntryModalProps) {
  const { t, locale } = useI18n()
  const m = t.dashboard.modal
  const amountRef = useRef<HTMLInputElement>(null)
  const blank = (): EntryForm => ({
    kind: 'expense',
    amount: '',
    currency: defaultCurrency,
    category: categories[0]?.slug ?? '',
    merchant: '',
    note: '',
    date: today,
    scope: defaultScope,
  })
  const [form, setForm] = useState<EntryForm>(blank)
  const [errors, setErrors] = useState<EntryErrors>({})
  const [touched, setTouched] = useState(false)
  const [saving, setSaving] = useState(false)
  const [deleting, setDeleting] = useState(false)

  // Fresh form every time the modal opens (keeps the last category for speed); an edit starts from the entry.
  useEffect(() => {
    if (!open) return
    if (editing)
      setForm({
        kind: editing.kind,
        amount: minorToDecimal(editing.amount_minor, locale),
        currency: editing.currency,
        category: editing.category?.slug ?? '',
        merchant: editing.merchant,
        note: editing.note,
        date: dateOf(editing.occurred_at),
        scope: editing.scope,
      })
    else setForm((f) => ({ ...blank(), category: f.category && categories.some((c) => c.slug === f.category) ? f.category : blank().category }))
    setErrors({})
    setTouched(false)
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [open])

  const set = <K extends keyof EntryForm>(k: K, v: EntryForm[K]) => {
    setForm((f) => ({ ...f, [k]: v }))
    if (touched) setErrors((e) => ({ ...e, [k === 'amount' ? 'amount' : k]: undefined, form: undefined }))
  }

  const preview = buildEntry(form, t)
  const canSave = !!preview.body && !saving

  const submit = async (e?: FormEvent) => {
    e?.preventDefault()
    setTouched(true)
    const { body, errors: errs } = buildEntry(form, t)
    if (!body) {
      setErrors(errs)
      if (errs.amount) amountRef.current?.focus()
      return
    }
    setSaving(true)
    try {
      let tx: Transaction
      if (editing) {
        // Send every field so a cleared merchant/note is cleared; keep the time unless the date changed.
        const patch: Partial<TransactionInput> = { ...body, merchant: form.merchant.trim(), note: form.note.trim() }
        delete patch.kind
        if (form.date === dateOf(editing.occurred_at)) delete patch.occurred_at
        tx = await updateTransaction(editing.id, patch)
      } else tx = await createTransaction(body)
      onSaved(tx)
      onClose()
    } catch (err) {
      setErrors(err instanceof ApiError ? mapApiErrors(err.status === 422 ? err.fields : undefined, err.message || t.common.error) : { form: t.common.error })
    } finally {
      setSaving(false)
    }
  }

  const name = (c: EntryCategory) => (locale === 'ka' ? c.name_ka : c.name_en)

  const remove = async () => {
    if (!editing) return
    setDeleting(true)
    try {
      await deleteTransaction(editing.id)
      onDeleted?.(editing)
      onClose()
    } catch (err) {
      setErrors({ form: err instanceof ApiError && err.message ? err.message : t.common.error })
    } finally {
      setDeleting(false)
    }
  }

  return (
    <Modal open={open} onClose={onClose} title={editing ? m.editTitle : m.title} initialFocus={amountRef} className="dash-entry">
      <form className="dash-form" onSubmit={submit} noValidate>
        {!editing && (
        <Segmented<TxKind>
          label={m.type}
          variant="subtle"
          size="lg"
          block
          value={form.kind}
          onChange={(k) => set('kind', k)}
          options={[
            { value: 'expense', label: m.expense },
            { value: 'income', label: m.income },
          ]}
        />
        )}

        <div className="ui-field">
          <div className="ui-field__label" style={{ alignItems: 'center' }}>
            <label htmlFor="entry-amount">{m.amount}</label>
            <Segmented<Currency>
              label={m.currency}
              variant="inset"
              size="sm"
              value={form.currency}
              onChange={(c) => set('currency', c)}
              itemClassName="num"
              options={CURRENCIES.map((c) => ({ value: c, label: `${currencySymbol(c)} ${c}` }))}
            />
          </div>
          <AmountInput
            id="entry-amount"
            ref={amountRef}
            value={form.amount}
            onChange={(v) => set('amount', v)}
            currency={form.currency}
            placeholder={locale === 'ka' ? '0,00' : '0.00'}
            aria-invalid={errors.amount ? true : undefined}
            aria-describedby={errors.amount ? 'entry-amount-err' : form.currency !== 'GEL' ? 'entry-amount-hint' : undefined}
          />
          {errors.amount ? (
            <span id="entry-amount-err" className="ui-field__error">
              <Icon name="alert" size={13} strokeWidth={2} />
              {errors.amount}
            </span>
          ) : (
            form.currency !== 'GEL' && (
              <span id="entry-amount-hint" className="ui-field__hint">
                {m.fxNote}
              </span>
            )
          )}
        </div>

        {form.kind === 'expense' && (
          <div className="ui-field">
            <span id="entry-cat-label">{m.category}</span>
            <div className="dash-chips" role="radiogroup" aria-labelledby="entry-cat-label">
              {categories.map((c) => (
                <button
                  key={c.slug}
                  type="button"
                  role="radio"
                  aria-checked={form.category === c.slug}
                  className="ui-chip"
                  onClick={() => set('category', c.slug)}
                >
                  <span className="ui-chip__dot" style={{ background: categoryColor(c.color_slot) }} />
                  {name(c)}
                </button>
              ))}
            </div>
            {errors.category && (
              <span className="ui-field__error">
                <Icon name="alert" size={13} strokeWidth={2} />
                {errors.category}
              </span>
            )}
          </div>
        )}

        <div className="dash-form__row">
          <Field label={m.merchant} aside={m.optional} error={errors.merchant} className="dash-form__grow">
            <Input value={form.merchant} maxLength={200} placeholder={form.kind === 'expense' ? m.merchantPh : m.sourcePh} onChange={(e) => set('merchant', e.target.value)} />
          </Field>
          <Field label={m.date} error={errors.date} className="dash-form__date">
            <Input type="date" value={form.date} onChange={(e) => set('date', e.target.value)} />
          </Field>
        </div>

        <div className="dash-form__row">
          <Field label={m.note} aside={m.optional} error={errors.note} className="dash-form__grow">
            <Input value={form.note} maxLength={2000} onChange={(e) => set('note', e.target.value)} />
          </Field>
          <div className="ui-field dash-form__date">
            <span>{m.scope}</span>
            <Segmented<Scope>
              label={m.scope}
              variant="inset"
              block
              value={form.scope}
              onChange={(s) => set('scope', s)}
              options={[
                { value: 'household', label: t.dashboard.ws.household },
                { value: 'personal', label: t.dashboard.ws.personal },
              ]}
            />
          </div>
        </div>

        {errors.form && (
          <p className="ui-field__error" role="alert" style={{ margin: 0 }}>
            <Icon name="alert" size={13} strokeWidth={2} />
            {errors.form}
          </p>
        )}

        <div className="ui-modal__foot">
          {editing && (
            <Button size="lg" variant="danger" icon="trash" onClick={() => void remove()} loading={deleting} className="dash-form__del">
              {m.delete}
            </Button>
          )}
          <Button size="lg" onClick={onClose}>
            {t.common.cancel}
          </Button>
          <Button size="lg" variant="primary" type="submit" loading={saving} aria-disabled={!canSave} style={{ opacity: canSave || saving ? 1 : 0.4 }}>
            {m.save}
          </Button>
        </div>
      </form>
    </Modal>
  )
}
