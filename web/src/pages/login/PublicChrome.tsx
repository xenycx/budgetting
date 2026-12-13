// Brand mark, language toggle and theme swatches for the signed-out pages (/login, /setup),
// which render outside AppShell.
import { useSession } from '../../app/session'
import { Segmented, showToast, THEMES, usePreferences, useTheme } from '../../design'
import { useI18n, type Locale } from '../../i18n'
import './public.css'

/** Only same-site relative paths survive as `next` (the server applies the same rule). */
export function safeNext(next: string | null): string | null {
  if (!next || !next.startsWith('/') || next.startsWith('//') || next.startsWith('/auth') || next.startsWith('/login')) return null
  return next
}

export function googleLoginHref(next: string | null): string {
  const n = safeNext(next)
  return '/auth/google/login' + (n ? `?next=${encodeURIComponent(n)}` : '')
}

export function Brand() {
  return (
    <div className="pub-brand">
      <span className="pub-brand__logo" aria-hidden="true">
        ₾
      </span>
      <span className="pub-brand__name">Budgetting</span>
    </div>
  )
}

/** KA / EN. Signed in → also PUT preferences.locale and refresh the session (as AppShell does). */
export function LanguageToggle({ variant = 'glass' }: { variant?: 'glass' | 'inset' }) {
  const { t, locale, setLocale } = useI18n()
  const { me, refresh } = useSession()
  const { update } = usePreferences()
  const change = async (l: Locale) => {
    if (l === locale) return
    setLocale(l)
    if (!me) return
    try {
      await update({ locale: l })
      await refresh()
    } catch {
      showToast({ message: t.shell.prefsError, tone: 'over' })
    }
  }
  return (
    <Segmented<Locale>
      label={t.shell.language}
      size="sm"
      solid
      variant={variant}
      value={locale}
      onChange={change}
      options={[
        { value: 'ka', label: 'KA', ariaLabel: 'ქართული' },
        { value: 'en', label: 'EN', ariaLabel: 'English' },
      ]}
    />
  )
}

/** Five theme dots (applied locally when signed out). */
export function ThemeDots() {
  const { t } = useI18n()
  const { theme, setTheme } = useTheme()
  return (
    <div className="pub-themes" role="group" aria-label={t.login.theme}>
      {THEMES.map((th) => (
        <button
          key={th.id}
          type="button"
          aria-pressed={th.id === theme}
          aria-label={t.shell.themes[th.id]}
          title={t.shell.themes[th.id]}
          className="pub-themes__dot"
          style={{ background: th.accent }}
          onClick={() => void setTheme(th.id).catch(() => undefined)}
        />
      ))}
    </div>
  )
}
