// Household members (docs/api/setup-auth.md › Members). Any member may list; changes are admin only.
import { del, get, patch, post, put } from './client'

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

// Join requests (admin): off by default; when on, an uninvited sign-in waits here for approval.
export interface JoinRequest {
  email: string
  name: string
  avatar_url: string
  requested_at: string
}
export interface JoinRequests {
  allow_join_requests: boolean
  items: JoinRequest[]
}
export const listJoinRequests = () => get<JoinRequests>('/api/join-requests')
export const setJoinRequests = (allow: boolean) => put<JoinRequests>('/api/join-requests/settings', { allow_join_requests: allow })
export const approveJoinRequest = (email: string) => post<Member>(`/api/join-requests/${encodeURIComponent(email)}/approve`)
export const declineJoinRequest = (email: string) => del<void>(`/api/join-requests/${encodeURIComponent(email)}`)
