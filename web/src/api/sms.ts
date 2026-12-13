// SMS auto-import (docs/api/sms.md): a personal import key, the last messages, and a dry run.
import { del, get, post, put } from './client'
import type { Scope } from './ledger'

export interface SmsMessage {
  received_at: string
  status: 'imported' | 'ignored' | 'test' | 'failed'
  reason?: string
  /** What was understood, e.g. "$20.00 · CLAUDE.AI" (the SMS text itself is never stored). */
  summary: string
  transaction_id: string | null
}

export interface SmsStatus {
  enabled: boolean
  scope: Scope
  created_at: string | null
  last_used_at: string | null
  messages: SmsMessage[]
  /** Only in the answer to createSmsKey: shown once. */
  key?: string
}

export interface SmsPreview {
  ok: boolean
  reason?: string
  kind?: 'expense' | 'income'
  amount_minor?: number
  currency?: 'GEL' | 'USD' | 'EUR'
  merchant?: string
  category?: string
  /** Nothing is known about this merchant: the most used category was picked. */
  category_guessed?: boolean
  occurred_at: string | null
}

export const getSmsStatus = () => get<SmsStatus>('/api/sms')
export const createSmsKey = (scope: Scope) => post<SmsStatus>('/api/sms/key', { scope })
export const deleteSmsKey = () => del<void>('/api/sms/key')
export const setSmsScope = (scope: Scope) => put<SmsStatus>('/api/sms/settings', { scope })
export const previewSms = (text: string) => post<SmsPreview>('/api/sms/preview', { text })
/** The address the phone sends to. */
export const smsImportUrl = (origin: string) => `${origin}/api/sms/import`
