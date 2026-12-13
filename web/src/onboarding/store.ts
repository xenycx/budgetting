// Shared guide progress for the sidebar card (the guide loads the facts; the card only reads them).
import { useSyncExternalStore } from 'react'

export interface GuideProgress {
  done: number
  total: number
}

let progress: GuideProgress | null = null
const subs = new Set<() => void>()

export function setGuideProgress(p: GuideProgress | null): void {
  if (p?.done === progress?.done && p?.total === progress?.total) return
  progress = p
  subs.forEach((f) => f())
}

export function useGuideProgress(): GuideProgress | null {
  return useSyncExternalStore(
    (f) => {
      subs.add(f)
      return () => subs.delete(f)
    },
    () => progress,
    () => progress,
  )
}

/** "Later" hides the guide for this browser session only. */
const LATER_KEY = 'qisa.guide.later'
export const laterThisSession = {
  get: (): boolean => {
    try {
      return sessionStorage.getItem(LATER_KEY) === '1'
    } catch {
      return false
    }
  },
  set: (): void => {
    try {
      sessionStorage.setItem(LATER_KEY, '1')
    } catch {
      /* private mode */
    }
  },
}
