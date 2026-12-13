// Preferences store (theme, hero chart, widgets, locale, display currency) shared by the whole app.
// Module-level store + useSyncExternalStore, so it survives page navigation without a root provider.
// Signed-out pages (login/setup) get a 401/409 and silently keep the defaults.
import { useEffect, useSyncExternalStore, type ReactNode } from 'react'
import { ApiError } from '../api/client'
import { DEFAULT_PREFERENCES, getPreferences, putPreferences, setOnboarding, type ChartMetric, type ChartType, type PreferencesDoc, type ThemeId, type WidgetId } from '../api/prefs'

export interface ThemeDef {
  id: ThemeId
  accent: string
  glow: string
  surf: string
  /** Swatch background for the Customize panel. */
  preview: string
}

export const THEMES: readonly ThemeDef[] = [
  { id: 'obsidian', accent: '#E4E4E7', glow: 'rgba(255,255,255,.05)', surf: 'rgba(22,24,29,.65)', preview: 'radial-gradient(120% 120% at 0% 0%, rgba(255,255,255,0.12), transparent), #101115' },
  { id: 'dusk', accent: '#F2A65A', glow: 'rgba(242,166,90,.14)', surf: 'rgba(30,23,20,.62)', preview: 'radial-gradient(120% 120% at 0% 0%, rgba(242,166,90,0.35), transparent), #1A1412' },
  { id: 'wine', accent: '#E7728F', glow: 'rgba(200,60,90,.16)', surf: 'rgba(30,19,23,.62)', preview: 'radial-gradient(120% 120% at 0% 0%, rgba(200,60,90,0.4), transparent), #1A1013' },
  { id: 'sea', accent: '#4FC1C9', glow: 'rgba(60,170,180,.14)', surf: 'rgba(16,25,28,.62)', preview: 'radial-gradient(120% 120% at 0% 0%, rgba(60,170,180,0.35), transparent), #0E1618' },
  { id: 'moss', accent: '#A8D07A', glow: 'rgba(140,190,90,.13)', surf: 'rgba(21,26,19,.62)', preview: 'radial-gradient(120% 120% at 0% 0%, rgba(140,190,90,0.32), transparent), #121610' },
  { id: 'honey', accent: '#E8C15A', glow: 'rgba(232,193,90,.12)', surf: 'rgba(28,25,17,.62)', preview: 'radial-gradient(120% 120% at 0% 0%, rgba(232,193,90,0.32), transparent), #17140D' },
  { id: 'plum', accent: '#B9A0E8', glow: 'rgba(150,120,210,.14)', surf: 'rgba(24,20,31,.62)', preview: 'radial-gradient(120% 120% at 0% 0%, rgba(150,120,210,0.36), transparent), #14111A' },
  { id: 'river', accent: '#7FAEE6', glow: 'rgba(90,140,210,.14)', surf: 'rgba(16,21,30,.62)', preview: 'radial-gradient(120% 120% at 0% 0%, rgba(90,140,210,0.36), transparent), #0E131B' },
  { id: 'snow', accent: '#D6E6F5', glow: 'rgba(190,215,240,.10)', surf: 'rgba(20,23,28,.66)', preview: 'radial-gradient(120% 120% at 0% 0%, rgba(190,215,240,0.28), transparent), #101317' },
  { id: 'contrast', accent: '#FFFFFF', glow: 'rgba(255,255,255,.03)', surf: 'rgba(14,15,18,.94)', preview: 'linear-gradient(#000, #000) padding-box, #000' },
]

const THEME_KEY = 'budgetting.theme'
const isTheme = (v: unknown): v is ThemeId => THEMES.some((t) => t.id === v)

export interface PrefsPatch {
  theme?: ThemeId
  chart?: Partial<{ metric: ChartMetric; type: ChartType }>
  widgets?: Partial<Record<WidgetId, boolean>>
  locale?: 'ka' | 'en'
  display_currency?: PreferencesDoc['display_currency']
}

export interface PrefsState {
  prefs: PreferencesDoc
  /** True once GET /api/preferences succeeded (signed in). */
  loaded: boolean
  loading: boolean
  /** True while a PUT is in flight. */
  saving: boolean
  /** First-run guide finished or skipped (true until the server says otherwise). */
  onboardingDone: boolean
}

function cachedTheme(): ThemeId {
  try {
    const v = localStorage.getItem(THEME_KEY)
    return isTheme(v) ? v : 'obsidian'
  } catch {
    return 'obsidian'
  }
}

let state: PrefsState = {
  prefs: { ...DEFAULT_PREFERENCES, theme: cachedTheme() },
  loaded: false,
  loading: false,
  saving: false,
  onboardingDone: true,
}
let server: PreferencesDoc | null = null
let loadPromise: Promise<void> | null = null
let queue: Promise<unknown> = Promise.resolve()
let version = 0
const listeners = new Set<() => void>()

function setState(next: Partial<PrefsState>) {
  state = { ...state, ...next }
  if (next.prefs) applyTheme(next.prefs.theme)
  listeners.forEach((l) => l())
}

export function applyTheme(theme: ThemeId, persist = true) {
  if (typeof document === 'undefined') return
  const cl = document.documentElement.classList
  for (const t of THEMES) if (t.id !== theme) cl.remove('th-' + t.id)
  cl.add('th-' + theme)
  if (!persist) return
  try {
    localStorage.setItem(THEME_KEY, theme)
  } catch {
    /* private mode */
  }
}

applyTheme(state.prefs.theme)

/** Live preview: shows a theme without saving it; `null` goes back to the saved theme. */
export function previewTheme(theme: ThemeId | null) {
  applyTheme(theme ?? state.prefs.theme, false)
}

function strip(p: PreferencesDoc & { updated_at?: string }): PreferencesDoc {
  return { theme: p.theme, chart: { ...p.chart }, widgets: { ...p.widgets }, locale: p.locale, display_currency: p.display_currency }
}

function merge(base: PreferencesDoc, patch: PrefsPatch): PreferencesDoc {
  return {
    theme: patch.theme ?? base.theme,
    chart: { ...base.chart, ...patch.chart },
    widgets: { ...base.widgets, ...patch.widgets },
    locale: patch.locale ?? base.locale,
    display_currency: patch.display_currency ?? base.display_currency,
  }
}

/** Loads preferences once (idempotent). Errors for signed-out users are swallowed. */
export function loadPreferences(force = false): Promise<void> {
  if (loadPromise && !force) return loadPromise
  setState({ loading: true })
  loadPromise = getPreferences()
    .then((p) => {
      server = strip(p)
      setState({ prefs: server, loaded: true, loading: false, onboardingDone: p.onboarding_done ?? true })
    })
    .catch((e) => {
      setState({ loading: false })
      if (!(e instanceof ApiError)) console.warn('preferences: load failed', e)
      loadPromise = null // allow a retry after sign-in
    })
  return loadPromise
}

/**
 * Optimistic update: merges into the latest local state, applies at once, then PUTs the full
 * document (requests are serialised). On failure the last server copy is restored and the
 * promise rejects (show a toast). Signed out → applied locally only.
 */
export async function updatePreferences(patch: PrefsPatch): Promise<void> {
  if (!state.loaded) await loadPreferences()
  const next = merge(state.prefs, patch)
  const v = ++version
  setState({ prefs: next })
  if (!state.loaded) return
  const run = queue.then(async () => {
    setState({ saving: true })
    try {
      const saved = strip(await putPreferences(state.prefs))
      server = saved
      if (v === version) setState({ prefs: saved })
    } catch (e) {
      if (v === version && server) setState({ prefs: server })
      throw e
    } finally {
      if (v === version) setState({ saving: false })
    }
  })
  queue = run.catch(() => undefined)
  return run
}

/** Saves the first-run guide state (optimistic). */
export async function setOnboardingDone(done: boolean): Promise<void> {
  const before = state.onboardingDone
  setState({ onboardingDone: done })
  try {
    await setOnboarding(done)
  } catch (e) {
    setState({ onboardingDone: before })
    throw e
  }
}

export function getPreferencesSnapshot(): PrefsState {
  return state
}

function subscribe(l: () => void) {
  listeners.add(l)
  return () => listeners.delete(l)
}

/** Current preferences + `update`. Triggers the first load. */
export function usePreferences(): PrefsState & { update: (patch: PrefsPatch) => Promise<void>; reload: () => Promise<void> } {
  const s = useSyncExternalStore(subscribe, getPreferencesSnapshot, getPreferencesSnapshot)
  useEffect(() => {
    void loadPreferences()
  }, [])
  return { ...s, update: updatePreferences, reload: () => loadPreferences(true) }
}

/** Theme id + setter (optimistic, saved to /api/preferences). */
export function useTheme(): { theme: ThemeId; setTheme: (id: ThemeId) => Promise<void>; themes: readonly ThemeDef[] } {
  const { prefs, update } = usePreferences()
  return { theme: prefs.theme, setTheme: (id) => update({ theme: id }), themes: THEMES }
}

/** Ensures preferences are loaded and the `th-<id>` class is on <html>. Mounted by AppShell; safe to nest. */
export function ThemeProvider({ children }: { children?: ReactNode }) {
  const { prefs } = usePreferences()
  useEffect(() => applyTheme(prefs.theme), [prefs.theme])
  return <>{children}</>
}
