// Opens the first-run guide from anywhere (Settings, sidebar card) without a direct import cycle.
export const GUIDE_OPEN = 'qisa:guide-open'

/** `restart` opens it at step 1 (to go through a finished setup again) instead of the first open step. */
export function openGuide(o: { restart?: boolean } = {}): void {
  window.dispatchEvent(new CustomEvent(GUIDE_OPEN, { detail: o }))
}
