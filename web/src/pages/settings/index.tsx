// /settings — one simple page: appearance, language and currency, household (admin), Google
// Calendar, AI agent key (admin), family and the getting-started guide.
import { useCallback, useEffect, useState } from 'react'
import { Link, useLocation } from 'react-router-dom'
import { getCalendarStatus, type CalendarStatus } from '../../api/calendar'
import { ApiError } from '../../api/client'
import { listMembers } from '../../api/members'
import { getAISettings, listAIModels, putAISettings, verifyAISettings, type AIModelInfo, type AISettings } from '../../api/setup'
import { useSession } from '../../app/session'
import { AppShell, useCurrencyChange, useLocaleChange } from '../../components'
import { Button, CURRENCIES, currencySymbol, dayMonth, Field, Glass, Icon, Input, Segmented, Select, showToast, Skeleton, ThemePicker, usePreferences, type Currency } from '../../design'
import { useI18n, type Locale } from '../../i18n'
import { openGuide } from '../../onboarding/events'
import { HouseholdForm } from '../setup/HouseholdForm'
import { SmsImportPanel } from '../../components/SmsImport'
import '../setup/setup.css'
import './settings.css'

export default function SettingsPage() {
  const { t } = useI18n()
  const s = t.settings
  const { me } = useSession()
  const isAdmin = me?.role === 'ADMIN'

  useEffect(() => {
    document.title = `${s.title} · ${t.shell.brand}`
  }, [s.title, t.shell.brand])

  const short = (
    <>
      <CalendarSection />
      <FamilySection />
      <Section id="set-guide" index={7} title={s.guide.title} sub={s.guide.sub}>
        <div className="set-row-btns">
          <Button icon="flag" onClick={() => openGuide()}>
            {s.guide.open}
          </Button>
          <Button icon="repeat" onClick={() => openGuide({ restart: true })}>
            {s.guide.restart}
          </Button>
        </div>
        <p className="set-card__sub">{s.guide.restartHint}</p>
      </Section>
    </>
  )

  return (
    <AppShell toolbar={<h1 className="pg-title">{s.title}</h1>}>
      {/* Two independent columns (wide cards | forms), then the short cards in a row: no row-height holes. */}
      <div className="set-layout">
        <div className="set-col set-col--main">
          <Section id="set-look" index={0} title={s.look.title} sub={s.look.sub}>
            <ThemePicker labelledBy="set-look" />
          </Section>
          <Section id="set-sms" index={3} title={t.sms.title} className="set-card--sms">
            <SmsImportPanel />
          </Section>
        </div>
        <div className="set-col set-col--side">
          <LanguageCurrency />
          {isAdmin && <HouseholdSection />}
          {isAdmin && <AISection />}
          {!isAdmin && short}
        </div>
      </div>
      {isAdmin && <div className="set-row-cards">{short}</div>}
    </AppShell>
  )
}

function Section({ id, index, title, sub, className, aside, children }: { id: string; index: number; title: string; sub?: string; className?: string; aside?: React.ReactNode; children: React.ReactNode }) {
  return (
    <Glass as="section" pad="md" className={['set-card', 'in', className].filter(Boolean).join(' ')} style={{ ['--i' as string]: index }} aria-labelledby={id}>
      <header className="set-card__head">
        <div>
          <h2 id={id} className="set-card__title">
            {title}
          </h2>
          {sub && <p className="set-card__sub">{sub}</p>}
        </div>
        {aside}
      </header>
      {children}
    </Glass>
  )
}

function LanguageCurrency() {
  const { t, locale } = useI18n()
  const s = t.settings.lang
  const { prefs } = usePreferences()
  const changeLocale = useLocaleChange()
  const changeCurrency = useCurrencyChange()
  return (
    <Section id="set-lang" index={1} title={s.title} sub={s.sub}>
      <div className="set-rows">
        <div className="set-row">
          <span className="set-row__label" id="set-lang-l">
            {s.language}
          </span>
          <Segmented<Locale>
            label={s.language}
            value={locale}
            onChange={(l) => void changeLocale(l)}
            options={[
              { value: 'ka', label: 'ქართული' },
              { value: 'en', label: 'English' },
            ]}
          />
        </div>
        <div className="set-row">
          <span className="set-row__label">{s.currency}</span>
          <Segmented<Currency>
            label={s.currency}
            value={prefs.display_currency}
            onChange={(c) => void changeCurrency(c)}
            itemClassName="num"
            options={CURRENCIES.map((c) => ({ value: c, label: `${currencySymbol(c)} ${c}` }))}
          />
        </div>
      </div>
    </Section>
  )
}

function HouseholdSection() {
  const { t } = useI18n()
  const s = t.settings.household
  return (
    <Section id="set-house" index={2} title={s.title} sub={s.sub}>
      <HouseholdForm
        mode="settings"
        onSaved={() => void showToast({ message: s.saved })}
        renderFooter={({ saving, submit }) => (
          <div className="set-foot">
            <Button variant="primary" loading={saving} onClick={submit}>
              {t.common.save}
            </Button>
          </div>
        )}
      />
    </Section>
  )
}

function CalendarSection() {
  const { t } = useI18n()
  const s = t.settings.calendar
  const loc = useLocation()
  const [st, setSt] = useState<CalendarStatus | null>(null)
  const [failed, setFailed] = useState(false)
  useEffect(() => {
    getCalendarStatus()
      .then(setSt)
      .catch(() => setFailed(true))
  }, [])
  const href = '/auth/google/login?calendar=1&next=' + encodeURIComponent(loc.pathname)
  return (
    <Section
      id="set-cal"
      index={3}
      title={s.title}
      sub={s.sub}
      aside={st && <span className={`set-pill${st.connected ? ' set-pill--ok' : ''}`}>{st.connected ? s.connected : s.notConnected}</span>}
    >
      {!st && !failed ? (
        <Skeleton height={36} width={180} radius={10} />
      ) : (
        <div className="set-inline">
          <a className={`ui-btn ${st?.connected ? 'ui-btn--ghost' : 'ui-btn--primary'}`} href={href}>
            <Icon name="calendar" size={15} />
            {st?.connected ? s.reconnect : s.connect}
          </a>
          {st?.last_synced_at && <span className="set-note">{s.lastSync(dayMonth(st.last_synced_at, t.shell))}</span>}
        </div>
      )}
    </Section>
  )
}

/** The server's default model (provider.DefaultAnthropicModel). */
const DEFAULT_MODEL = 'claude-opus-5-5'

function AISection() {
  const { t } = useI18n()
  const s = t.settings.ai
  const [ai, setAi] = useState<AISettings | null>(null)
  const [key, setKey] = useState('')
  const [model, setModel] = useState('')
  const [err, setErr] = useState<string | null>(null)
  const [busy, setBusy] = useState<'check' | 'save' | null>(null)
  const [check, setCheck] = useState<boolean | null>(null)

  const [models, setModels] = useState<AIModelInfo[] | null>(null)
  const [modelsState, setModelsState] = useState<'idle' | 'loading' | 'error'>('idle')

  const loadModels = useCallback(async (apiKey?: string) => {
    setModelsState('loading')
    try {
      setModels(await listAIModels(apiKey ? { api_key: apiKey } : {}))
      setModelsState('idle')
    } catch {
      setModelsState('error')
    }
  }, [])

  useEffect(() => {
    getAISettings()
      .then((a) => {
        setAi(a)
        setModel(a.model)
        if (a.configured && a.provider !== 'fake') void loadModels()
      })
      .catch(() => undefined)
  }, [loadModels])

  const fromEnv = ai?.api_key_source === 'env'
  const hasKey = !!ai && ai.configured && ai.provider !== 'fake'
  const modelOptions = [
    { value: '', label: s.modelDefault(DEFAULT_MODEL) },
    ...(model && !models?.some((m) => m.id === model) ? [{ value: model, label: model }] : []),
    ...(models ?? []).map((m) => ({ value: m.id, label: m.display_name && m.display_name !== m.id ? `${m.display_name} · ${m.id}` : m.id })),
  ]
  const status = !ai ? null : ai.provider === 'fake' ? s.demo : ai.configured ? s.ready : s.notSet

  const explain = (e: unknown) => {
    if (e instanceof ApiError && e.status === 422 && e.fields?.api_key) return s.invalidKey
    if (e instanceof ApiError && e.status === 502) return s.network
    return e instanceof ApiError ? e.message : t.common.error
  }

  const doCheck = async () => {
    setBusy('check')
    setErr(null)
    try {
      const r = await verifyAISettings({ provider: 'anthropic', ...(key.trim() ? { api_key: key.trim() } : {}) })
      setCheck(r.ok)
      if (r.ok) void loadModels(key.trim() || undefined)
    } catch (e) {
      setCheck(false)
      setErr(explain(e))
    } finally {
      setBusy(null)
    }
  }

  const save = async () => {
    setBusy('save')
    setErr(null)
    try {
      const a = await putAISettings({ ...(fromEnv ? {} : { provider: 'anthropic' as const }), model: model.trim(), ...(key.trim() && !fromEnv ? { api_key: key.trim() } : {}) })
      setAi(a)
      setKey('')
      setCheck(null)
      showToast({ message: s.saved })
    } catch (e) {
      setErr(explain(e))
    } finally {
      setBusy(null)
    }
  }

  return (
    <Section id="set-ai" index={4} title={s.title} sub={s.sub} aside={status && <span className={`set-pill${ai?.configured && ai.provider !== 'fake' ? ' set-pill--ok' : ''}`}>{status}</span>}>
      {!ai ? (
        <Skeleton height={96} radius={10} />
      ) : (
        <form
          className="set-form"
          noValidate
          onSubmit={(e) => {
            e.preventDefault()
            void save()
          }}
        >
          {fromEnv ? (
            <p className="set-note">
              <Icon name="shield" size={14} /> {s.fromEnv}
            </p>
          ) : (
            <Field label={s.key} hint={s.keyHint} error={err ?? undefined}>
              <Input
                type="password"
                autoComplete="off"
                spellCheck={false}
                placeholder={hasKey ? '••••••••••••' : s.keyPh}
                value={key}
                onChange={(e) => {
                  setKey(e.target.value)
                  setCheck(null)
                  setErr(null)
                }}
              />
            </Field>
          )}
          <Field
            label={s.model}
            hint={!hasKey && !key.trim() ? s.modelNoKey : modelsState === 'loading' ? s.modelLoading : s.modelHint}
            error={modelsState === 'error' ? s.modelListError : undefined}
            aside={
              (hasKey || key.trim()) && modelsState !== 'loading' ? (
                <button type="button" className="set-link" onClick={() => void loadModels(key.trim() || undefined)}>
                  {s.modelReload}
                </button>
              ) : undefined
            }
          >
            <Select value={model} onChange={(e) => setModel(e.target.value)} options={modelOptions} disabled={!hasKey && !key.trim()} className="num" />
          </Field>
          {fromEnv && err && (
            <span className="ui-field__error" role="alert">
              {err}
            </span>
          )}
          <div className="set-foot">
            {check != null && (
              <span className={`set-check${check ? ' set-check--ok' : ''}`} role="status">
                <Icon name={check ? 'check' : 'alert'} size={14} />
                {check ? s.checkOk : s.checkBad}
              </span>
            )}
            <Button onClick={doCheck} loading={busy === 'check'} disabled={busy != null || (!key.trim() && !hasKey)}>
              {s.check}
            </Button>
            <Button type="submit" variant="primary" loading={busy === 'save'} disabled={busy != null || (!key.trim() && !hasKey)}>
              {s.save}
            </Button>
          </div>
        </form>
      )}
    </Section>
  )
}

function FamilySection() {
  const { t } = useI18n()
  const s = t.settings.family
  const [n, setN] = useState<number | null>(null)
  useEffect(() => {
    listMembers()
      .then((xs) => setN(xs.length))
      .catch(() => setN(null))
  }, [])
  return (
    <Section id="set-family" index={5} title={s.title} sub={n != null ? s.sub(n) : undefined}>
      <div>
        <Link className="ui-btn ui-btn--ghost" to="/family">
          <Icon name="users" size={15} />
          {s.open}
        </Link>
      </div>
    </Section>
  )
}
