// /login — states from Login.dc.html: idle → redirecting, signed in, not invited, no admin yet,
// plus the other ?error= codes from docs/api/setup-auth.md. Rendered outside AppShell.
import { useEffect, useState } from 'react'
import { Link, useSearchParams } from 'react-router-dom'
import { useSession } from '../../app/session'
import { Icon, Money, Spinner, ThemeProvider, ToastHost, useAnimatedNumber } from '../../design'
import { useI18n } from '../../i18n'
import { Brand, googleLoginHref, LanguageToggle, safeNext, ThemeDots } from './PublicChrome'
import './login.css'

const KNOWN_ERRORS = ['not_configured', 'state_mismatch', 'denied', 'email_unverified', 'oauth_failed'] as const

export default function LoginPage() {
  const { t } = useI18n()
  const l = t.login
  const { status, me, loading } = useSession()
  const [params] = useSearchParams()
  const error = params.get('error')
  const next = params.get('next')
  const [busy, setBusy] = useState(false)

  useEffect(() => {
    document.title = l.pageTitle
  }, [l.pageTitle])

  // Coming back with the browser's Back button restores the page from bfcache: leave "redirecting".
  useEffect(() => {
    const onShow = () => setBusy(false)
    window.addEventListener('pageshow', onShow)
    return () => window.removeEventListener('pageshow', onShow)
  }, [])

  const href = googleLoginHref(next)
  const state: 'loading' | 'noAdmin' | 'member' | 'denied' | 'form' =
    loading && !status ? 'loading' : status?.needs_setup ? 'noAdmin' : error === 'not_invited' || error === 'join_requested' ? 'denied' : me ? 'member' : 'form'
  const requested = error === 'join_requested'
  const errorMsg = error && error !== 'not_invited' && !requested ? ((KNOWN_ERRORS as readonly string[]).includes(error) ? l.errors[error as (typeof KNOWN_ERRORS)[number]] : l.errors.unknown) : null

  return (
    <ThemeProvider>
      <div className="app-bg lg">
        <header className="pub-top">
          <Brand />
          <div className="pub-top__right">
            <ThemeDots />
            <LanguageToggle />
          </div>
        </header>

        <main className="lg__main">
          <section className="lg__hero">
            <div className="lg-rise">
              <h2 className="lg__headline">{l.headline}</h2>
              <p className="lg__sub">{l.sub}</p>
            </div>
            <DemoCards />
            <ul className="lg__features">
              {l.features.map((f, i) => (
                <li key={i} className="lg-rise" style={{ animationDelay: `${0.3 + i * 0.1}s` }}>
                  <span className="lg__feat-icon" aria-hidden="true">
                    <Icon name={(['wallet', 'image', 'calendar'] as const)[i]} size={15} color="var(--accent)" strokeWidth={1.8} />
                  </span>
                  <span>{f}</span>
                </li>
              ))}
            </ul>
          </section>

          <section className="lg__side">
            <div className="glass lg-card lg-rise" style={{ animationDelay: '.1s' }} aria-busy={busy || undefined}>
              {busy && (
                <div className="lg-card__indet" aria-hidden="true">
                  <span />
                </div>
              )}

              {state === 'loading' && (
                <div className="lg-card__loading">
                  <Spinner size={20} label={t.app.loading} />
                </div>
              )}

              {state === 'form' && (
                <div className="lg-swap lg-card__body" key="form">
                  <div className="lg-card__head">
                    <h1 className="lg-card__title">{l.title}</h1>
                    <p className="lg-card__lead">{l.lead}</p>
                  </div>
                  {errorMsg && (
                    <p className="lg-card__error" role="alert">
                      <Icon name="alert" size={15} strokeWidth={2} />
                      {errorMsg}
                    </p>
                  )}
                  <GoogleButton href={href} busy={busy} onClick={() => setBusy(true)} label={busy ? l.redirecting : l.google} />
                  {status?.fake_google && <p className="lg-card__note dim">{l.fakeNote}</p>}
                  <div className="lg-scopes">
                    <div className="lg-scopes__head">{l.asks}</div>
                    {l.scopes.map((s, i) => (
                      <div key={i} className="lg-scopes__row">
                        <Icon name={(['user', 'calendar', 'minus'] as const)[i]} size={14} strokeWidth={2} color={i === 2 ? 'var(--dim)' : 'var(--muted)'} />
                        <div>
                          <div className="lg-scopes__title">{s.title}</div>
                          <div className="lg-scopes__why">{s.why}</div>
                        </div>
                      </div>
                    ))}
                  </div>
                  <div className="lg-card__legal">
                    <LockIcon />
                    {l.legal}
                  </div>
                </div>
              )}

              {state === 'member' && me && (
                <div className="lg-swap lg-card__body" key="member">
                  <div className="lg-who">
                    <span className="lg-who__avatar" aria-hidden="true">
                      {me.avatar_url ? <img src={me.avatar_url} alt="" referrerPolicy="no-referrer" /> : <Icon name="user" size={20} />}
                    </span>
                    <div className="lg-who__text">
                      <div className="lg-who__email">{me.email}</div>
                      <div className="lg-who__ok">
                        <Icon name="check" size={12} strokeWidth={3} />
                        {l.onList}
                      </div>
                    </div>
                    <span className="lg-role num">{me.role}</span>
                  </div>
                  <div className="lg-card__head">
                    <h1 className="lg-card__title">{l.welcome}</h1>
                    <p className="lg-card__lead">{l.welcomeSub}</p>
                  </div>
                  <Link to={safeNext(next) ?? '/'} className="ui-btn ui-btn--primary ui-btn--lg ui-btn--block lg-cta">
                    {l.open} <Icon name="arrow-right" size={16} />
                  </Link>
                  <a className="ui-btn ui-btn--subtle" href={href} onClick={() => setBusy(true)}>
                    {l.another}
                  </a>
                </div>
              )}

              {state === 'denied' && (
                <div className="lg-swap lg-card__body" key="denied">
                  <span className={`lg-badge ${requested ? 'lg-badge--warn' : 'lg-badge--over'}`} aria-hidden="true">
                    <Icon name={requested ? 'info' : 'alert'} size={20} strokeWidth={2} />
                  </span>
                  <div className="lg-card__head">
                    <h1 className={`lg-card__title ${requested ? 'lg-card__title--sm' : 'lg-card__title--over'}`}>{requested ? l.requested : l.denied}</h1>
                    <p className="lg-card__lead">{requested ? l.requestedSub : l.deniedSub}</p>
                  </div>
                  <a className="ui-btn ui-btn--primary ui-btn--lg ui-btn--block lg-cta" href={href} onClick={() => setBusy(true)}>
                    {busy ? <Spinner size={16} /> : null}
                    {busy ? l.redirecting : l.another}
                  </a>
                </div>
              )}

              {state === 'noAdmin' && (
                <div className="lg-swap lg-card__body" key="noadmin">
                  <span className="lg-badge lg-badge--warn" aria-hidden="true">
                    <Icon name="info" size={20} strokeWidth={2} />
                  </span>
                  <div className="lg-card__head">
                    <h1 className="lg-card__title lg-card__title--sm">{l.noAdmin}</h1>
                    <p className="lg-card__lead">{l.noAdminSub}</p>
                  </div>
                  <Link to="/setup" className="ui-btn ui-btn--primary ui-btn--lg ui-btn--block lg-cta">
                    {l.setup} <Icon name="arrow-right" size={16} />
                  </Link>
                </div>
              )}
            </div>
          </section>
        </main>
        <ToastHost />
      </div>
    </ThemeProvider>
  )
}

/**
 * Google sign-in button built to Google's identity branding rules (light theme: white fill,
 * #747775 1px stroke, #1F1F1F label, the standard four-colour "G" mark). A plain navigation, not XHR.
 */
function GoogleButton({ href, busy, onClick, label }: { href: string; busy: boolean; onClick: () => void; label: string }) {
  return (
    <a className="lg-google" href={href} onClick={onClick} aria-disabled={busy || undefined}>
      {busy ? (
        <span className="lg-google__spin" aria-hidden="true" />
      ) : (
        <svg width="18" height="18" viewBox="0 0 48 48" aria-hidden="true">
          <path fill="#EA4335" d="M24 9.5c3.54 0 6.71 1.22 9.21 3.6l6.85-6.85C35.9 2.38 30.47 0 24 0 14.62 0 6.51 5.38 2.56 13.22l7.98 6.19C12.43 13.72 17.74 9.5 24 9.5z" />
          <path fill="#4285F4" d="M46.98 24.55c0-1.57-.15-3.09-.38-4.55H24v9.02h12.94c-.58 2.96-2.26 5.48-4.78 7.18l7.73 6c4.51-4.18 7.09-10.36 7.09-17.65z" />
          <path fill="#FBBC05" d="M10.53 28.59c-.48-1.45-.76-2.99-.76-4.59s.27-3.14.76-4.59l-7.98-6.19C.92 16.46 0 20.12 0 24c0 3.88.92 7.54 2.56 10.78l7.97-6.19z" />
          <path fill="#34A853" d="M24 48c6.48 0 11.93-2.13 15.89-5.81l-7.73-6c-2.15 1.45-4.92 2.3-8.16 2.3-6.26 0-11.57-4.22-13.47-9.91l-7.98 6.19C6.51 42.62 14.62 48 24 48z" />
        </svg>
      )}
      <span>{label}</span>
    </a>
  )
}

function LockIcon() {
  return (
    <svg width="12" height="12" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" aria-hidden="true">
      <rect x="5" y="11" width="14" height="10" rx="2" />
      <path d="M8 11V8a4 4 0 018 0v3" />
    </svg>
  )
}

// Decorative preview cards (Login.dc.html): animated Safe-to-Spend figure, daily-spend sparkline, linked ticket.
const DEMO_DAYS = [3100, 4800, 2200, 6100, 3900, 2600, 7400, 3300, 2900, 5200, 4100, 2400, 6000]

function demoPaths() {
  const W = 224
  const H = 76
  const max = 8000
  const n = DEMO_DAYS.length
  const pts = DEMO_DAYS.map((v, i) => [Math.round(((i * W) / (n - 1)) * 10) / 10, Math.round((H - 4 - (v / max) * (H - 10)) * 10) / 10])
  const line = pts.map((p, i) => (i ? 'L' : 'M') + p[0] + ' ' + p[1]).join(' ')
  return { line, area: `${line} L${W} ${H} L0 ${H} Z` }
}

function DemoCards() {
  const { t } = useI18n()
  const d = t.login.demo
  const value = useAnimatedNumber(357260, { durationMs: 1400 })
  const { line, area } = demoPaths()
  return (
    <div className="lg-demo" aria-hidden="true">
      <div className="glass lg-demo__safe lg-fl1">
        <div className="lg-demo__label">{d.safe}</div>
        <Money minor={value} currency="GEL" size="lg" />
        <div className="lg-demo__bar">
          <span style={{ width: '72%', background: 'var(--accent)' }} />
          <span style={{ width: '26%', background: 'var(--warn)', opacity: 0.8 }} />
        </div>
      </div>
      <div className="glass lg-demo__spark lg-fl2">
        <div className="lg-demo__row">
          <span>{d.spend}</span>
          <span className="num">1–13</span>
        </div>
        <svg width="100%" height="76" viewBox="0 0 224 76" preserveAspectRatio="none">
          <path className="lg-fill" d={area} fill="var(--accent)" fillOpacity="0.12" />
          <path className="lg-draw" d={line} pathLength={100} fill="none" stroke="var(--accent)" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" />
          <line x1="0" y1="34" x2="224" y2="34" stroke="rgba(255,255,255,0.18)" strokeWidth="1" strokeDasharray="3 4" />
        </svg>
        <div className="lg-demo__hint">{d.allowance}</div>
      </div>
      <div className="glass lg-demo__ticket lg-fl3">
        <div className="lg-demo__tx">
          <div className="lg-demo__hint">TKT.ge</div>
          <Money minor={-6000} currency="GEL" size="inherit" className="lg-demo__amt" />
        </div>
        <svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="var(--accent)" strokeWidth="1.8" strokeLinecap="round" strokeLinejoin="round">
          <path d="M10 14a4 4 0 005.7 0l3-3a4 4 0 00-5.7-5.7l-1 1M14 10a4 4 0 00-5.7 0l-3 3a4 4 0 005.7 5.7l1-1" />
        </svg>
        <div className="lg-demo__event">
          <div className="lg-demo__cal">
            <div className="lg-demo__mon">{d.mon}</div>
            <div className="num">20</div>
          </div>
          <div className="lg-demo__ev-text">
            <div className="lg-demo__ev-title">{d.event}</div>
            <div className="num lg-demo__hint">20:00</div>
          </div>
        </div>
      </div>
    </div>
  )
}
