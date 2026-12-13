import { useCallback, useEffect, useRef, useState, type RefObject } from 'react'
import { useReducedMotion } from 'motion/react'

export { useReducedMotion }

/** ease-out-quart */
export const easeOutQuart = (k: number) => 1 - Math.pow(1 - k, 4)

/**
 * Animates an integer (e.g. minor units) towards `target` with ease-out-quart (default 1.1 s,
 * the Safe-to-Spend counter). Every frame is rounded to an integer; the final value is exactly
 * `target`. Starts from `from` (default 0) on mount. Reduced motion → jumps straight to target.
 */
export function useAnimatedNumber(target: number, opts: { durationMs?: number; from?: number } = {}): number {
  const { durationMs = 1100, from = 0 } = opts
  const reduce = useReducedMotion()
  const [value, setValue] = useState(reduce ? target : from)
  const current = useRef(value)
  current.current = value
  useEffect(() => {
    if (reduce || durationMs <= 0) {
      setValue(target)
      return
    }
    const start = current.current
    if (start === target) return
    const t0 = performance.now()
    let raf = 0
    const step = (now: number) => {
      const k = Math.min(1, (now - t0) / durationMs)
      setValue(k >= 1 ? target : Math.round(start + (target - start) * easeOutQuart(k)))
      if (k < 1) raf = requestAnimationFrame(step)
    }
    raf = requestAnimationFrame(step)
    return () => cancelAnimationFrame(raf)
  }, [target, durationMs, reduce])
  return value
}

/** Element width via ResizeObserver (0 until measured; falls back to window resize). */
export function useMeasure<T extends HTMLElement = HTMLDivElement>(): [(node: T | null) => void, { width: number; height: number }] {
  const [size, setSize] = useState({ width: 0, height: 0 })
  const cleanup = useRef<(() => void) | null>(null)
  const ref = useCallback((node: T | null) => {
    cleanup.current?.()
    cleanup.current = null
    if (!node) return
    const measure = () => {
      const r = node.getBoundingClientRect()
      setSize((s) => (Math.abs(s.width - r.width) < 0.5 && Math.abs(s.height - r.height) < 0.5 ? s : { width: r.width, height: r.height }))
    }
    measure()
    if (typeof ResizeObserver !== 'undefined') {
      const ro = new ResizeObserver(measure)
      ro.observe(node)
      cleanup.current = () => ro.disconnect()
    } else if (typeof window !== 'undefined') {
      window.addEventListener('resize', measure)
      cleanup.current = () => window.removeEventListener('resize', measure)
    }
  }, [])
  return [ref, size]
}

export function useMediaQuery(query: string): boolean {
  const get = () => typeof window !== 'undefined' && typeof window.matchMedia === 'function' && window.matchMedia(query).matches
  const [match, setMatch] = useState(get)
  useEffect(() => {
    if (typeof window === 'undefined' || typeof window.matchMedia !== 'function') return
    const mq = window.matchMedia(query)
    const on = () => setMatch(mq.matches)
    on()
    mq.addEventListener('change', on)
    return () => mq.removeEventListener('change', on)
  }, [query])
  return match
}

/** Calls `handler` on outside pointerdown / Escape while `active` (menus, popovers). */
export function useDismiss(ref: RefObject<HTMLElement | null>, active: boolean, handler: () => void) {
  const h = useRef(handler)
  h.current = handler
  useEffect(() => {
    if (!active) return
    const onDown = (e: PointerEvent) => {
      if (ref.current && !ref.current.contains(e.target as Node)) h.current()
    }
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') h.current()
    }
    document.addEventListener('pointerdown', onDown)
    document.addEventListener('keydown', onKey)
    return () => {
      document.removeEventListener('pointerdown', onDown)
      document.removeEventListener('keydown', onKey)
    }
  }, [active, ref])
}
