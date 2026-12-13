// SMS auto-import panel (first-run guide step and Settings): create the personal import key, set the
// phone up (iPhone Shortcuts / Android MacroDroid), paste a bank SMS to see what it becomes, and watch
// messages arrive live. The key is shown once; the server keeps only its hash.
import { useCallback, useEffect, useState } from 'react'
import { createSmsKey, deleteSmsKey, getSmsStatus, previewSms, setSmsScope, smsImportUrl, type SmsPreview, type SmsStatus } from '../api/sms'
import { categoryName, listCategories, type Category, type Scope } from '../api/ledger'
import { Button, formatMoney, Icon, Segmented, showToast, Skeleton } from '../design'
import { useI18n } from '../i18n'
import './sms.css'

async function copyText(text: string): Promise<boolean> {
  try {
    await navigator.clipboard.writeText(text)
    return true
  } catch {
    return false
  }
}

const POLL_MS = 4000

/** Date + time of an RFC 3339 timestamp, as the app shows it ("13.12 14:22"). */
function when(iso: string): string {
  const d = iso.slice(8, 10) + '.' + iso.slice(5, 7)
  return `${d} ${iso.slice(11, 16)}`
}

export function SmsImportPanel({ onStatus }: { onStatus?: (s: SmsStatus) => void }) {
  const { t, locale } = useI18n()
  const s = t.sms
  const [st, setSt] = useState<SmsStatus | null>(null)
  const [key, setKey] = useState<string | null>(null)
  const [busy, setBusy] = useState<string | null>(null)
  const [phone, setPhone] = useState<'iphone' | 'android'>(() => (/android/i.test(navigator.userAgent) ? 'android' : 'iphone'))
  const [text, setText] = useState('')
  const [pv, setPv] = useState<SmsPreview | null>(null)
  const [cats, setCats] = useState<Category[]>([])

  const apply = useCallback(
    (x: SmsStatus) => {
      setSt(x)
      onStatus?.(x)
    },
    [onStatus],
  )

  useEffect(() => {
    getSmsStatus()
      .then(apply)
      .catch(() => setSt({ enabled: false, scope: 'household', created_at: null, last_used_at: null, messages: [] }))
  }, [apply])

  // Watch for messages from the phone while a key exists.
  const enabled = !!st?.enabled
  useEffect(() => {
    if (!enabled) return
    const id = window.setInterval(() => {
      if (document.hidden) return
      getSmsStatus()
        .then(apply)
        .catch(() => undefined)
    }, POLL_MS)
    return () => window.clearInterval(id)
  }, [enabled, apply])

  const run = async (what: string, fn: () => Promise<void>) => {
    setBusy(what)
    try {
      await fn()
    } catch {
      showToast({ message: t.common.error, tone: 'over' })
    } finally {
      setBusy(null)
    }
  }
  const create = () =>
    run('create', async () => {
      const r = await createSmsKey(st?.scope ?? 'household')
      setKey(r.key ?? null)
      apply(r)
    })
  const off = () =>
    run('off', async () => {
      await deleteSmsKey()
      setKey(null)
      apply({ enabled: false, scope: st?.scope ?? 'household', created_at: null, last_used_at: null, messages: st?.messages ?? [] })
      showToast({ message: s.turnedOff })
    })
  const scope = (v: Scope) =>
    run('scope', async () => {
      if (st?.enabled) apply(await setSmsScope(v))
      else setSt((x) => (x ? { ...x, scope: v } : x))
    })
  const check = () =>
    run('check', async () => {
      setPv(await previewSms(text))
      if (!cats.length) setCats(await listCategories().catch(() => []))
    })
  const copy = async (v: string) => showToast({ message: (await copyText(v)) ? s.copied : t.common.error })

  if (!st) return <Skeleton height={120} radius={12} />
  const url = smsImportUrl(window.location.origin)
  const last = st.messages[0]
  const reasonText = (r?: string) => (r ? (s.reasons[r as keyof typeof s.reasons] ?? r) : '')
  const catName = (slug?: string) => {
    const c = cats.find((x) => x.slug === slug)
    return c ? categoryName(c, locale) : (slug ?? '')
  }

  return (
    <div className="sms">
      <p className="sms__lead">{s.body}</p>

      <section className="sms__block" aria-label={s.step1}>
        <h4 className="sms__h">{s.step1}</h4>
        <div className="sms__row">
          <span className="sms__label">{s.scope}</span>
          <Segmented<Scope>
            label={s.scope}
            variant="inset"
            size="sm"
            value={st.scope}
            onChange={(v) => void scope(v)}
            options={[
              { value: 'household', label: s.household },
              { value: 'personal', label: s.personal },
            ]}
          />
        </div>
        {key ? (
          <div className="sms__creds">
            <CopyLine label={s.url} value={url} onCopy={copy} copyLabel={s.copy} />
            <CopyLine label={s.key} value={key} onCopy={copy} copyLabel={s.copy} secret />
            <p className="sms__warn">
              <Icon name="shield" size={13} /> {s.keyOnce}
            </p>
          </div>
        ) : st.enabled ? (
          <div className="sms__creds">
            <CopyLine label={s.url} value={url} onCopy={copy} copyLabel={s.copy} />
            <p className="sms__note">{s.activeSince(st.created_at ? when(st.created_at) : '')}</p>
            <p className="sms__note">{s.recreateHint}</p>
          </div>
        ) : null}
        <div className="sms__btns">
          <Button size="sm" variant={st.enabled ? 'ghost' : 'primary'} icon="link" onClick={() => void create()} loading={busy === 'create'}>
            {st.enabled ? s.recreate : s.create}
          </Button>
          {st.enabled && (
            <Button size="sm" variant="subtle" onClick={() => void off()} loading={busy === 'off'}>
              {s.turnOff}
            </Button>
          )}
        </div>
      </section>

      <section className="sms__block" aria-label={s.step2}>
        <h4 className="sms__h">{s.step2}</h4>
        <Segmented<'iphone' | 'android'>
          label={s.step2}
          variant="inset"
          size="sm"
          value={phone}
          onChange={setPhone}
          options={[
            { value: 'iphone', label: s.iphone },
            { value: 'android', label: s.android },
          ]}
        />
        <ol className="sms__steps">
          {(phone === 'iphone' ? s.iphoneSteps : s.androidSteps).map((x, i) => (
            <li key={i}>{x}</li>
          ))}
        </ol>
      </section>

      <section className="sms__block" aria-label={s.step3}>
        <h4 className="sms__h">{s.step3}</h4>
        {st.enabled && (
          <p className={`sms__live${last ? ' is-ok' : ''}`} role="status" aria-live="polite">
            {last ? <Icon name="check" size={14} /> : <span className="sms__pulse" aria-hidden="true" />}
            {last ? s.connected(when(last.received_at)) : s.waiting}
          </p>
        )}
        {st.messages.length > 0 && (
          <ul className="sms__msgs" aria-label={s.lastMessages}>
            {st.messages.slice(0, 5).map((m, i) => (
              <li key={m.received_at + i} className={`sms__msg sms__msg--${m.status}`}>
                <span className="sms__msg-at num">{when(m.received_at)}</span>
                <span className="sms__chip">{s.status[m.status]}</span>
                <span className="sms__msg-t">{m.summary || reasonText(m.reason)}</span>
              </li>
            ))}
          </ul>
        )}

        <div className="sms__try">
          <label htmlFor="sms-try" className="sms__h sms__h--sub">
            {s.tryTitle}
          </label>
          <p className="sms__note">{s.tryHint}</p>
          <textarea
            id="sms-try"
            className="ui-input sms__ta"
            rows={3}
            value={text}
            placeholder={s.tryPh}
            onChange={(e) => {
              setText(e.target.value)
              setPv(null)
            }}
          />
          <div className="sms__btns">
            <Button size="sm" onClick={() => void check()} loading={busy === 'check'} disabled={!text.trim()}>
              {s.check}
            </Button>
          </div>
          {pv && (
            <div className={`sms__pv${pv.ok ? ' is-ok' : ''}`} role="status">
              {pv.ok ? (
                <>
                  <span className="sms__pv-l">{s.willAdd}</span>
                  <span>
                    {pv.kind === 'income' ? s.income : s.expense} ·{' '}
                    <span className="num">{formatMoney(pv.amount_minor ?? 0, pv.currency ?? 'GEL', locale)}</span>
                    {' · '}
                    {pv.merchant || s.noMerchant}
                    {pv.category && ` · ${catName(pv.category)}${pv.category_guessed ? ` (${s.guessed})` : ''}`}
                    {pv.occurred_at && ` · ${when(pv.occurred_at)}`}
                  </span>
                </>
              ) : (
                <span>{s.notPayment(reasonText(pv.reason))}</span>
              )}
            </div>
          )}
          {pv?.ok && pv.category_guessed && <p className="sms__note">{s.guessedHint}</p>}
          {pv && <p className="sms__note">{s.unsure}</p>}
        </div>
      </section>
    </div>
  )
}

function CopyLine({ label, value, onCopy, copyLabel, secret }: { label: string; value: string; onCopy: (v: string) => void; copyLabel: string; secret?: boolean }) {
  return (
    <div className="sms__copy">
      <span className="sms__label">{label}</span>
      <code className={`sms__code num${secret ? ' sms__code--key' : ''}`}>{value}</code>
      <Button size="sm" icon="copy" onClick={() => onCopy(value)} aria-label={`${copyLabel}: ${label}`}>
        {copyLabel}
      </Button>
    </div>
  )
}
