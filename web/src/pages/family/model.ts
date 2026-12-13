// Family page logic: merge the member list with this month's household spending, decide which
// admin actions a row offers, and build the invite message and share links.
import type { MemberSpending } from '../../api/fx'
import type { Member, Role } from '../../api/members'

export interface FamilyRow {
  member: Member
  /** Household spending this period (null for pending invitations). */
  spent_minor: number | null
  count: number
  share_pct: number
}

/** Order: you, admins, members (by spending), then pending invitations. */
export function familyRows(members: Member[], spending: MemberSpending[]): FamilyRow[] {
  const byUser = new Map(spending.map((s) => [s.user_id, s]))
  const byEmail = new Map(spending.map((s) => [s.email.toLowerCase(), s]))
  const rows = members.map((m): FamilyRow => {
    if (m.status !== 'active') return { member: m, spent_minor: null, count: 0, share_pct: 0 }
    const s = (m.user_id && byUser.get(m.user_id)) || byEmail.get(m.email.toLowerCase())
    return { member: m, spent_minor: s?.spent_minor ?? 0, count: s?.count ?? 0, share_pct: s?.share_pct ?? 0 }
  })
  const rank = (r: FamilyRow) => (r.member.you ? 0 : r.member.status !== 'active' ? 3 : r.member.role === 'ADMIN' ? 1 : 2)
  return rows.sort((a, b) => rank(a) - rank(b) || (b.spent_minor ?? 0) - (a.spent_minor ?? 0) || label(a.member).localeCompare(label(b.member)))
}

export function label(m: Pick<Member, 'name' | 'email'>): string {
  return m.name?.trim() || m.email
}

export function initials(m: Pick<Member, 'name' | 'email'>): string {
  return (
    label(m)
      .split(/[\s@.]+/)
      .filter(Boolean)
      .slice(0, 2)
      .map((p) => p[0]?.toUpperCase())
      .join('') || '?'
  )
}

export type RowAction = 'makeAdmin' | 'makeMember' | 'share' | 'cancel' | 'remove'

/**
 * What an admin may do with a row. The server enforces the same rules (never zero admins,
 * you cannot remove yourself); hiding impossible actions keeps the menu honest.
 */
export function rowActions(m: Member, viewer: { isAdmin: boolean; adminCount: number }): RowAction[] {
  if (!viewer.isAdmin) return []
  if (m.status === 'invited') return ['share', 'cancel']
  const out: RowAction[] = []
  if (m.role === 'ADMIN') {
    if (viewer.adminCount > 1) out.push('makeMember')
  } else out.push('makeAdmin')
  if (!m.you && (m.role !== 'ADMIN' || viewer.adminCount > 1)) out.push('remove')
  return out
}

export function targetRole(a: RowAction): Role | null {
  return a === 'makeAdmin' ? 'ADMIN' : a === 'makeMember' ? 'MEMBER' : null
}

/** The page a new member should open: the landing page with a short "you're invited" note. */
export function inviteLink(origin: string): string {
  return origin.replace(/\/+$/, '') + '/?invited=1'
}

export function whatsappHref(message: string): string {
  return 'https://wa.me/?text=' + encodeURIComponent(message)
}

export function viberHref(message: string): string {
  return 'viber://forward?text=' + encodeURIComponent(message)
}

const EMAIL_RE = /^[^\s@<>()]+@[^\s@<>()]+\.[^\s@<>()]+$/
export function isEmail(v: string): boolean {
  return EMAIL_RE.test(v.trim())
}
