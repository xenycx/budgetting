// App shell: navigation (sidebar from 1200px, top row below), top bar (agent trigger ⌘K, display
// currency, language, user menu), optional toolbar row, main column, global quick-add (+ button),
// agent drawer and the toast host.
import { createContext, useCallback, useContext, useEffect, useMemo, useRef, useState, type ReactNode } from 'react'
import { Link, NavLink, useLocation, useSearchParams } from 'react-router-dom'
import { getCalendarStatus } from '../api/calendar'
import { openGuide } from '../onboarding/events'
import { OnboardingGuide } from '../onboarding/Guide'
import { useGuideProgress } from '../onboarding/store'
import { notifyLedgerChanged } from '../api/agent'
import { deleteTransaction, listCategories, restoreTransaction, type Scope, type Transaction } from '../api/ledger'
import { AgentDrawer, useAgentHotkey } from '../agent'
import { useSession } from '../app/session'
import type { Currency } from '../design/money'
import { CURRENCIES, currencySymbol } from '../design/money'
import { Logo } from '../design/brand/Logo'
import { Icon, type IconName } from '../design/icons'
import { formatMoney } from '../design/money'
import { ThemePicker } from '../design/ThemePicker'
import { AddEntryModal, type EntryCategory } from '../pages/dashboard/AddEntryModal'
import { tbilisiToday } from '../pages/dashboard/model'
import { useDismiss } from '../design/hooks'
import { Kbd, modKeyLabel, Segmented } from '../design/primitives'
import { ThemeProvider, usePreferences } from '../design/theme'
import { showToast, ToastHost } from '../design/toast'
import { useI18n, type Locale } from '../i18n'
import './shell.css'

export interface QuickAddOptions {
  /** Preselected workspace (default household). */
  scope?: Scope
  /** Categories already loaded by the page (saves a request). */
  categories?: EntryCategory[]
}

interface ShellValue {
  /** Opens the agent drawer (same as ⌘K / Ctrl+K). */
  openAgent: () => void
  closeAgent: () => void
  agentOpen: boolean
  /** Opens the quick "Add expense" form from anywhere. */
  openAdd: (opts?: QuickAddOptions) => void
  /** Opens the same form to change or delete an existing entry. */
  openEdit: (tx: Transaction, opts?: QuickAddOptions) => void
}

const ShellCtx = createContext<ShellValue | null>(null)

/** Shell controls for components rendered inside <AppShell> (no-op outside). */
export function useShell(): ShellValue {
  return useContext(ShellCtx) ?? { openAgent: () => {}, closeAgent: () => {}, agentOpen: false, openAdd: () => {}, openEdit: () => {} }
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
  const quick = useQuickAdd()
  useAgentHotkey(openAgent)
  useCalendarResult()
  const ctx = useMemo(() => ({ openAgent, closeAgent, agentOpen, openAdd: quick.open, openEdit: quick.edit }), [openAgent, closeAgent, agentOpen, quick.open, quick.edit])

  return (
    <ThemeProvider>
      <ShellCtx.Provider value={ctx}>
        <div className="app-bg shell">
          <a className="shell__skip" href="#main">
            <SkipLabel />
          </a>
          <SideNav onAdd={() => quick.open()} />
          <TopBar onAsk={openAgent} />
          <main id="main" tabIndex={-1} className={['shell__main', mainClassName].filter(Boolean).join(' ')}>
            {toolbar && <div className="shell__toolbar in">{toolbar}</div>}
            {children}
          </main>
          <QuickAddFab onAdd={() => quick.open()} />
          {quick.modal}
          <AgentDrawer open={agentOpen} onClose={closeAgent} />
          <OnboardingGuide />
          <ToastHost />
        </div>
      </ShellCtx.Provider>
    </ThemeProvider>
  )
}

function SkipLabel() {
  const { t } = useI18n()
  return <>{t.shell.skip}</>
}

/** Main navigation: a sidebar from 1200px, a scrolling top row below that. */
function SideNav({ onAdd }: { onAdd: () => void }) {
  const { t } = useI18n()
  const s = t.shell
  const items: [string, IconName, string][] = [
    ['/', 'home', s.nav.dashboard],
    ['/budgets', 'wallet', s.nav.budgets],
    ['/income', 'income', s.nav.income],
    ['/insights', 'chart', s.nav.insights],
    ['/family', 'users', s.nav.family],
  ]
  return (
    <aside className="shell__side">
      <Link to="/" className="shell__brand" aria-label={s.brand}>
        <Logo size={26} title={null} />
        <span className="shell__name">{s.brand}</span>
      </Link>
      <button type="button" className="shell__add" onClick={onAdd}>
        <Icon name="plus" size={17} strokeWidth={2} />
        {s.add}
      </button>
      <nav className="shell__nav" aria-label={s.nav.label}>
        {items.map(([to, icon, label]) => (
          <NavLink key={to} to={to} end={to === '/'}>
            <Icon name={icon} size={17} strokeWidth={1.7} />
            <span>{label}</span>
          </NavLink>
        ))}
        <GuideCard />
        <NavLink to="/settings" className="shell__nav-settings">
          <Icon name="settings" size={17} strokeWidth={1.7} />
          <span>{s.nav.settings}</span>
        </NavLink>
      </nav>
    </aside>
  )
}

/** "Getting started · 2 of 6" while the first-run guide is unfinished (wide screens only). */
function GuideCard() {
  const { t } = useI18n()
  const p = useGuideProgress()
  if (!p) return null
  return (
    <button type="button" className="guide-card" onClick={() => openGuide()}>
      <span className="guide-card__t">
        <Icon name="flag" size={15} color="var(--accent)" />
        {t.onboarding.card(p.done, p.total)}
      </span>
      <span className="guide-card__bar" aria-hidden="true">
        <span style={{ width: `${(p.done * 100) / Math.max(1, p.total)}%` }} />
      </span>
      <span className="guide-card__hint">{t.onboarding.cardHint}</span>
    </button>
  )
}

function QuickAddFab({ onAdd }: { onAdd: () => void }) {
  const { t } = useI18n()
  return (
    <button type="button" className="shell__fab" onClick={onAdd} aria-label={t.shell.add}>
      <Icon name="plus" size={24} strokeWidth={2} />
    </button>
  )
}

/** Global quick-add: the Add Entry form, an undo toast, and a ledger-changed event for open pages. */
function useQuickAdd() {
  const { t, locale } = useI18n()
  const { prefs } = usePreferences()
  const [open, setOpen] = useState(false)
  const [opts, setOpts] = useState<QuickAddOptions>({})
  const [cats, setCats] = useState<EntryCategory[]>([])
  const [editing, setEditing] = useState<Transaction | null>(null)
  const openAdd = useCallback((o: QuickAddOptions = {}) => {
    setOpts(o)
    setEditing(null)
    setOpen(true)
    if (!o.categories?.length)
      listCategories()
        .then(setCats)
        .catch(() => setCats([]))
  }, [])
  const openEdit = useCallback(
    (tx: Transaction, o: QuickAddOptions = {}) => {
      openAdd(o)
      setEditing(tx)
    },
    [openAdd],
  )
  const onDeleted = useCallback(
    (tx: Transaction) => {
      notifyLedgerChanged('quick-edit-delete')
      showToast({
        message: t.dashboard.toast.removed,
        undo: async () => {
          await restoreTransaction(tx.id)
          notifyLedgerChanged('quick-edit-restore', tx)
        },
      })
    },
    [t.dashboard.toast.removed],
  )
  const onSaved = useCallback(
    (tx: Transaction) => {
      if (editing) {
        notifyLedgerChanged('quick-edit', tx)
        showToast({ message: t.dashboard.toast.saved })
        return
      }
      notifyLedgerChanged('quick-add', tx)
      const signed = tx.kind === 'expense' ? -tx.amount_minor : tx.amount_minor
      showToast({
        message: (
          <>
            {t.dashboard.toast.added} · <span className="num">{formatMoney(signed, tx.currency, locale, { signed: true })}</span>
          </>
        ),
        undo: async () => {
          await deleteTransaction(tx.id)
          notifyLedgerChanged('quick-add-undo')
        },
      })
    },
    [t.dashboard.toast.added, t.dashboard.toast.saved, locale, editing],
  )
  const categories = opts.categories?.length ? opts.categories : cats
  const modal = (
    <AddEntryModal
      open={open}
      onClose={() => setOpen(false)}
      onSaved={onSaved}
      categories={categories}
      defaultCurrency={prefs.display_currency}
      defaultScope={opts.scope ?? 'household'}
      today={tbilisiToday()}
      editing={editing}
      onDeleted={onDeleted}
    />
  )
  return { open: openAdd, edit: openEdit, modal }
}

/** Switches the UI language now and saves it to the user's preferences. */
export function useLocaleChange() {
  const { t, locale, setLocale } = useI18n()
  const { refresh } = useSession()
  const { update } = usePreferences()
  return async (l: Locale) => {
    if (l === locale) return
    setLocale(l)
    try {
      await update({ locale: l })
      await refresh() // keep me.locale in step so LocaleSync never flips it back
    } catch {
      showToast({ message: t.shell.prefsError, tone: 'over' })
    }
  }
}

function TopBar({ onAsk }: { onAsk: () => void }) {
  const { t, locale } = useI18n()
  const s = t.shell
  const changeLocale = useLocaleChange()

  return (
    <header className="shell__top">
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

/** Changes the display currency (saved to preferences). */
export function useCurrencyChange() {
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
          <div className="shell__menu-theme">
            <span className="dim" id="menu-theme-label">
              {t.shell.theme}
            </span>
            <ThemePicker variant="swatches" labelledBy="menu-theme-label" />
          </div>
          <div className="ui-menu__sep" />
          <Link className="ui-menu__item" role="menuitem" to="/settings" onClick={() => setOpen(false)}>
            <Icon name="settings" size={15} />
            {t.shell.nav.settings}
          </Link>
          <Link className="ui-menu__item" role="menuitem" to="/family" onClick={() => setOpen(false)}>
            <Icon name="users" size={15} />
            {t.shell.nav.family}
          </Link>
          <CalendarItem />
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
