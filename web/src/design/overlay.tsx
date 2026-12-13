// Modal + Drawer. Both portal to document.body (a .glass ancestor's backdrop-filter would otherwise
// become the containing block for position:fixed), trap focus, close on Esc (topmost overlay only)
// and restore focus to the opener.
import { useEffect, useId, useRef, type ReactNode, type RefObject } from 'react'
import { createPortal } from 'react-dom'
import { AnimatePresence, motion, useReducedMotion } from 'motion/react'
import { useI18n } from '../i18n'
import { IconButton } from './primitives'

const EASE = [0.2, 0.7, 0.2, 1] as const
const EASE_DRAWER = [0.2, 0.8, 0.2, 1] as const

export function Portal({ children }: { children: ReactNode }) {
  if (typeof document === 'undefined') return null
  return createPortal(children, document.body)
}

// Stack of open overlays so Esc only closes the topmost one.
const stack: symbol[] = []
let scrollLocks = 0

const FOCUSABLE = 'a[href], area[href], button:not([disabled]), input:not([disabled]):not([type="hidden"]), select:not([disabled]), textarea:not([disabled]), iframe, [tabindex]:not([tabindex="-1"]), [contenteditable="true"]'

/**
 * Focus trap + Esc + focus restore for an overlay container while `active`.
 * `initialFocus` (else the first focusable, else the container) receives focus on open.
 */
export function useFocusTrap(ref: RefObject<HTMLElement | null>, active: boolean, onEscape?: () => void, initialFocus?: RefObject<HTMLElement | null>) {
  const escRef = useRef(onEscape)
  escRef.current = onEscape
  useEffect(() => {
    if (!active) return
    const key = Symbol('overlay')
    stack.push(key)
    const opener = document.activeElement as HTMLElement | null
    const raf = requestAnimationFrame(() => {
      const el = ref.current
      if (!el) return
      const target = initialFocus?.current ?? el.querySelector<HTMLElement>('[data-autofocus]') ?? el.querySelector<HTMLElement>(FOCUSABLE) ?? el
      target.focus({ preventScroll: true })
    })
    const onKey = (e: KeyboardEvent) => {
      if (stack[stack.length - 1] !== key) return
      if (e.key === 'Escape') {
        if (escRef.current) {
          e.stopPropagation()
          escRef.current()
        }
        return
      }
      if (e.key !== 'Tab') return
      const el = ref.current
      if (!el) return
      const items = Array.from(el.querySelectorAll<HTMLElement>(FOCUSABLE)).filter((n) => n.offsetParent !== null || n === document.activeElement)
      if (!items.length) {
        e.preventDefault()
        el.focus()
        return
      }
      const first = items[0]
      const last = items[items.length - 1]
      const cur = document.activeElement
      if (e.shiftKey && (cur === first || !el.contains(cur))) {
        e.preventDefault()
        last.focus()
      } else if (!e.shiftKey && (cur === last || !el.contains(cur))) {
        e.preventDefault()
        first.focus()
      }
    }
    document.addEventListener('keydown', onKey, true)
    return () => {
      cancelAnimationFrame(raf)
      document.removeEventListener('keydown', onKey, true)
      const i = stack.indexOf(key)
      if (i >= 0) stack.splice(i, 1)
      if (opener && document.contains(opener)) opener.focus({ preventScroll: true })
    }
  }, [active, ref, initialFocus])
}

function useScrollLock(active: boolean) {
  useEffect(() => {
    if (!active) return
    if (scrollLocks++ === 0) document.body.style.overflow = 'hidden'
    return () => {
      if (--scrollLocks === 0) document.body.style.overflow = ''
    }
  }, [active])
}

// ── Modal ────────────────────────────────────────────────────────────────
export interface ModalProps {
  open: boolean
  onClose: () => void
  /** Dialog title (also its accessible name). */
  title: ReactNode
  description?: ReactNode
  children?: ReactNode
  /** Footer row (right-aligned buttons). */
  footer?: ReactNode
  size?: 'sm' | 'md' | 'lg'
  /** Element to focus on open (else [data-autofocus], else the first focusable). */
  initialFocus?: RefObject<HTMLElement | null>
  /** Close when the scrim is clicked (default true). */
  dismissible?: boolean
  className?: string
}

export function Modal({ open, onClose, title, description, children, footer, size = 'md', initialFocus, dismissible = true, className }: ModalProps) {
  return (
    <Portal>
      <AnimatePresence>{open && <ModalInner {...{ onClose, title, description, footer, size, initialFocus, dismissible, className }}>{children}</ModalInner>}</AnimatePresence>
    </Portal>
  )
}

function ModalInner({ onClose, title, description, children, footer, size, initialFocus, dismissible, className }: Omit<ModalProps, 'open'>) {
  const { t } = useI18n()
  const reduce = useReducedMotion()
  const ref = useRef<HTMLDivElement>(null)
  const titleId = useId()
  const descId = useId()
  useFocusTrap(ref, true, onClose, initialFocus)
  useScrollLock(true)
  return (
    <div className="ui-modal-wrap">
      <motion.div
        className="ui-scrim"
        initial={{ opacity: 0 }}
        animate={{ opacity: 1 }}
        exit={{ opacity: 0 }}
        transition={{ duration: reduce ? 0 : 0.25 }}
        onClick={dismissible ? onClose : undefined}
        aria-hidden="true"
      />
      <motion.div
        ref={ref}
        role="dialog"
        aria-modal="true"
        aria-labelledby={titleId}
        aria-describedby={description ? descId : undefined}
        tabIndex={-1}
        className={['ui-modal', 'glass-overlay', size !== 'md' && `ui-modal--${size}`, className].filter(Boolean).join(' ')}
        initial={reduce ? { opacity: 0 } : { opacity: 0, y: 10, scale: 0.98 }}
        animate={{ opacity: 1, y: 0, scale: 1 }}
        exit={reduce ? { opacity: 0 } : { opacity: 0, y: 6, scale: 0.98 }}
        transition={{ duration: reduce ? 0 : 0.3, ease: EASE }}
      >
        <div className="ui-modal__head">
          <h2 id={titleId} className="ui-modal__title">
            {title}
          </h2>
          <IconButton icon="close" label={t.common.close} onClick={onClose} />
        </div>
        {description && (
          <p id={descId} className="ui-modal__desc">
            {description}
          </p>
        )}
        {children}
        {footer && <div className="ui-modal__foot">{footer}</div>}
      </motion.div>
    </div>
  )
}

// ── Drawer ───────────────────────────────────────────────────────────────
export interface DrawerProps {
  open: boolean
  onClose: () => void
  title: ReactNode
  /** Extra header content next to the title (e.g. a tag). */
  headerExtra?: ReactNode
  children?: ReactNode
  /** Footer area (e.g. the agent composer). */
  footer?: ReactNode
  /** Panel width in px (default 460; Customize uses 380). */
  width?: number
  /** Body padding/gap layout; pass false to render children edge-to-edge. */
  padded?: boolean
  initialFocus?: RefObject<HTMLElement | null>
  /** z-index base (scrim; panel = +1). Default 40. */
  zIndex?: number
  className?: string
  /** Accessible label when the title is not plain text. */
  ariaLabel?: string
}

/** Right-side slide-over (.45s cubic-bezier(.2,.8,.2,1)), modal: scrim, focus trap, Esc. */
export function Drawer({ open, onClose, ...rest }: DrawerProps) {
  return (
    <Portal>
      <AnimatePresence>{open && <DrawerInner onClose={onClose} {...rest} />}</AnimatePresence>
    </Portal>
  )
}

function DrawerInner({ onClose, title, headerExtra, children, footer, width = 460, padded = true, initialFocus, zIndex = 40, className, ariaLabel }: Omit<DrawerProps, 'open'>) {
  const { t } = useI18n()
  const reduce = useReducedMotion()
  const ref = useRef<HTMLElement>(null)
  const titleId = useId()
  useFocusTrap(ref, true, onClose, initialFocus)
  useScrollLock(true)
  return (
    <>
      <motion.div
        className="ui-drawer-scrim"
        style={{ zIndex }}
        initial={{ opacity: 0 }}
        animate={{ opacity: 1 }}
        exit={{ opacity: 0 }}
        transition={{ duration: reduce ? 0 : 0.3 }}
        onClick={onClose}
        aria-hidden="true"
      />
      <motion.aside
        ref={ref}
        role="dialog"
        aria-modal="true"
        aria-labelledby={ariaLabel ? undefined : titleId}
        aria-label={ariaLabel}
        tabIndex={-1}
        className={['ui-drawer', className].filter(Boolean).join(' ')}
        style={{ zIndex: zIndex + 1, width: `min(${width}px, 100%)` }}
        initial={reduce ? { opacity: 0 } : { x: '104%' }}
        animate={reduce ? { opacity: 1 } : { x: 0 }}
        exit={reduce ? { opacity: 0 } : { x: '104%' }}
        transition={{ duration: reduce ? 0 : 0.45, ease: EASE_DRAWER }}
      >
        <div className="ui-drawer__head">
          <div style={{ display: 'flex', alignItems: 'center', gap: 10, minWidth: 0 }}>
            <h2 id={titleId} className="ui-drawer__title">
              {title}
            </h2>
            {headerExtra}
          </div>
          <IconButton icon="close" label={t.common.close} onClick={onClose} />
        </div>
        {padded ? <div className="ui-drawer__body">{children}</div> : children}
        {footer && <div className="ui-drawer__foot">{footer}</div>}
      </motion.aside>
    </>
  )
}
