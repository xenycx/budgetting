// Household whitelist: invite by email, list members/invitations, remove (admin only).
import { useCallback, useEffect, useState } from 'react'
import { ApiError } from '../../api/client'
import { inviteMember, listMembers, removeMember, type Member } from '../../api/members'
import { useSession } from '../../app/session'
import { Button, dayMonth, EmptyState, Icon, IconButton, Input, Modal, Skeleton, showToast } from '../../design'
import { useI18n } from '../../i18n'

const EMAIL_RE = /^[^\s@<>()]+@[^\s@<>()]+\.[^\s@<>()]+$/

function initials(m: Member): string {
  return (
    (m.name || m.email)
      .split(/[\s@.]+/)
      .filter(Boolean)
      .slice(0, 2)
      .map((p) => p[0]?.toUpperCase())
      .join('') || '?'
  )
}

export function InviteList({ compact, label }: { compact?: boolean; label: string }) {
  const { t } = useI18n()
  const s = t.setup
  const { me } = useSession()
  const [items, setItems] = useState<Member[] | null>(null)
  const [loadErr, setLoadErr] = useState(false)
  const [email, setEmail] = useState('')
  const [err, setErr] = useState<string | null>(null)
  const [adding, setAdding] = useState(false)
  const [fresh, setFresh] = useState<string | null>(null)
  const [confirm, setConfirm] = useState<Member | null>(null)
  const [removing, setRemoving] = useState(false)

  const load = useCallback(() => {
    setLoadErr(false)
    listMembers()
      .then(setItems)
      .catch(() => setLoadErr(true))
  }, [])
  useEffect(load, [load])

  const add = async () => {
    const v = email.trim().toLowerCase()
    if (!EMAIL_RE.test(v)) {
      setErr(s.emailInvalid)
      return
    }
    setErr(null)
    setAdding(true)
    try {
      const m = await inviteMember(v)
      setItems((xs) => [...(xs ?? []).filter((x) => x.email !== m.email), m])
      setFresh(m.email)
      setEmail('')
      showToast({ message: s.inviteSent(m.email) })
    } catch (e) {
      setErr(e instanceof ApiError && e.status === 409 ? s.emailExists : e instanceof ApiError && e.status === 422 ? s.emailInvalid : t.common.error)
    } finally {
      setAdding(false)
    }
  }

  const doRemove = async () => {
    if (!confirm) return
    setRemoving(true)
    try {
      await removeMember(confirm.email)
      setItems((xs) => (xs ?? []).filter((x) => x.email !== confirm.email))
      showToast({ message: s.removed(confirm.email) })
      setConfirm(null)
    } catch {
      showToast({ message: t.common.error, tone: 'over' })
    } finally {
      setRemoving(false)
    }
  }

  return (
    <div className={compact ? 'su-field' : 'hh-members'}>
      <form
        className="su-field"
        onSubmit={(e) => {
          e.preventDefault()
          void add()
        }}
      >
        <label htmlFor="hh-invite" className="su-field__label">
          {label}
        </label>
        <div className="su-invite">
          <Input
            id="hh-invite"
            type="email"
            inputMode="email"
            autoComplete="off"
            placeholder={s.emailPh}
            value={email}
            onChange={(e) => {
              setEmail(e.target.value)
              setErr(null)
            }}
            aria-invalid={err ? true : undefined}
            aria-describedby={err ? 'hh-invite-err' : undefined}
          />
          <Button type="submit" variant={compact ? 'ghost' : 'primary'} icon="plus" loading={adding} disabled={!email.trim()}>
            {compact ? s.add : s.invite}
          </Button>
        </div>
        {err && (
          <span id="hh-invite-err" className="ui-field__error" role="alert">
            <Icon name="alert" size={13} strokeWidth={2} />
            {err}
          </span>
        )}
      </form>

      {items === null ? (
        loadErr ? (
          <div className="hh-load">
            <span className="muted">{s.loadFailed}</span>
            <Button size="sm" onClick={load}>
              {t.common.retry}
            </Button>
          </div>
        ) : (
          <div className="hh-list">
            <Skeleton height={52} radius={10} />
            <Skeleton height={52} radius={10} />
          </div>
        )
      ) : items.length === 0 ? (
        <EmptyState compact icon="users" title={s.empty} />
      ) : (
        <ul className="hh-list" aria-label={s.membersTitle}>
          {items.map((m) => {
            const self = me?.email === m.email
            const canRemove = !self && m.role !== 'ADMIN'
            const date = m.status === 'active' && m.joined_at ? s.joined(dayMonth(m.joined_at, t.shell)) : m.invited_at ? s.invitedOn(dayMonth(m.invited_at, t.shell)) : ''
            return (
              <li key={m.email} className={['hh-row', fresh === m.email && 'row-in'].filter(Boolean).join(' ')}>
                <span className="hh-avatar" aria-hidden="true">
                  {m.avatar_url ? <img src={m.avatar_url} alt="" referrerPolicy="no-referrer" /> : initials(m)}
                </span>
                <div className="hh-row__text">
                  <div className="hh-row__name">
                    {m.name || m.email}
                    {self && <span className="dim"> · {s.you}</span>}
                  </div>
                  <div className="hh-row__sub">
                    {m.name && <span>{m.email}</span>}
                    {date && <span className="dim">{date}</span>}
                  </div>
                </div>
                {m.status === 'invited' ? <span className="hh-tag hh-tag--invited">{s.invited}</span> : <span className={`num hh-tag${m.role === 'ADMIN' ? ' hh-tag--admin' : ''}`}>{m.role ?? 'MEMBER'}</span>}
                {canRemove ? <IconButton icon="trash" label={`${s.remove}: ${m.email}`} size="sm" onClick={() => setConfirm(m)} /> : <span className="hh-row__spacer" aria-hidden="true" />}
              </li>
            )
          })}
        </ul>
      )}

      <Modal
        open={!!confirm}
        onClose={() => setConfirm(null)}
        title={s.removeTitle}
        size="sm"
        description={confirm ? s.removeBody(confirm.email) : undefined}
        footer={
          <>
            <Button onClick={() => setConfirm(null)}>{t.common.cancel}</Button>
            <Button variant="danger" icon="trash" loading={removing} onClick={doRemove}>
              {s.remove}
            </Button>
          </>
        }
      />
    </div>
  )
}
