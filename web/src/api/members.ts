// Household whitelist (docs/api/setup-auth.md › Members). Admin only. Owner: A10.
import { del, get, post } from './client'

export interface Member {
  email: string
  status: 'active' | 'invited'
  role?: 'ADMIN' | 'MEMBER'
  name?: string
  avatar_url?: string
  user_id?: string
  invited_at?: string
  joined_at?: string
}

export const listMembers = () => get<{ items: Member[] }>('/api/members').then((r) => r.items ?? [])
export const inviteMember = (email: string) => post<Member>('/api/members', { email })
export const removeMember = (email: string) => del<void>(`/api/members/${encodeURIComponent(email)}`)
