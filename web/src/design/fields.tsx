import { cloneElement, isValidElement, useId, type InputHTMLAttributes, type ReactElement, type ReactNode, type Ref, type SelectHTMLAttributes, type TextareaHTMLAttributes } from 'react'
import { Icon } from './icons'
import { currencySymbol, type Currency } from './money'

const cx = (...c: (string | false | null | undefined)[]) => c.filter(Boolean).join(' ')

// ── Field ────────────────────────────────────────────────────────────────
export interface FieldProps {
  label: ReactNode
  /** Right-aligned text next to the label (e.g. "optional", a counter). */
  aside?: ReactNode
  hint?: ReactNode
  /** Error text: marks the control aria-invalid and links it via aria-describedby. */
  error?: ReactNode
  /** A single control (Input/Select/Textarea/AmountInput); it receives id + aria props. */
  children: ReactElement<{ id?: string; 'aria-invalid'?: boolean; 'aria-describedby'?: string }>
  className?: string
}

/** Label + control + hint/error, wired for accessibility. */
export function Field({ label, aside, hint, error, children, className }: FieldProps) {
  const auto = useId()
  const id = (isValidElement(children) && children.props.id) || auto
  const hintId = hint ? id + '-hint' : undefined
  const errId = error ? id + '-err' : undefined
  const describedBy = [errId, hintId].filter(Boolean).join(' ') || undefined
  const control = cloneElement(children, { id, 'aria-invalid': error ? true : undefined, 'aria-describedby': describedBy })
  return (
    <div className={cx('ui-field', className)}>
      <label htmlFor={id} className="ui-field__label">
        <span>{label}</span>
        {aside && <span className="dim">{aside}</span>}
      </label>
      {control}
      {error && (
        <span id={errId} className="ui-field__error">
          <Icon name="alert" size={13} strokeWidth={2} />
          {error}
        </span>
      )}
      {hint && !error && (
        <span id={hintId} className="ui-field__hint">
          {hint}
        </span>
      )}
    </div>
  )
}

// ── Input / Select / Textarea ────────────────────────────────────────────
export interface InputProps extends Omit<InputHTMLAttributes<HTMLInputElement>, 'size'> {
  size?: 'sm' | 'md'
  /** JetBrains Mono tabular figures. */
  mono?: boolean
  ref?: Ref<HTMLInputElement>
}

export function Input({ size = 'md', mono, className, ...rest }: InputProps) {
  return <input className={cx('ui-input', size === 'sm' && 'ui-input--sm', mono && 'ui-input--mono', className)} {...rest} />
}

export interface SelectOption {
  value: string
  label: string
  disabled?: boolean
}

export interface SelectProps extends Omit<SelectHTMLAttributes<HTMLSelectElement>, 'size'> {
  size?: 'sm' | 'md'
  /** Options shorthand; or pass <option> children. */
  options?: readonly SelectOption[]
  ref?: Ref<HTMLSelectElement>
}

export function Select({ size = 'md', options, className, children, ...rest }: SelectProps) {
  return (
    <select className={cx('ui-select', size === 'sm' && 'ui-select--sm', className)} {...rest}>
      {options?.map((o) => (
        <option key={o.value} value={o.value} disabled={o.disabled}>
          {o.label}
        </option>
      ))}
      {children}
    </select>
  )
}

export interface TextareaProps extends TextareaHTMLAttributes<HTMLTextAreaElement> {
  ref?: Ref<HTMLTextAreaElement>
}

export function Textarea({ className, ...rest }: TextareaProps) {
  return <textarea className={cx('ui-textarea', className)} {...rest} />
}

// ── AmountInput ──────────────────────────────────────────────────────────
export interface AmountInputProps extends Omit<InputHTMLAttributes<HTMLInputElement>, 'size' | 'value' | 'onChange' | 'type'> {
  /** Raw text as typed ("12,50"); convert with parseAmount() on submit. */
  value: string
  onChange: (value: string) => void
  currency: Currency
  /** lg = 60px/34px figure (Add Entry), md = 44px/20px (forms). */
  size?: 'md' | 'lg'
  ref?: Ref<HTMLInputElement>
}

/** Decimal amount input with the currency symbol; only digits, spaces, "." and "," can be typed. */
export function AmountInput({ value, onChange, currency, size = 'lg', className, placeholder, ...rest }: AmountInputProps) {
  return (
    <div className={cx('ui-amount', size === 'md' && 'ui-amount--md', className)} data-invalid={rest['aria-invalid'] ? 'true' : undefined}>
      <input
        type="text"
        inputMode="decimal"
        autoComplete="off"
        placeholder={placeholder ?? '0.00'}
        value={value}
        onChange={(e) => onChange(e.target.value.replace(/[^0-9.,\s]/g, ''))}
        {...rest}
      />
      <span className="ui-amount__sym" aria-hidden="true">
        {currencySymbol(currency)}
      </span>
    </div>
  )
}

// ── Switch ───────────────────────────────────────────────────────────────
export interface SwitchProps {
  checked: boolean
  onChange: (checked: boolean) => void
  /** Visible label (row layout: label left, track right). Omit with `ariaLabel` for a bare switch. */
  label?: ReactNode
  ariaLabel?: string
  description?: ReactNode
  disabled?: boolean
  className?: string
  id?: string
}

export function Switch({ checked, onChange, label, ariaLabel, description, disabled, className, id }: SwitchProps) {
  return (
    <button
      id={id}
      type="button"
      role="switch"
      aria-checked={checked}
      aria-label={ariaLabel}
      disabled={disabled}
      className={cx('ui-switch', !label && 'ui-switch--bare', className)}
      onClick={() => onChange(!checked)}
    >
      {label && (
        <span style={{ display: 'flex', flexDirection: 'column' }}>
          <span>{label}</span>
          {description && <span className="dim" style={{ fontSize: 12 }}>{description}</span>}
        </span>
      )}
      <span className="ui-switch__track" aria-hidden="true">
        <span className="ui-switch__knob" />
      </span>
    </button>
  )
}
