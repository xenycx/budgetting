// Theme picker with live preview: hovering or focusing a swatch shows that theme at once,
// leaving the picker restores the saved one, clicking saves it (/api/preferences).
import { useEffect } from 'react'
import { useI18n } from '../i18n'
import { previewTheme, THEMES, usePreferences } from './theme'
import { showToast } from './toast'

export interface ThemePickerProps {
  /** `grid` = cards with a name (Settings, Customize); `swatches` = a compact row of dots (menus). */
  variant?: 'grid' | 'swatches'
  labelledBy?: string
  label?: string
  className?: string
}

export function ThemePicker({ variant = 'grid', labelledBy, label, className }: ThemePickerProps) {
  const { t } = useI18n()
  const { prefs, update } = usePreferences()
  // Never leave a preview behind when the picker unmounts (menu closed mid-hover).
  useEffect(() => () => previewTheme(null), [])
  const save = (id: (typeof THEMES)[number]['id']) =>
    update({ theme: id }).catch(() => showToast({ message: t.shell.prefsError, tone: 'over' }))

  return (
    <div
      className={['theme-pick', `theme-pick--${variant}`, className].filter(Boolean).join(' ')}
      role="radiogroup"
      aria-labelledby={labelledBy}
      aria-label={labelledBy ? undefined : label ?? t.shell.theme}
      onMouseLeave={() => previewTheme(null)}
      onBlur={(e) => {
        if (!e.currentTarget.contains(e.relatedTarget as Node | null)) previewTheme(null)
      }}
    >
      {THEMES.map((th) => {
        const on = prefs.theme === th.id
        const name = t.shell.themes[th.id]
        return (
          <button
            key={th.id}
            type="button"
            role="radio"
            aria-checked={on}
            aria-label={variant === 'swatches' ? name : undefined}
            title={variant === 'swatches' ? name : undefined}
            className="theme-pick__item"
            onMouseEnter={() => previewTheme(th.id)}
            onFocus={() => previewTheme(th.id)}
            onClick={() => void save(th.id)}
          >
            <span className="theme-pick__preview" style={{ background: th.preview }}>
              <span className="theme-pick__line" style={{ background: th.accent }} />
              <span className="theme-pick__dot" style={{ background: th.accent }} />
            </span>
            {variant === 'grid' && <span className="theme-pick__name">{name}</span>}
          </button>
        )
      })}
    </div>
  )
}
