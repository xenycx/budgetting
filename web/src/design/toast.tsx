// Toast system: module-level store, so useToast() works anywhere without a provider.
// Render <ToastHost/> once per page tree (AppShell does; login/setup must mount their own).
// Timing is a JS timer (not animationend), paused while hovered/focused; the bar drains in sync.
import { useEffect, useRef, useState, useSyncExternalStore, type CSSProperties, type ReactNode } from 'react'
import { AnimatePresence, motion, useReducedMotion } from 'motion/react'
import { useI18n } from '../i18n'
import { Icon } from './icons'
import { Portal } from './overlay'
import { Spinner } from './primitives'

export type ToastTone = 'good' | 'info' | 'warn' | 'over'

export interface ToastOptions {
  message: ReactNode
  /** Shows an Undo button; awaited, then the toast closes. A rejection shows an error toast. */
  undo?: () => Promise<void>
  /** Default 5000 ms (the §6.6 undo window). */
  durationMs?: number
  /** Leading icon colour: good ✓ (default), info, warn, over. */
  tone?: ToastTone
}

interface ToastItem extends Required<Pick<ToastOptions, 'durationMs' | 'tone'>> {
  id: number
  message: ReactNode
  undo?: () => Promise<void>
}

let items: ToastItem[] = []
let nextId = 1
const listeners = new Set<() => void>()
const emit = () => listeners.forEach((l) => l())

export function showToast(opts: ToastOptions): number {
  const id = nextId++
  items = [...items, { id, message: opts.message, undo: opts.undo, durationMs: opts.durationMs ?? 5000, tone: opts.tone ?? 'good' }].slice(-3)
  emit()
  return id
}

export function dismissToast(id: number) {
  items = items.filter((t) => t.id !== id)
  emit()
}

const subscribe = (l: () => void) => {
  listeners.add(l)
  return () => listeners.delete(l)
}
const snapshot = () => items

/** `show({ message, undo?, durationMs = 5000, tone? })` → id; `dismiss(id)`. */
export function useToast(): { show: (opts: ToastOptions) => number; dismiss: (id: number) => void } {
  return { show: showToast, dismiss: dismissToast }
}

export function ToastHost() {
  const list = useSyncExternalStore(subscribe, snapshot, snapshot)
  const { t } = useI18n()
  return (
    <Portal>
      <div className="ui-toasts" role="region" aria-label={t.shell.toast.notifications}>
        <div aria-live="polite" aria-atomic="false" style={{ display: 'contents' }}>
          <AnimatePresence initial={false}>
            {list.map((item) => (
              <ToastView key={item.id} item={item} />
            ))}
          </AnimatePresence>
        </div>
      </div>
    </Portal>
  )
}

const TONE_ICON: Record<ToastTone, { name: string; color: string }> = {
  good: { name: 'check', color: 'var(--good)' },
  info: { name: 'info', color: 'var(--muted)' },
  warn: { name: 'alert', color: 'var(--warn)' },
  over: { name: 'alert', color: 'var(--over)' },
}

function ToastView({ item }: { item: ToastItem }) {
  const { t } = useI18n()
  const reduce = useReducedMotion()
  const [paused, setPaused] = useState(false)
  const [busy, setBusy] = useState(false)
  const remaining = useRef(item.durationMs)
  const startedAt = useRef(0)

  useEffect(() => {
    if (paused || busy) return
    startedAt.current = performance.now()
    const timer = window.setTimeout(() => dismissToast(item.id), remaining.current)
    return () => {
      window.clearTimeout(timer)
      remaining.current = Math.max(0, remaining.current - (performance.now() - startedAt.current))
    }
  }, [paused, busy, item.id])

  const onUndo = async () => {
    if (!item.undo || busy) return
    setBusy(true)
    try {
      await item.undo()
      dismissToast(item.id)
    } catch {
      dismissToast(item.id)
      showToast({ message: t.shell.toast.undoFailed, tone: 'over' })
    }
  }

  const icon = TONE_ICON[item.tone]
  return (
    <motion.div
      layout={!reduce}
      className={`ui-toast glass-overlay ui-toast--${item.tone}`}
      initial={reduce ? { opacity: 0 } : { opacity: 0, y: 10, scale: 0.98 }}
      animate={{ opacity: 1, y: 0, scale: 1 }}
      exit={reduce ? { opacity: 0 } : { opacity: 0, y: 8, scale: 0.98 }}
      transition={{ duration: reduce ? 0 : 0.3, ease: [0.2, 0.7, 0.2, 1] }}
      onMouseEnter={() => setPaused(true)}
      onMouseLeave={() => setPaused(false)}
      onFocus={() => setPaused(true)}
      onBlur={() => setPaused(false)}
    >
      <div className="ui-toast__row">
        <Icon name={icon.name} size={16} strokeWidth={2.2} color={icon.color} />
        <div className="ui-toast__msg">{item.message}</div>
        {item.undo && (
          <button type="button" className="ui-btn ui-btn--ghost ui-btn--sm" style={{ height: 34 }} onClick={onUndo} disabled={busy}>
            {busy ? <Spinner size={14} /> : <Icon name="undo" size={14} />}
            {t.common.undo}
          </button>
        )}
        <button type="button" className="ui-iconbtn ui-iconbtn--sm" aria-label={t.shell.toast.dismiss} title={t.shell.toast.dismiss} onClick={() => dismissToast(item.id)}>
          <Icon name="close" size={14} strokeWidth={2} />
        </button>
      </div>
      <div
        className="ui-toast__bar"
        data-paused={paused || busy ? 'true' : undefined}
        style={{ animationDuration: `${item.durationMs}ms`, '--toast-dur': `${item.durationMs}ms` } as CSSProperties}
      />
    </motion.div>
  )
}
