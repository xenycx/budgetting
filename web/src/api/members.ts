// Household members (docs/api/setup-auth.md › Members). Any member may list; changes are admin only.
import { del, get, patch, post } from './client'

export type Role = 'ADMIN' | 'MEMBER'

export interface Member {
  email: string
  status: 'active' | 'invited'
  role?: Role
  name?: string
  avatar_url?: string
  user_id?: string
  invited_at?: string
  joined_at?: string
  /** The signed-in user's own row. */
  you?: boolean
}

export const listMembers = () => get<{ items: Member[] }>('/api/members').then((r) => r.items ?? [])
export const inviteMember = (email: string) => post<Member>('/api/members', { email })
export const removeMember = (email: string) => del<void>(`/api/members/${encodeURIComponent(email)}`)
export const setMemberRole = (email: string, role: Role) => patch<Member>(`/api/members/${encodeURIComponent(email)}`, { role })
