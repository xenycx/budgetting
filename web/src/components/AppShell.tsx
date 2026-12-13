// App shell: top bar (brand, nav, agent trigger ⌘K, display currency, language, user menu),
// optional toolbar row, main column, ambient glow, agent drawer and the toast host.
import { createContext, useCallback, useContext, useEffect, useMemo, useRef, useState, type ReactNode } from 'react'
import { Link, NavLink, useLocation, useSearchParams } from 'react-router-dom'
import { getCalendarStatus } from '../api/calendar'
import { AgentDrawer, useAgentHotkey } from '../agent'
import { useSession } from '../app/session'
import type { Currency } from '../design/money'
import { CURRENCIES, currencySymbol } from '../design/money'
import { Logo } from '../design/brand/Logo'
import { Icon } from '../design/icons'
import { useDismiss } from '../design/hooks'
import { Kbd, modKeyLabel, Segmented } from '../design/primitives'
import { ThemeProvider, usePreferences } from '../design/theme'
import { showToast, ToastHost } from '../design/toast'
import { useI18n, type Locale } from '../i18n'
import './shell.css'

interface ShellValue {
  /** Opens the agent drawer (same as ⌘K / Ctrl+K). */
  openAgent: () => void
  closeAgent: () => void
  agentOpen: boolean
}

const ShellCtx = createContext<ShellValue | null>(null)

/** Shell controls for components rendered inside <AppShell> (no-op outside). */
export function useShell(): ShellValue {
  return useContext(ShellCtx) ?? { openAgent: () => {}, closeAgent: () => {}, agentOpen: false }
}

export interface AppShellProps {
  /** Page toolbar row under the top bar (e.g. month selector, tabs, actions). Fades up on mount. */
  toolbar?: ReactNode
  children: ReactNode
  /** Extra class for <main> (e.g. a page grid). */
  mainClassName?: string
}

export function AppShell({ toolbar, children, mainClassName }: AppShellProps) {
  const [agentOpen, setAgentOpen] = useState(false)
  const openAgent = useCallback(() => setAgentOpen(true), [])
  const closeAgent = useCallback(() => setAgentOpen(false), [])
  useAgentHotkey(openAgent)
  useCalendarResult()
  const ctx = useMemo(() => ({ openAgent, closeAgent, agentOpen }), [openAgent, closeAgent, agentOpen])

  return (
    <ThemeProvider>
      <ShellCtx.Provider value={ctx}>
        <div className="app-bg shell">
          <TopBar onAsk={openAgent} />
          <main id="main" tabIndex={-1} className={['shell__main', mainClassName].filter(Boolean).join(' ')}>
            {toolbar && <div className="shell__toolbar in">{toolbar}</div>}
            {children}
          </main>
          <AgentDrawer open={agentOpen} onClose={closeAgent} />
          <ToastHost />
        </div>
      </ShellCtx.Provider>
    </ThemeProvider>
  )
}

function TopBar({ onAsk }: { onAsk: () => void }) {
  const { t, locale, setLocale } = useI18n()
  const { me, refresh } = useSession()
  const { update } = usePreferences()
  const s = t.shell

  const changeLocale = async (l: Locale) => {
    if (l === locale) return
    setLocale(l)
    try {
      await update({ locale: l })
      await refresh() // keep me.locale in step so LocaleSync never flips it back
    } catch {
      showToast({ message: s.prefsError, tone: 'over' })
    }
  }


  return (
    <header className="shell__top">
      <a className="shell__skip" href="#main">
        {s.skip}
      </a>
      <div className="shell__left">
        <Link to="/" className="shell__brand" aria-label={s.brand}>
          <Logo size={26} title={null} />
          <span className="shell__name">{s.brand}</span>
        </Link>
        <nav className="shell__nav" aria-label={s.nav.label}>
          <NavLink to="/" end>
            {s.nav.dashboard}
          </NavLink>
          <NavLink to="/budgets">{s.nav.budgets}</NavLink>
          <NavLink to="/income">{s.nav.income}</NavLink>
          {me?.role === 'ADMIN' && <NavLink to="/setup?tab=members">{s.nav.members}</NavLink>}
        </nav>
      </div>
      <div className="shell__right">
        <button type="button" className="shell__ask glass" onClick={onAsk} aria-label={s.askLabel} aria-keyshortcuts="Meta+K Control+K">
          <Icon name="sparkle" size={15} strokeWidth={1.6} color="var(--text)" />
          <span className="shell__ask-text">{s.ask}</span>
          <Kbd>{modKeyLabel('K')}</Kbd>
        </button>
        <CurrencyToggle className="shell__cur" />
        <Segmented<Locale>
          label={s.language}
          size="sm"
          solid
          value={locale}
          onChange={changeLocale}
          options={[
            { value: 'ka', label: 'KA', ariaLabel: 'ქართული' },
            { value: 'en', label: 'EN', ariaLabel: 'English' },
          ]}
        />
        <UserMenu />
      </div>
    </header>
  )
}

function useCurrencyChange() {
  const { t } = useI18n()
  const { update } = usePreferences()
  return async (c: Currency) => {
    try {
      await update({ display_currency: c })
    } catch {
      showToast({ message: t.shell.prefsError, tone: 'over' })
    }
  }
}

function CurrencyToggle({ className }: { className?: string }) {
  const { t } = useI18n()
  const { prefs } = usePreferences()
  const change = useCurrencyChange()
  return (
    <Segmented<Currency>
      className={className}
      label={t.shell.currency}
      size="sm"
      solid
      value={prefs.display_currency}
      onChange={change}
      itemClassName="num"
      options={CURRENCIES.map((c) => ({ value: c, label: `${currencySymbol(c)} ${c}` }))}
    />
  )
}

// "Connect Google Calendar": sign-in asks Google for identity only (no
// unverified-app warning); Calendar access is a separate, optional consent.
function CalendarItem() {
  const { t } = useI18n()
  const location = useLocation()
  const [connected, setConnected] = useState<boolean | null>(null)
  useEffect(() => {
    let live = true
    getCalendarStatus()
      .then((st) => live && setConnected(st.connected))
      .catch(() => live && setConnected(false))
    return () => {
      live = false
    }
  }, [])
  if (connected === null) return null
  if (connected) {
    return (
      <div className="ui-menu__item dim" role="menuitem" aria-disabled="true">
        <Icon name="check" size={15} />
        {t.shell.calendar.connected}
      </div>
    )
  }
  const next = location.pathname + location.search
  return (
    <a className="ui-menu__item" role="menuitem" href={'/auth/google/login?calendar=1&next=' + encodeURIComponent(next)}>
      <Icon name="calendar" size={15} />
      {t.shell.calendar.connect}
    </a>
  )
}

// Shows the result of the Calendar consent (?calendar=connected|denied) once.
function useCalendarResult() {
  const { t } = useI18n()
  const [params, setParams] = useSearchParams()
  const result = params.get('calendar')
  useEffect(() => {
    if (result !== 'connected' && result !== 'denied') return
    showToast(
      result === 'connected'
        ? { message: t.shell.calendar.done }
        : { message: t.shell.calendar.denied, tone: 'warn', durationMs: 8000 },
    )
    const next = new URLSearchParams(params)
    next.delete('calendar')
    setParams(next, { replace: true })
  }, [result]) // eslint-disable-line react-hooks/exhaustive-deps
}

function UserMenu() {
  const { t } = useI18n()
  const { me, logout } = useSession()
  const [open, setOpen] = useState(false)
  const ref = useRef<HTMLDivElement>(null)
  useDismiss(ref, open, () => setOpen(false))
  if (!me) return null
  const initials =
    (me.name || me.email)
      .split(/[\s@.]+/)
      .filter(Boolean)
      .slice(0, 2)
      .map((p) => p[0]?.toUpperCase())
      .join('') || '?'
  return (
    <div className="shell__user" ref={ref}>
      <button
        type="button"
        className="shell__avatar glass"
        aria-haspopup="menu"
        aria-expanded={open}
        aria-label={t.shell.account}
        onClick={() => setOpen((o) => !o)}
      >
        {me.avatar_url ? <img src={me.avatar_url} alt="" referrerPolicy="no-referrer" /> : <span aria-hidden="true">{initials}</span>}
      </button>
      {open && (
        <div className="ui-menu glass-overlay pop-in" role="menu" aria-label={t.shell.account}>
          <div className="shell__who">
            <span className="dim" style={{ fontSize: 11 }}>
              {t.shell.signedInAs} · {t.shell.roles[me.role]}
            </span>
            <span className="shell__who-name">{me.name || me.email}</span>
            {me.name && <span className="shell__who-mail">{me.email}</span>}
          </div>
          <div className="shell__menu-cur">
            <CurrencyToggle />
          </div>
          <div className="ui-menu__sep" />
          <CalendarItem />
          {me.role === 'ADMIN' && (
            <Link className="ui-menu__item" role="menuitem" to="/setup?tab=members" onClick={() => setOpen(false)}>
              <Icon name="users" size={15} />
              {t.shell.nav.members}
            </Link>
          )}
          <button
            type="button"
            className="ui-menu__item"
            role="menuitem"
            onClick={() => {
              setOpen(false)
              void logout()
            }}
          >
            <Icon name="logout" size={15} />
            {t.common.signOut}
          </button>
        </div>
      )}
    </div>
  )
}
