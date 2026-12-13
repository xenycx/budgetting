// Setup wizard (Setup.dc.html): 1 connect services → 2 sign in & invite → 3 preferences.
import { useCallback, useEffect, useState, type CSSProperties } from 'react'
import { Link } from 'react-router-dom'
import { ApiError } from '../../api/client'
import { credentialsBody, getSetupStatus, saveCredentials, verifyAI, verifyGoogle, type AIProvider, type SetupStatusFull } from '../../api/setup'
import { useSession } from '../../app/session'
import { Button, Icon, Input, Segmented, Spinner, ThemeProvider, ToastHost } from '../../design'
import { useI18n } from '../../i18n'
import { Brand, googleLoginHref, LanguageToggle } from '../login/PublicChrome'
import { HouseholdForm } from './HouseholdForm'
import { InviteList } from './InviteList'

type Step = 1 | 2 | 3

export function Wizard({ mode, initialStep, onFinished }: { mode: 'fresh' | 'admin'; initialStep: Step; onFinished?: () => void }) {
  const { t } = useI18n()
  const s = t.setup
  const [step, setStep] = useState<Step>(mode === 'admin' ? (initialStep === 2 ? 2 : 3) : initialStep === 2 ? 2 : 1)
  const [finished, setFinished] = useState(false)
  const [s1Progress, setS1Progress] = useState(0)

  const doneUpTo = mode === 'admin' ? 2 : step - 1 // steps ≤ doneUpTo are complete
  const progress = finished ? 100 : mode === 'admin' ? 67 : Math.round((step - 1) * 33.3 + (step === 1 ? s1Progress * 9 : 0))

  return (
    <ThemeProvider>
      <div className="app-bg su">
        <div className="su-shell glass su-rise">
          <aside className="su-aside">
            <div className="su-aside__top">
              <Brand />
              <LanguageToggle variant="inset" />
            </div>
            <div>
              <h1 className="su-title">{s.title}</h1>
              <p className="su-lead">{mode === 'admin' ? s.leadAdmin : s.lead}</p>
            </div>
            <ol className="su-steps" aria-label={s.stepsLabel}>
              {s.steps.map((st, i) => {
                const n = (i + 1) as Step
                const done = n <= doneUpTo || (n === 3 && finished)
                const now = n === step && !done
                return (
                  <li key={i} className="su-step" data-state={done ? 'done' : now ? 'now' : 'todo'} aria-current={now ? 'step' : undefined}>
                    <span className="su-step__dot num" aria-hidden="true">
                      {done ? <Icon name="check" size={12} strokeWidth={3} /> : n}
                    </span>
                    <div className="su-step__text">
                      <div className="su-step__name">
                        {st.name}
                        {done && <span className="sr-only"> · {s.done}</span>}
                      </div>
                      <div className="su-step__hint">{st.hint}</div>
                    </div>
                  </li>
                )
              })}
            </ol>
            <div className="su-progress">
              <div className="su-progress__row">
                <span>{s.progress}</span>
                <span className="num">{progress}%</span>
              </div>
              <div className="su-progress__track" role="progressbar" aria-label={s.progress} aria-valuemin={0} aria-valuemax={100} aria-valuenow={progress}>
                <div style={{ width: `${progress}%` }} />
              </div>
            </div>
          </aside>

          <section className="su-main">
            {step === 1 && <StepServices onDone={() => setStep(2)} onProgress={setS1Progress} />}
            {step === 2 && (mode === 'fresh' ? <StepSignIn onBack={() => setStep(1)} /> : <StepInvite onNext={() => setStep(3)} />)}
            {step === 3 && (
              <StepPrefs
                finished={finished}
                onBack={() => setStep(2)}
                onFinished={() => {
                  setFinished(true)
                  onFinished?.()
                }}
              />
            )}
          </section>
        </div>
        <ToastHost />
      </div>
    </ThemeProvider>
  )
}

function StepHead({ n, title, desc }: { n: number; title: string; desc: string }) {
  const { t } = useI18n()
  return (
    <div className="su-head">
      <div className="num su-head__n">{t.setup.stepOf(n)}</div>
      <h2 className="su-head__title">{title}</h2>
      <p className="su-head__desc">{desc}</p>
    </div>
  )
}

// ── Step 1: credentials ─────────────────────────────────────────────────
type CheckState = { state: 'idle' | 'busy' | 'ok' | 'fail'; message?: string }
const IDLE: CheckState = { state: 'idle' }

function StepServices({ onDone, onProgress }: { onDone: () => void; onProgress: (n: number) => void }) {
  const { t } = useI18n()
  const s = t.setup
  const [st, setSt] = useState<SetupStatusFull | null>(null)
  const [loadErr, setLoadErr] = useState(false)
  const [vals, setVals] = useState({ client_id: '', client_secret: '', api_key: '' })
  const [provider, setProvider] = useState<AIProvider>('anthropic')
  const [chk, setChk] = useState<{ client_id: CheckState; client_secret: CheckState; api_key: CheckState }>({ client_id: IDLE, client_secret: IDLE, api_key: IDLE })
  const [saving, setSaving] = useState(false)
  const [formErr, setFormErr] = useState<string | null>(null)
  const [copied, setCopied] = useState(false)

  const load = useCallback(() => {
    setLoadErr(false)
    getSetupStatus()
      .then((x) => {
        setSt(x)
        setProvider(x.ai.provider === 'fake' ? 'fake' : 'anthropic')
      })
      .catch(() => setLoadErr(true))
  }, [])
  useEffect(load, [load])

  const msg = (m?: string) => (m ? (s.fieldMsg[m] ?? m) : '')

  const runGoogle = async () => {
    if (!st) return
    setChk((c) => ({ ...c, client_id: { state: 'busy' }, client_secret: { state: 'busy' } }))
    try {
      const r = await verifyGoogle({ client_id: vals.client_id.trim() || undefined, client_secret: vals.client_secret.trim() || undefined })
      setChk((c) => ({
        ...c,
        client_id: { state: r.fields.client_id.ok ? 'ok' : 'fail', message: r.fields.client_id.message },
        client_secret: { state: r.fields.client_secret.ok ? 'ok' : 'fail', message: r.fields.client_secret.message },
      }))
      if (r.redirect_uri) setSt((x) => (x ? { ...x, google: { ...x.google, redirect_uri: r.redirect_uri } } : x))
    } catch (e) {
      const m = e instanceof ApiError && e.code === 'upstream' ? s.upstream : e instanceof ApiError ? e.message : t.common.error
      setChk((c) => ({ ...c, client_id: { state: 'fail', message: m }, client_secret: { state: 'fail', message: m } }))
    }
  }

  const runAI = async () => {
    setChk((c) => ({ ...c, api_key: { state: 'busy' } }))
    try {
      const r = await verifyAI({ provider, api_key: vals.api_key.trim() || undefined })
      setChk((c) => ({ ...c, api_key: { state: r.fields.api_key.ok ? 'ok' : 'fail', message: r.fields.api_key.message } }))
    } catch (e) {
      const m = e instanceof ApiError && e.code === 'upstream' ? s.upstream : e instanceof ApiError ? e.message : t.common.error
      setChk((c) => ({ ...c, api_key: { state: 'fail', message: m } }))
    }
  }

  const googleReady = !!st && (st.fake_google || (chk.client_id.state === 'ok' && chk.client_secret.state === 'ok') || (st.google.configured && !vals.client_id.trim() && !vals.client_secret.trim()))
  const aiReady = !!st && (provider === 'fake' || chk.api_key.state === 'ok' || (st.ai.configured && st.ai.provider === provider && !vals.api_key.trim()))
  const okCount = [googleReady ? 2 : [chk.client_id, chk.client_secret].filter((c) => c.state === 'ok').length, aiReady ? 1 : 0].reduce((a, b) => a + b, 0)
  useEffect(() => onProgress(okCount), [okCount, onProgress])

  const verifyAll = () => {
    if (st && !st.fake_google && !googleReady) void runGoogle()
    if (!aiReady || provider === 'anthropic') void runAI()
  }

  const next = async () => {
    if (!st || !googleReady || !aiReady) return
    setFormErr(null)
    const body = credentialsBody(st, { ...vals, provider })
    if (!body) return onDone()
    setSaving(true)
    try {
      setSt(await saveCredentials(body))
      onDone()
    } catch (e) {
      if (e instanceof ApiError && e.fields) {
        const f = e.fields
        setChk((c) => ({
          client_id: f['google.client_id'] ? { state: 'fail', message: f['google.client_id'] } : c.client_id,
          client_secret: f['google.client_secret'] ? { state: 'fail', message: f['google.client_secret'] } : c.client_secret,
          api_key: f['ai.api_key'] ? { state: 'fail', message: f['ai.api_key'] } : c.api_key,
        }))
      }
      setFormErr(e instanceof ApiError && e.code === 'setup_complete' ? null : s.saveFailed)
      if (e instanceof ApiError && e.code === 'setup_complete') window.location.assign('/login')
    } finally {
      setSaving(false)
    }
  }

  if (!st) {
    return (
      <div className="su-slide su-center">
        {loadErr ? (
          <div className="su-center__col">
            <p className="muted">{s.loadFailed}</p>
            <Button onClick={load}>{t.common.retry}</Button>
          </div>
        ) : (
          <Spinner size={20} label={t.app.loading} />
        )}
      </div>
    )
  }

  const googleOk = chk.client_id.state === 'ok' && chk.client_secret.state === 'ok'
  const copy = async () => {
    try {
      await navigator.clipboard.writeText(st.google.redirect_uri)
      setCopied(true)
      window.setTimeout(() => setCopied(false), 1600)
    } catch {
      /* clipboard blocked: the URI stays selectable */
    }
  }

  return (
    <div className="su-slide">
      <StepHead n={1} title={s.s1} desc={s.s1d} />

      {st.fake_google ? (
        <p className="su-note">
          <Icon name="info" size={15} />
          {s.fakeGoogle}
        </p>
      ) : (
        <>
          <CredField
            id="su-cid"
            label={s.fId}
            help={s.hId}
            value={vals.client_id}
            onChange={(v) => {
              setVals((x) => ({ ...x, client_id: v }))
              setChk((c) => ({ ...c, client_id: IDLE, client_secret: c.client_secret.state === 'busy' ? c.client_secret : IDLE }))
            }}
            source={st.google.client_id_source}
            placeholder="…apps.googleusercontent.com"
            check={chk.client_id}
            okLabel={s.verified}
            message={msg(chk.client_id.message)}
            onVerify={runGoogle}
          />
          <CredField
            id="su-secret"
            label={s.fSecret}
            help={s.hSecret}
            type="password"
            value={vals.client_secret}
            onChange={(v) => {
              setVals((x) => ({ ...x, client_secret: v }))
              setChk((c) => ({ ...c, client_secret: IDLE }))
            }}
            source={st.google.client_secret_source}
            placeholder="GOCSPX-…"
            check={chk.client_secret}
            okLabel={s.accepted}
            message={msg(chk.client_secret.message)}
            onVerify={runGoogle}
          />
          {st.google.redirect_uri && (
            <div className="su-redirect">
              <div className="su-redirect__label">{s.redirect}</div>
              <div className="su-redirect__row">
                <code className="num su-redirect__uri">{st.google.redirect_uri}</code>
                <Button size="sm" variant="subtle" icon={copied ? 'check' : 'paperclip'} onClick={copy}>
                  {copied ? s.copied : s.copy}
                </Button>
              </div>
              <div className="su-help">{s.redirectHint}</div>
            </div>
          )}
        </>
      )}

      <div className="su-field">
        <div className="su-field__label">{s.provider}</div>
        <Segmented<AIProvider>
          label={s.provider}
          variant="inset"
          block
          value={provider}
          onChange={(p) => {
            if (st.ai.provider_source === 'env') return
            setProvider(p)
            setChk((c) => ({ ...c, api_key: IDLE }))
          }}
          options={[
            { value: 'anthropic', label: s.providers.anthropic, disabled: st.ai.provider_source === 'env' && st.ai.provider !== 'anthropic' },
            { value: 'fake', label: s.providers.fake, disabled: st.ai.provider_source === 'env' && st.ai.provider !== 'fake' },
          ]}
        />
      </div>

      {provider === 'anthropic' ? (
        <CredField
          id="su-key"
          label={s.fKey}
          help={s.hKey}
          type="password"
          value={vals.api_key}
          onChange={(v) => {
            setVals((x) => ({ ...x, api_key: v }))
            setChk((c) => ({ ...c, api_key: IDLE }))
          }}
          source={st.ai.api_key_source}
          placeholder="sk-ant-…"
          check={chk.api_key}
          okLabel={s.verified}
          message={msg(chk.api_key.message)}
          onVerify={runAI}
        />
      ) : (
        <p className="su-note">
          <Icon name="info" size={15} />
          {s.fakeProvider}
        </p>
      )}

      {!st.fake_google && (
        <div className="su-scopes">
          <span>{s.scopes}</span>
          {['openid', 'email', 'profile', 'calendar.events'].map((sc) => (
            <span key={sc} className="num su-scope" data-ok={googleOk || undefined}>
              {googleOk && <Icon name="check" size={11} strokeWidth={3} />}
              {sc}
            </span>
          ))}
        </div>
      )}

      {formErr && (
        <p className="su-error" role="alert">
          <Icon name="alert" size={14} strokeWidth={2} />
          {formErr}
        </p>
      )}

      <div className="su-grow" />
      <div className="su-foot">
        <span className="su-enc">
          <LockIcon />
          {s.enc}
        </span>
        <div className="su-foot__btns">
          <Button onClick={verifyAll}>{s.verifyAll}</Button>
          <Button variant="primary" onClick={next} loading={saving} disabled={!googleReady || !aiReady}>
            {s.next}
          </Button>
        </div>
      </div>
    </div>
  )
}

function CredField({
  id,
  label,
  help,
  type = 'text',
  value,
  onChange,
  source,
  placeholder,
  check,
  okLabel,
  message,
  onVerify,
}: {
  id: string
  label: string
  help: string
  type?: 'text' | 'password'
  value: string
  onChange: (v: string) => void
  source: string
  placeholder: string
  check: CheckState
  okLabel: string
  message: string
  onVerify: () => void
}) {
  const { t } = useI18n()
  const s = t.setup
  const env = source === 'env'
  const saved = source === 'db'
  const pill = check.state === 'ok' ? okLabel : check.state === 'busy' ? s.checking : check.state === 'fail' ? s.failed : s.verify
  const describedBy = `${id}-help${check.state === 'fail' && message ? ` ${id}-err` : ''}`
  return (
    <div className="su-field">
      <div className="su-field__row">
        <label htmlFor={id} className="su-field__label">
          {label}
        </label>
        <button type="button" className="su-pill" data-state={check.state} onClick={onVerify} disabled={check.state === 'busy' || (!env && !saved && !value.trim())} aria-live="polite">
          {check.state === 'busy' ? <span className="su-pill__spin" aria-hidden="true" /> : check.state === 'ok' ? <Icon name="check" size={11} strokeWidth={3} /> : check.state === 'fail' ? <Icon name="alert" size={11} strokeWidth={2.4} /> : <span className="su-pill__dot" aria-hidden="true" />}
          {pill}
          <span className="sr-only"> · {label}</span>
        </button>
      </div>
      <Input
        id={id}
        mono
        type={type}
        value={env ? '' : value}
        onChange={(e) => onChange(e.target.value)}
        placeholder={env ? s.fromEnv : saved ? s.savedKeep : placeholder}
        disabled={env}
        autoComplete="off"
        spellCheck={false}
        aria-invalid={check.state === 'fail' || undefined}
        aria-describedby={describedBy}
      />
      {check.state === 'fail' && message && (
        <span id={`${id}-err`} className="ui-field__error">
          <Icon name="alert" size={13} strokeWidth={2} />
          {message}
        </span>
      )}
      <div id={`${id}-help`} className="su-help">
        {env && <span className="ui-tag su-envtag">{s.envLocked}</span>} {help}
      </div>
    </div>
  )
}

// ── Step 2 ───────────────────────────────────────────────────────────────
function StepSignIn({ onBack }: { onBack: () => void }) {
  const { t } = useI18n()
  const s = t.setup
  const [busy, setBusy] = useState(false)
  useEffect(() => {
    const onShow = () => setBusy(false)
    window.addEventListener('pageshow', onShow)
    return () => window.removeEventListener('pageshow', onShow)
  }, [])
  return (
    <div className="su-slide">
      <StepHead n={2} title={s.s2} desc={s.s2d} />
      <a className="ui-btn ui-btn--primary ui-btn--lg ui-btn--block su-sign" href={googleLoginHref('/setup?step=3')} onClick={() => setBusy(true)} aria-busy={busy || undefined}>
        {busy ? <Spinner size={14} /> : <Icon name="user" size={16} />}
        {busy ? s.signing : s.sign}
      </a>
      <div className="su-field">
        <label htmlFor="su-wl" className="su-field__label">
          {s.whitelist}
        </label>
        <div className="su-invite">
          <Input id="su-wl" placeholder={s.emailPh} disabled aria-describedby="su-wl-hint" />
          <Button disabled>{s.add}</Button>
        </div>
        <div id="su-wl-hint" className="su-help">
          {s.inviteAfter}
        </div>
      </div>
      <div className="su-grow" />
      <div className="su-foot su-foot--split">
        <Button onClick={onBack}>{s.back}</Button>
        <Button variant="primary" disabled>
          {s.next}
        </Button>
      </div>
    </div>
  )
}

function StepInvite({ onNext }: { onNext: () => void }) {
  const { t } = useI18n()
  const s = t.setup
  const { me } = useSession()
  return (
    <div className="su-slide">
      <StepHead n={2} title={s.s2} desc={s.s2d} />
      {me && (
        <div className="su-signed pop-in">
          <span className="su-signed__avatar" aria-hidden="true">
            {me.avatar_url ? <img src={me.avatar_url} alt="" referrerPolicy="no-referrer" /> : <Icon name="user" size={16} />}
          </span>
          <div className="su-signed__text">
            <div className="su-signed__email">{me.email}</div>
            <div className="su-help">{s.firstUser}</div>
          </div>
          <span className="num su-role">{me.role}</span>
        </div>
      )}
      <InviteList compact label={s.whitelist} />
      <div className="su-grow" />
      <div className="su-foot su-foot--end">
        <Button variant="primary" onClick={onNext}>
          {s.next}
        </Button>
      </div>
    </div>
  )
}

// ── Step 3 ───────────────────────────────────────────────────────────────
function StepPrefs({ finished, onBack, onFinished }: { finished: boolean; onBack: () => void; onFinished: () => void }) {
  const { t } = useI18n()
  const s = t.setup
  const { refresh } = useSession()
  return (
    <div className="su-slide">
      <StepHead n={3} title={s.s3} desc={s.s3d} />
      <HouseholdForm
        mode="wizard"
        onSaved={async () => {
          onFinished()
          await refresh()
        }}
        renderFooter={({ saving, submit }) => (
          <>
            <div className="su-grow" />
            {finished && (
              <div className="su-ready pop-in" role="status">
                <Icon name="check" size={16} strokeWidth={2.4} color="var(--good)" />
                <span>{s.ready}</span>
                <Link to="/" className="su-ready__link">
                  {s.open} →
                </Link>
              </div>
            )}
            <div className="su-foot su-foot--split">
              <Button onClick={onBack}>{s.back}</Button>
              <Button variant="primary" onClick={submit} loading={saving}>
                {s.finish}
              </Button>
            </div>
          </>
        )}
      />
    </div>
  )
}

function LockIcon({ style }: { style?: CSSProperties }) {
  return (
    <svg width="13" height="13" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" aria-hidden="true" style={style}>
      <rect x="5" y="11" width="14" height="10" rx="2" />
      <path d="M8 11V8a4 4 0 018 0v3" />
    </svg>
  )
}
