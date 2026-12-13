// Opens the first-run guide from anywhere (Settings, sidebar card) without a direct import cycle.
export const GUIDE_OPEN = 'qisa:guide-open'

export function openGuide(): void {
  window.dispatchEvent(new CustomEvent(GUIDE_OPEN))
}
