import type { ButtonHTMLAttributes, CSSProperties, ElementType, HTMLAttributes, KeyboardEvent, ReactNode, Ref } from 'react'
import { useI18n } from '../i18n'
import { Icon, type IconName } from './icons'
import { categoryColor, categoryDefaultIcon, INCOME_COLOR, statusTone, tint, type Tone } from './palette'

const cx = (...c: (string | false | null | undefined)[]) => c.filter(Boolean).join(' ')

// ── Glass ────────────────────────────────────────────────────────────────
export interface GlassProps extends HTMLAttributes<HTMLElement> {
  /** Element to render (default "div"; use "section" for cards). */
  as?: ElementType
  /** Padding preset: none | sm 16/18 | md 22/24 | list 18/10/8 (row lists). */
  pad?: 'none' | 'sm' | 'md' | 'list'
  /** Adds the accent glow gradient (Safe-to-Spend hero). */
  glow?: boolean
  /** Card entrance animation (fade-up .7s); `index` sets the .06s stagger. */
  animateIn?: boolean
  index?: number
  ref?: Ref<HTMLElement>
}

export function Glass({ as: As = 'div', pad = 'none', glow, animateIn, index = 0, className, style, children, ...rest }: GlassProps) {
  return (
    <As
      className={cx('glass', pad !== 'none' && 'ui-card', pad !== 'none' && `ui-card--pad-${pad}`, glow && 'glow-card', animateIn && 'in', className)}
      style={animateIn ? ({ '--i': index, ...style } as CSSProperties) : style}
      {...rest}
    >
      {children}
    </As>
  )
}

// ── Button ───────────────────────────────────────────────────────────────
export interface ButtonProps extends ButtonHTMLAttributes<HTMLButtonElement> {
  variant?: 'primary' | 'ghost' | 'subtle' | 'glass' | 'danger'
  size?: 'sm' | 'md' | 'lg'
  /** Leading icon. */
  icon?: IconName | (string & {})
  /** Trailing icon. */
  iconEnd?: IconName | (string & {})
  /** Shows a spinner and disables the button. */
  loading?: boolean
  block?: boolean
  ref?: Ref<HTMLButtonElement>
}

export function Button({ variant = 'ghost', size = 'md', icon, iconEnd, loading, block, className, children, disabled, type = 'button', ...rest }: ButtonProps) {
  const iconSize = size === 'lg' ? 16 : 14
  return (
    <button
      type={type}
      className={cx('ui-btn', `ui-btn--${variant}`, size !== 'md' && `ui-btn--${size}`, block && 'ui-btn--block', className)}
      disabled={disabled || loading}
      aria-busy={loading || undefined}
      {...rest}
    >
      {loading ? <Spinner /> : icon ? <Icon name={icon} size={iconSize} strokeWidth={variant === 'primary' ? 2.4 : 1.8} /> : null}
      {children}
      {iconEnd && <Icon name={iconEnd} size={iconSize} />}
    </button>
  )
}

// ── IconButton ───────────────────────────────────────────────────────────
export interface IconButtonProps extends Omit<ButtonHTMLAttributes<HTMLButtonElement>, 'children'> {
  icon: IconName | (string & {})
  /** Required accessible name (also the tooltip). */
  label: string
  size?: 'sm' | 'md' | 'lg'
  variant?: 'subtle' | 'primary' | 'ghost'
  iconSize?: number
  ref?: Ref<HTMLButtonElement>
}

export function IconButton({ icon, label, size = 'md', variant = 'subtle', iconSize, className, type = 'button', title, ...rest }: IconButtonProps) {
  return (
    <button
      type={type}
      aria-label={label}
      title={title ?? label}
      className={cx('ui-iconbtn', size !== 'md' && `ui-iconbtn--${size}`, variant !== 'subtle' && `ui-iconbtn--${variant}`, className)}
      {...rest}
    >
      <Icon name={icon} size={iconSize ?? (size === 'lg' ? 17 : 16)} strokeWidth={variant === 'primary' ? 2.2 : 2} />
    </button>
  )
}

// ── Kbd ──────────────────────────────────────────────────────────────────
export function Kbd({ children, className }: { children: ReactNode; className?: string }) {
  return <kbd className={cx('ui-kbd', className)}>{children}</kbd>
}

/** "⌘K" on Apple platforms, "Ctrl K" elsewhere. */
export function modKeyLabel(key: string): string {
  const apple = typeof navigator !== 'undefined' && /Mac|iPhone|iPad|iPod/i.test(navigator.platform || navigator.userAgent)
  return apple ? `⌘${key}` : `Ctrl ${key}`
}

// ── CategoryBadge ────────────────────────────────────────────────────────
export interface CategoryBadgeProps {
  /** Colour slot 1–6 (preferred) … */
  colorSlot?: number | null
  /** … or category slug. */
  slug?: string | null
  /** API icon name (cart, bolt, bus, cup, ticket, heart); defaults from slot/slug. */
  icon?: string | null
  /** Income / no category: green badge with the income arrow. */
  income?: boolean
  size?: number
  /** Accessible label (e.g. category name); decorative when omitted. */
  label?: string
  className?: string
}

export function CategoryBadge({ colorSlot, slug, icon, income, size = 32, label, className }: CategoryBadgeProps) {
  const key = colorSlot ?? slug ?? null
  const color = income ? INCOME_COLOR : categoryColor(key)
  const iconName = income ? 'income' : icon || categoryDefaultIcon(key)
  return (
    <span
      className={cx('ui-catbadge', className)}
      style={{ width: size, height: size, background: tint(color, 0.13) }}
      role={label ? 'img' : undefined}
      aria-label={label}
      aria-hidden={label ? undefined : true}
    >
      <Icon name={iconName} size={Math.round(size / 2)} color={color} />
    </span>
  )
}

// ── StatusPill ───────────────────────────────────────────────────────────
export interface StatusPillProps {
  /** A tone or any API status (ok/warning/over, on_pace/under, on_track/behind/done). */
  status: Tone | (string & {})
  /** Visible label; defaults to the localised tone label. Status is never colour-only. */
  label?: ReactNode
  outlined?: boolean
  /** Use an icon (check / alert) instead of the dot. */
  withIcon?: boolean
  className?: string
}

export function StatusPill({ status, label, outlined, withIcon, className }: StatusPillProps) {
  const { t } = useI18n()
  const tone = statusTone(status)
  return (
    <span className={cx('ui-pill', `ui-pill--${tone}`, outlined && 'ui-pill--outlined', className)}>
      {withIcon ? <Icon name={tone === 'good' ? 'check' : 'alert'} size={13} strokeWidth={2} /> : <span className="ui-pill__dot" aria-hidden="true" />}
      <span>{label ?? t.shell.status[tone]}</span>
    </span>
  )
}

// ── Spinner / Skeleton / EmptyState ──────────────────────────────────────
export function Spinner({ size = 16, label, className }: { size?: number; label?: string; className?: string }) {
  return (
    <span
      className={cx('ui-spinner', className)}
      style={{ width: size, height: size }}
      role={label ? 'status' : undefined}
      aria-label={label}
      aria-hidden={label ? undefined : true}
    />
  )
}

export function Skeleton({ width = '100%', height = 14, radius = 8, className, style }: { width?: number | string; height?: number | string; radius?: number; className?: string; style?: CSSProperties }) {
  return <span className={cx('ui-skeleton', className)} style={{ width, height, borderRadius: radius, ...style }} aria-hidden="true" />
}

export interface EmptyStateProps {
  icon?: IconName | (string & {})
  title: ReactNode
  body?: ReactNode
  action?: ReactNode
  compact?: boolean
  className?: string
}

export function EmptyState({ icon = 'info', title, body, action, compact, className }: EmptyStateProps) {
  return (
    <div className={cx('ui-empty', compact && 'ui-empty--compact', className)}>
      <span className="ui-empty__icon" aria-hidden="true">
        <Icon name={icon} size={18} />
      </span>
      <p className="ui-empty__title">{title}</p>
      {body && <p className="ui-empty__body">{body}</p>}
      {action}
    </div>
  )
}

// ── Segmented / Tabs ─────────────────────────────────────────────────────
export interface SegmentOption<T extends string> {
  value: T
  label: ReactNode
  icon?: IconName | (string & {})
  /** Accessible name when the label is not text. */
  ariaLabel?: string
  disabled?: boolean
}

export interface SegmentedProps<T extends string> {
  options: readonly SegmentOption<T>[]
  value: T
  onChange: (value: T) => void
  /** Group label for assistive tech. */
  label: string
  /** glass = glass pill (toolbar), inset = dark well (Customize), subtle = faint well (Add Entry). */
  variant?: 'glass' | 'inset' | 'subtle'
  /** Active item is solid white on dark text (language / currency toggles). */
  solid?: boolean
  size?: 'sm' | 'md' | 'lg'
  /** Items share the full width equally. */
  block?: boolean
  /** radiogroup (default) or tablist semantics. */
  role?: 'radiogroup' | 'tablist'
  className?: string
  itemClassName?: string
}

export function Segmented<T extends string>({ options, value, onChange, label, variant = 'glass', solid, size = 'md', block, role = 'radiogroup', className, itemClassName }: SegmentedProps<T>) {
  const tabs = role === 'tablist'
  const enabled = options.filter((o) => !o.disabled)
  const onKeyDown = (e: KeyboardEvent<HTMLDivElement>) => {
    const dir = e.key === 'ArrowRight' || e.key === 'ArrowDown' ? 1 : e.key === 'ArrowLeft' || e.key === 'ArrowUp' ? -1 : 0
    if (!dir && e.key !== 'Home' && e.key !== 'End') return
    e.preventDefault()
    const idx = enabled.findIndex((o) => o.value === value)
    const next = e.key === 'Home' ? enabled[0] : e.key === 'End' ? enabled[enabled.length - 1] : enabled[(idx + dir + enabled.length) % enabled.length]
    if (!next) return
    onChange(next.value)
    const btn = (e.currentTarget as HTMLDivElement).querySelector<HTMLButtonElement>(`[data-value="${CSS.escape(next.value)}"]`)
    btn?.focus()
  }
  return (
    <div
      role={role}
      aria-label={label}
      className={cx('ui-seg', `ui-seg--${variant}`, solid && 'ui-seg--solid', size !== 'md' && `ui-seg--${size}`, block && 'ui-seg--block', className)}
      onKeyDown={onKeyDown}
    >
      {options.map((o) => {
        const active = o.value === value
        return (
          <button
            key={o.value}
            type="button"
            data-value={o.value}
            role={tabs ? 'tab' : 'radio'}
            aria-checked={tabs ? undefined : active}
            aria-selected={tabs ? active : undefined}
            aria-label={o.ariaLabel}
            tabIndex={active ? 0 : -1}
            disabled={o.disabled}
            className={cx('ui-seg__item', itemClassName)}
            onClick={() => onChange(o.value)}
          >
            {o.icon && <Icon name={o.icon} size={14} />}
            {o.label}
          </button>
        )
      })}
    </div>
  )
}

/** Segmented control with tablist semantics (page / workspace tabs). */
export function Tabs<T extends string>(props: Omit<SegmentedProps<T>, 'role'>) {
  return <Segmented {...props} role="tablist" />
}

// ── Loading dots (agent "thinking") ──────────────────────────────────────
export function Dots({ className }: { className?: string }) {
  return (
    <span className={cx('ui-dots', className)} aria-hidden="true">
      <span>●</span> <span>●</span> <span>●</span>
    </span>
  )
}
