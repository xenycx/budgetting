import { describe, expect, it } from 'vitest'
import type { Member } from '../../api/members'
import { familyRows, initials, inviteLink, isEmail, rowActions, targetRole, viberHref, whatsappHref } from './model'

const admin: Member = { email: 'nino@example.com', status: 'active', role: 'ADMIN', name: 'Nino', user_id: 'u1', you: true }
const giorgi: Member = { email: 'giorgi@example.com', status: 'active', role: 'MEMBER', name: 'Giorgi', user_id: 'u2' }
const ana: Member = { email: 'ana@example.com', status: 'active', role: 'MEMBER', name: 'Ana', user_id: 'u3' }
const invited: Member = { email: 'dato@example.com', status: 'invited' }

describe('familyRows', () => {
  it('puts you first, then admins, members by spending, then invitations', () => {
    const rows = familyRows([invited, ana, giorgi, admin], [
      { user_id: 'u2', name: 'Giorgi', email: 'giorgi@example.com', avatar_url: '', spent_minor: 5000, count: 2, share_pct: 20 },
      { user_id: 'u3', name: 'Ana', email: 'ana@example.com', avatar_url: '', spent_minor: 15000, count: 5, share_pct: 60 },
      { user_id: 'u1', name: 'Nino', email: 'nino@example.com', avatar_url: '', spent_minor: 5000, count: 1, share_pct: 20 },
    ])
    expect(rows.map((r) => r.member.email)).toEqual(['nino@example.com', 'ana@example.com', 'giorgi@example.com', 'dato@example.com'])
    expect(rows[1]).toMatchObject({ spent_minor: 15000, count: 5, share_pct: 60 })
    expect(rows[3].spent_minor).toBeNull()
  })

  it('members with no spending show zero, matched by email when user_id is missing', () => {
    const rows = familyRows([{ ...giorgi, user_id: undefined }], [{ user_id: 'x', name: '', email: 'GIORGI@example.com', avatar_url: '', spent_minor: 700, count: 1, share_pct: 100 }])
    expect(rows[0].spent_minor).toBe(700)
    expect(familyRows([ana], [])[0]).toMatchObject({ spent_minor: 0, count: 0, share_pct: 0 })
  })
})

describe('rowActions', () => {
  it('non-admins get no actions', () => {
    expect(rowActions(giorgi, { isAdmin: false, adminCount: 1 })).toEqual([])
  })
  it('invitations can be re-shared or cancelled', () => {
    expect(rowActions(invited, { isAdmin: true, adminCount: 1 })).toEqual(['share', 'cancel'])
  })
  it('the only admin cannot step down or be removed', () => {
    expect(rowActions(admin, { isAdmin: true, adminCount: 1 })).toEqual([])
  })
  it('with two admins, you may step down but not remove yourself', () => {
    expect(rowActions(admin, { isAdmin: true, adminCount: 2 })).toEqual(['makeMember'])
    expect(rowActions({ ...giorgi, role: 'ADMIN' }, { isAdmin: true, adminCount: 2 })).toEqual(['makeMember', 'remove'])
  })
  it('members can be promoted or removed', () => {
    expect(rowActions(giorgi, { isAdmin: true, adminCount: 1 })).toEqual(['makeAdmin', 'remove'])
    expect(targetRole('makeAdmin')).toBe('ADMIN')
    expect(targetRole('makeMember')).toBe('MEMBER')
    expect(targetRole('remove')).toBeNull()
  })
})

describe('invite helpers', () => {
  it('builds the link and share URLs', () => {
    expect(inviteLink('https://budget.xenyc.ge/')).toBe('https://budget.xenyc.ge/?invited=1')
    expect(whatsappHref('გამარჯობა & hi')).toBe('https://wa.me/?text=%E1%83%92%E1%83%90%E1%83%9B%E1%83%90%E1%83%A0%E1%83%AF%E1%83%9D%E1%83%91%E1%83%90%20%26%20hi')
    expect(viberHref('a b')).toBe('viber://forward?text=a%20b')
  })
  it('validates emails and makes initials', () => {
    expect(isEmail(' ana@example.com ')).toBe(true)
    expect(isEmail('Ana <a@x.ge>')).toBe(false)
    expect(initials({ name: 'Nino Beridze', email: 'n@x.ge' })).toBe('NB')
    expect(initials({ email: 'giorgi@example.com' })).toBe('GE')
  })
})
