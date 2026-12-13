// Public home page at / for signed-out visitors: what Qisa is, features, three steps,
// screenshots, privacy and a "Sign in with Google" button. Signed-in users get the dashboard.
import { useEffect } from 'react'
import { Link, useSearchParams } from 'react-router-dom'
import { Icon, ThemeProvider, type IconName } from '../../design'
import { useI18n } from '../../i18n'
import { Brand, LanguageToggle } from '../login/PublicChrome'
import './landing.css'

const FEATURE_ICONS: IconName[] = ['wallet', 'chart', 'users', 'sparkle', 'calendar', 'income']
const REPO = 'https://github.com/xenycx/budgetting'

export function GoogleMark({ size = 18 }: { size?: number }) {
  return (
    <svg width={size} height={size} viewBox="0 0 48 48" aria-hidden="true">
      <path fill="#FFC107" d="M43.6 20.5H42V20H24v8h11.3C33.7 32.7 29.3 36 24 36c-6.6 0-12-5.4-12-12s5.4-12 12-12c3.1 0 5.8 1.2 7.9 3.1l5.7-5.7C34 6.1 29.3 4 24 4 12.9 4 4 12.9 4 24s8.9 20 20 20 20-8.9 20-20c0-1.3-.1-2.4-.4-3.5z" />
      <path fill="#FF3D00" d="M6.3 14.7l6.6 4.8C14.7 15.1 19 12 24 12c3.1 0 5.8 1.2 7.9 3.1l5.7-5.7C34 6.1 29.3 4 24 4 16.3 4 9.7 8.3 6.3 14.7z" />
      <path fill="#4CAF50" d="M24 44c5.2 0 9.9-2 13.4-5.2l-6.2-5.2C29.2 35.1 26.7 36 24 36c-5.3 0-9.7-3.3-11.3-8l-6.5 5C9.5 39.6 16.2 44 24 44z" />
      <path fill="#1976D2" d="M43.6 20.5H42V20H24v8h11.3c-.8 2.2-2.2 4.2-4.1 5.6l6.2 5.2C37 39.2 44 34 44 24c0-1.3-.1-2.4-.4-3.5z" />
    </svg>
  )
}

function GoogleButton({ label }: { label: string }) {
  return (
    <a className="lp-google" href="/auth/google/login">
      <GoogleMark />
      <span>{label}</span>
    </a>
  )
}

export default function LandingPage() {
  const { t, locale } = useI18n()
  const l = t.landing
  const [params] = useSearchParams()
  const invited = params.has('invited')

  useEffect(() => {
    document.title = l.pageTitle
  }, [l.pageTitle])

  const shot = (name: string) => `/landing/${name}${name.startsWith('dashboard') ? '-' + locale : ''}.webp`

  return (
    <ThemeProvider>
      <div className="app-bg lp">
        <header className="lp-top">
          <Brand />
          <nav className="lp-nav" aria-label={l.nav.how}>
            <a href="#how">{l.nav.how}</a>
            <a href="#features">{l.nav.features}</a>
            <a href="/privacy">{l.nav.privacy}</a>
          </nav>
          <div className="lp-top__right">
            <LanguageToggle />
            <Link className="lp-signin" to="/login">
              {l.signIn}
            </Link>
          </div>
        </header>

        <main>
          <section className="lp-hero">
            <div className="lp-hero__text in">
              <h1>{l.headline}</h1>
              <p className="lp-sub">{l.sub}</p>
              {invited && (
                <p className="lp-invited" role="status">
                  <Icon name="users" size={16} color="var(--accent)" />
                  <span>{l.invited}</span>
                </p>
              )}
              <div className="lp-ctas">
                <GoogleButton label={l.cta} />
                <a className="lp-link" href="#how">
                  {l.how} <span aria-hidden="true">→</span>
                </a>
              </div>
              <p className="lp-note">{l.note}</p>
            </div>
            <div className="lp-hero__shot in" style={{ ['--i' as string]: 2 }}>
              <img src={shot('dashboard')} alt={l.shots.home} width={1440} height={900} />
            </div>
          </section>

          <section className="lp-sec" id="features" aria-labelledby="lp-features">
            <h2 id="lp-features">{l.featuresTitle}</h2>
            <ul className="lp-feats">
              {l.features.map((f, i) => (
                <li key={i} className="glass lp-feat">
                  <span className="lp-ic" aria-hidden="true">
                    <Icon name={FEATURE_ICONS[i]} size={18} strokeWidth={1.7} />
                  </span>
                  <h3>{f.title}</h3>
                  <p>{f.body}</p>
                </li>
              ))}
            </ul>
          </section>

          <section className="lp-sec" id="how" aria-labelledby="lp-how">
            <h2 id="lp-how">{l.stepsTitle}</h2>
            <ol className="lp-steps">
              {l.steps.map((s, i) => (
                <li key={i} className="glass">
                  <span className="lp-num num" aria-hidden="true">
                    {i + 1}
                  </span>
                  <div>
                    <h3>{s.title}</h3>
                    <p>{s.body}</p>
                  </div>
                </li>
              ))}
            </ol>
          </section>

          <section className="lp-sec" aria-labelledby="lp-gallery">
            <h2 id="lp-gallery">{l.galleryTitle}</h2>
            <div className="lp-gal">
              {(
                [
                  ['dashboard', l.shots.home],
                  ['budgets', l.shots.budgets],
                  ['themes', l.shots.themes],
                ] as const
              ).map(([name, cap]) => (
                <figure key={name}>
                  <img src={shot(name)} alt={cap} loading="lazy" width={1440} height={900} />
                  <figcaption>{cap}</figcaption>
                </figure>
              ))}
            </div>
          </section>

          <section className="lp-sec">
            <div className="glass lp-priv">
              <span className="lp-ic" aria-hidden="true">
                <Icon name="shield" size={18} strokeWidth={1.7} />
              </span>
              <p>{l.privacy}</p>
              <a className="lp-link" href="/privacy">
                {l.privacyLink} <span aria-hidden="true">→</span>
              </a>
              <GoogleButton label={l.cta} />
            </div>
          </section>
        </main>

        <footer className="lp-foot">
          <span>{l.footer}</span>
          <span>
            <a href="/privacy">{l.privacyLink}</a> · <a href={REPO}>{l.source}</a>
          </span>
        </footer>
      </div>
    </ThemeProvider>
  )
}
