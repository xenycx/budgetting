// /family — household members with roles and status, invitations with a copyable WhatsApp/Viber
// message, role changes and removal (admin), and this month's shared spending per member.
import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { ApiError } from '../../api/client'
import { getMembersReport, type MembersReport } from '../../api/fx'
import { approveJoinRequest, declineJoinRequest, inviteMember, listJoinRequests, listMembers, removeMember, setJoinRequests, setMemberRole, type JoinRequests, type Member } from '../../api/members'
import { useSession } from '../../app/session'
import { AppShell } from '../../components'
import { Button, dayMonth, EmptyState, Glass, Icon, IconButton, Input, Modal, Money, Skeleton, showToast, Switch, useDismiss, usePreferences, type IconName } from '../../design'
import { useI18n } from '../../i18n'
import { useLedgerChanged } from '../income/hooks'
import { familyRows, initials, isEmail, label, rowActions, targetRole, type FamilyRow, type RowAction } from './model'
import { ShareModal } from './Share'
import './family.css'

export default function FamilyPage() {
  const { t } = useI18n()
  const f = t.family
  const { me, refresh } = useSession()
  const { prefs } = usePreferences()
  const cur = prefs.display_currency
  const [members, setMembers] = useState<Member[] | null>(null)
  const [report, setReport] = useState<MembersReport | null>(null)
  const [loadErr, setLoadErr] = useState(false)
  const [share, setShare] = useState<string | null>(null)
  const [confirm, setConfirm] = useState<{ action: 'remove' | 'cancel'; member: Member } | null>(null)
  const [busy, setBusy] = useState(false)

  useEffect(() => {
    document.title = `${f.title} · ${t.shell.brand}`
  }, [f.title, t.shell.brand])

  const load = useCallback(() => {
    setLoadErr(false)
    listMembers()
      .then(setMembers)
      .catch(() => setLoadErr(true))
  }, [])
  const loadReport = useCallback(() => {
    getMembersReport({ cur })
      .then(setReport)
      .catch(() => setReport(null))
  }, [cur])
  useEffect(load, [load])
  useEffect(loadReport, [loadReport])
  useLedgerChanged(loadReport)

  const isAdmin = me?.role === 'ADMIN'
  const rows = useMemo(() => (members ? familyRows(members, report?.items ?? []) : []), [members, report])
  const adminCount = members?.filter((m) => m.status === 'active' && m.role === 'ADMIN').length ?? 0
  const admins = rows.filter((r) => r.member.status === 'active' && r.member.role === 'ADMIN').map((r) => label(r.member))

  const act = async (row: FamilyRow, a: RowAction) => {
    const m = row.member
    if (a === 'share') return setShare(m.email)
    if (a === 'remove' || a === 'cancel') return setConfirm({ action: a, member: m })
    const role = targetRole(a)
    if (!role) return
    try {
      const updated = await setMemberRole(m.email, role)
      setMembers((xs) => (xs ?? []).map((x) => (x.email === m.email ? { ...x, ...updated, you: x.you } : x)))
      showToast({ message: f.roleChanged(label(m)) })
      if (m.you) await refresh()
    } catch (e) {
      showToast({ message: e instanceof ApiError && e.status === 409 ? f.lastAdmin : t.common.error, tone: 'over' })
    }
  }

  const doConfirm = async () => {
    if (!confirm) return
    const { member, action } = confirm
    setBusy(true)
    try {
      await removeMember(member.email)
      setMembers((xs) => (xs ?? []).filter((x) => x.email !== member.email))
      showToast({ message: action === 'cancel' ? f.cancelled(member.email) : f.removed(label(member)) })
      setConfirm(null)
      if (action === 'remove') loadReport()
    } catch (e) {
      showToast({ message: e instanceof ApiError && e.status === 409 ? f.lastAdmin : t.common.error, tone: 'over' })
    } finally {
      setBusy(false)
    }
  }

  return (
    <AppShell toolbar={<h1 className="pg-title">{f.title}</h1>}>
      <div className="fam">
        <div className="fam__main">
          <Glass as="section" pad="md" animateIn className="fam-card" aria-labelledby="fam-list-title">
            <header className="fam-card__head">
              <div>
                <h2 id="fam-list-title" className="fam-card__title">
                  {f.members}
                  {members && <span className="fam-count num">{members.length}</span>}
                </h2>
                <p className="fam-card__sub">{f.sub}</p>
              </div>
            </header>

            {members === null ? (
              loadErr ? (
                <div className="fam-load">
                  <span className="muted">{f.loadError}</span>
                  <Button size="sm" onClick={load}>
                    {t.common.retry}
                  </Button>
                </div>
              ) : (
                <div className="fam-list">
                  <Skeleton height={64} radius={12} />
                  <Skeleton height={64} radius={12} />
                </div>
              )
            ) : rows.length === 0 ? (
              <EmptyState compact icon="users" title={f.inviteTitle} body={f.inviteSub} />
            ) : (
              <ul className="fam-list" aria-label={f.members}>
                {rows.map((r) => (
                  <MemberRow key={r.member.email} row={r} cur={report?.currency ?? cur} actions={rowActions(r.member, { isAdmin, adminCount })} onAction={(a) => void act(r, a)} />
                ))}
              </ul>
            )}

            {isAdmin ? (
              <InviteForm
                onInvited={(m) => {
                  setMembers((xs) => [...(xs ?? []).filter((x) => x.email !== m.email), m])
                  setShare(m.email)
                }}
              />
            ) : (
              admins.length > 0 && (
                <p className="fam-note">
                  <Icon name="shield" size={14} />
                  {f.onlyAdmin(admins.join(', '))}
                </p>
              )
            )}
          </Glass>
        </div>

        <aside className="fam__side">
          {isAdmin && <JoinRequestsCard onApproved={(m) => setMembers((xs) => [...(xs ?? []).filter((x) => x.email !== m.email), m])} />}
          <SpendingCard report={report} />
          <Glass as="section" pad="md" animateIn index={2} className="fam-card" aria-labelledby="fam-how-title">
            <h2 id="fam-how-title" className="fam-card__title">
              {f.howTitle}
            </h2>
            <ol className="fam-how">
              {f.how.map((s, i) => (
                <li key={i}>
                  <span className="fam-how__n num">{i + 1}</span>
                  {s}
                </li>
              ))}
            </ol>
          </Glass>
        </aside>
      </div>

      <ShareModal email={share} onClose={() => setShare(null)} />
      <Modal
        open={!!confirm}
        onClose={() => setConfirm(null)}
        size="sm"
        title={confirm?.action === 'cancel' ? f.cancelTitle : f.removeTitle}
        description={confirm ? (confirm.action === 'cancel' ? f.cancelBody(confirm.member.email) : f.removeBody(label(confirm.member))) : undefined}
        footer={
          <>
            <Button onClick={() => setConfirm(null)}>{t.common.cancel}</Button>
            <Button variant="danger" icon="trash" loading={busy} onClick={doConfirm}>
              {confirm?.action === 'cancel' ? f.cancel : f.remove}
            </Button>
          </>
        }
      />
    </AppShell>
  )
}

const ACTION_ICON: Record<RowAction, IconName> = { makeAdmin: 'shield', makeMember: 'user', share: 'send', cancel: 'close', remove: 'trash' }

function MemberRow({ row, cur, actions, onAction }: { row: FamilyRow; cur: string; actions: RowAction[]; onAction: (a: RowAction) => void }) {
  const { t } = useI18n()
  const f = t.family
  const m = row.member
  const invited = m.status === 'invited'
  const date = !invited && m.joined_at ? f.joined(dayMonth(m.joined_at, t.shell)) : m.invited_at ? f.invitedOn(dayMonth(m.invited_at, t.shell)) : ''
  return (
    <li className={['fam-row', invited && 'fam-row--invited'].filter(Boolean).join(' ')}>
      <span className="fam-avatar" aria-hidden="true">
        {m.avatar_url ? <img src={m.avatar_url} alt="" referrerPolicy="no-referrer" /> : initials(m)}
      </span>
      <div className="fam-row__who">
        <div className="fam-row__name">
          <span className="fam-row__label">{label(m)}</span>
          {m.you && <span className="fam-you">{f.you}</span>}
        </div>
        <div className="fam-row__sub">
          {m.name && <span className="fam-row__email">{m.email}</span>}
          {date && <span className="dim">{date}</span>}
        </div>
      </div>
      <span className={['fam-tag', invited ? 'fam-tag--invited' : m.role === 'ADMIN' && 'fam-tag--admin'].filter(Boolean).join(' ')} title={invited ? undefined : f.roleHint[m.role ?? 'MEMBER']}>
        {invited ? f.waiting : f.roles[m.role ?? 'MEMBER']}
      </span>
      <div className="fam-row__spend">
        {row.spent_minor == null ? (
          <span className="dim">—</span>
        ) : (
          <>
            <Money minor={row.spent_minor} currency={cur} />
            <span className="fam-row__share" aria-hidden="true">
              <span style={{ width: `${Math.min(100, row.share_pct)}%` }} />
            </span>
            <span className="fam-row__count dim">{row.count ? f.entries(row.count) : f.noSpend}</span>
          </>
        )}
      </div>
      {actions.length > 0 ? <RowMenu name={label(m)} actions={actions} onAction={onAction} /> : <span className="fam-row__spacer" aria-hidden="true" />}
    </li>
  )
}

function RowMenu({ name, actions, onAction }: { name: string; actions: RowAction[]; onAction: (a: RowAction) => void }) {
  const { t } = useI18n()
  const f = t.family
  const [open, setOpen] = useState(false)
  const ref = useRef<HTMLDivElement>(null)
  useDismiss(ref, open, () => setOpen(false))
  return (
    <div className="fam-menu" ref={ref}>
      <IconButton icon="more" size="sm" label={`${f.actions}: ${name}`} aria-haspopup="menu" aria-expanded={open} onClick={() => setOpen((o) => !o)} />
      {open && (
        <div className="ui-menu glass-overlay pop-in" role="menu" aria-label={`${f.actions}: ${name}`}>
          {actions.map((a) => (
            <button
              key={a}
              type="button"
              role="menuitem"
              className={['ui-menu__item', (a === 'remove' || a === 'cancel') && 'fam-menu__danger'].filter(Boolean).join(' ')}
              onClick={() => {
                setOpen(false)
                onAction(a)
              }}
            >
              <Icon name={ACTION_ICON[a]} size={15} />
              {f[a]}
            </button>
          ))}
        </div>
      )}
    </div>
  )
}

function InviteForm({ onInvited }: { onInvited: (m: Member) => void }) {
  const { t } = useI18n()
  const f = t.family
  const [email, setEmail] = useState('')
  const [err, setErr] = useState<string | null>(null)
  const [adding, setAdding] = useState(false)

  const submit = async () => {
    const v = email.trim().toLowerCase()
    if (!isEmail(v)) return setErr(f.emailInvalid)
    setErr(null)
    setAdding(true)
    try {
      const m = await inviteMember(v)
      setEmail('')
      onInvited(m)
    } catch (e) {
      setErr(e instanceof ApiError && e.status === 409 ? f.emailExists : e instanceof ApiError && e.status === 422 ? f.emailInvalid : t.common.error)
    } finally {
      setAdding(false)
    }
  }

  return (
    <form
      className="fam-invite"
      noValidate
      onSubmit={(e) => {
        e.preventDefault()
        void submit()
      }}
    >
      <label htmlFor="fam-invite" className="fam-invite__label">
        {f.inviteTitle}
      </label>
      <p className="fam-card__sub">{f.inviteSub}</p>
      <div className="fam-invite__row">
        <Input
          id="fam-invite"
          type="email"
          inputMode="email"
          autoComplete="off"
          placeholder={f.emailPh}
          value={email}
          onChange={(e) => {
            setEmail(e.target.value)
            setErr(null)
          }}
          aria-invalid={err ? true : undefined}
          aria-describedby={err ? 'fam-invite-err' : undefined}
        />
        <Button type="submit" variant="primary" icon="plus" loading={adding} disabled={!email.trim()}>
          {f.invite}
        </Button>
      </div>
      {err && (
        <span id="fam-invite-err" className="ui-field__error" role="alert">
          <Icon name="alert" size={13} strokeWidth={2} />
          {err}
        </span>
      )}
    </form>
  )
}

function SpendingCard({ report }: { report: MembersReport | null }) {
  const { t } = useI18n()
  const f = t.family
  const items = report?.items ?? []
  return (
    <Glass as="section" pad="md" animateIn index={1} className="fam-card" aria-labelledby="fam-spend-title">
      <div>
        <h2 id="fam-spend-title" className="fam-card__title">
          {f.spendTitle}
        </h2>
        <p className="fam-card__sub">{f.spendSub}</p>
      </div>
      {!report ? (
        <Skeleton height={96} radius={10} />
      ) : (
        <>
          <div className="fam-total">
            <span className="muted">{f.total}</span>
            <Money minor={report.total_minor} currency={report.currency} size="md" />
          </div>
          <ul className="fam-bars">
            {items.map((it, i) => (
              <li key={it.user_id || it.email} className="fam-bar">
                <div className="fam-bar__top">
                  <span className="fam-bar__name">{it.name || it.email}</span>
                  <span className="num muted">{it.share_pct}%</span>
                  <Money minor={it.spent_minor} currency={report.currency} />
                </div>
                <span className="fam-bar__track" aria-hidden="true">
                  <span className={`fam-bar__fill s${(i % 6) + 1}`} style={{ width: `${Math.min(100, it.share_pct)}%` }} />
                </span>
              </li>
            ))}
          </ul>
        </>
      )}
    </Glass>
  )
}

/** Admin: whether strangers may ask to join, and the requests waiting for a decision. */
function JoinRequestsCard({ onApproved }: { onApproved: (m: Member) => void }) {
  const { t } = useI18n()
  const f = t.family.requests
  const [data, setData] = useState<JoinRequests | null>(null)
  const [busy, setBusy] = useState<string | null>(null)
  useEffect(() => {
    listJoinRequests()
      .then(setData)
      .catch(() => setData(null))
  }, [])
  const toggle = async (on: boolean) => {
    setBusy('toggle')
    try {
      setData(await setJoinRequests(on))
    } catch {
      showToast({ message: t.common.error, tone: 'over' })
    } finally {
      setBusy(null)
    }
  }
  const decide = async (email: string, approve: boolean) => {
    setBusy(email)
    try {
      if (approve) onApproved(await approveJoinRequest(email))
      else await declineJoinRequest(email)
      setData((d) => (d ? { ...d, items: d.items.filter((r) => r.email !== email) } : d))
      showToast({ message: approve ? f.approved(email) : f.declined(email) })
    } catch {
      showToast({ message: t.common.error, tone: 'over' })
    } finally {
      setBusy(null)
    }
  }
  return (
    <Glass as="section" pad="md" animateIn index={1} className="fam-card" aria-labelledby="fam-req-title">
      <h2 id="fam-req-title" className="fam-card__title">
        {f.title}
        {!!data?.items.length && <span className="fam-count num">{data.items.length}</span>}
      </h2>
      {!data ? (
        <Skeleton height={40} radius={10} />
      ) : (
        <>
          <Switch checked={data.allow_join_requests} onChange={(v) => void toggle(v)} disabled={busy === 'toggle'} label={f.allow} description={data.allow_join_requests ? f.onHint : f.offHint} />
          {data.allow_join_requests &&
            (data.items.length === 0 ? (
              <p className="fam-card__sub">{f.none}</p>
            ) : (
              <ul className="fam-reqs">
                {data.items.map((r) => (
                  <li key={r.email} className="fam-req">
                    <div className="fam-req__who">
                      <div className="fam-row__label">{r.name || r.email}</div>
                      <div className="fam-row__sub">
                        {r.name && <span className="fam-row__email">{r.email} · </span>}
                        <span className="num">{dayMonth(r.requested_at, t.shell)}</span>
                      </div>
                    </div>
                    <div className="fam-req__act">
                      <Button size="sm" onClick={() => void decide(r.email, false)} disabled={busy != null}>
                        {f.decline}
                      </Button>
                      <Button size="sm" variant="primary" icon="check" onClick={() => void decide(r.email, true)} loading={busy === r.email}>
                        {f.approve}
                      </Button>
                    </div>
                  </li>
                ))}
              </ul>
            ))}
        </>
      )}
    </Glass>
  )
}
