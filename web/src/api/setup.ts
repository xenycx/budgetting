// Setup wizard + household API (docs/api/setup-auth.md › Setup). Owner: A10.
import { get, post, put } from './client'
import type { Currency } from '../design/money'

/** Where a value comes from: env wins, db = saved (sealed) by the wizard, '' = not set. */
export type ValueSource = 'env' | 'db' | ''

/** Full GET /api/setup/status shape (session.tsx keeps a narrower copy for routing). */
export interface SetupStatusFull {
  needs_setup: boolean
  google: {
    configured: boolean
    source: ValueSource
    client_id_source: ValueSource
    client_secret_source: ValueSource
    redirect_uri: string
  }
  ai: {
    configured: boolean
    provider: string
    source: ValueSource
    provider_source: ValueSource
    api_key_source: ValueSource
    model: string
  }
  household_configured: boolean
  fake_google: boolean
}

export interface FieldCheck {
  ok: boolean
  message: string
}

export interface VerifyGoogleResult {
  ok: boolean
  fields: { client_id: FieldCheck; client_secret: FieldCheck }
  redirect_uri: string
}

export type AIProvider = 'anthropic' | 'fake'

export interface VerifyAIResult {
  ok: boolean
  provider: AIProvider
  fields: { api_key: FieldCheck }
}

export interface CredentialsInput {
  google?: { client_id?: string; client_secret?: string }
  ai?: { provider?: AIProvider; api_key?: string; model?: string }
}

export interface Household {
  primary_currency: Currency
  default_locale: 'ka' | 'en'
  opening_balance_minor: number
  opening_balance_at: string | null
  setup_completed_at: string | null
  configured: boolean
  updated_at: string
}

export interface HouseholdInput {
  primary_currency: Currency
  default_locale: 'ka' | 'en'
  opening_balance_minor: number
  opening_balance_at?: string
}

export const getSetupStatus = () => get<SetupStatusFull>('/api/setup/status')
/** Empty fields are filled server-side from the configured value (env or saved). */
export const verifyGoogle = (body: { client_id?: string; client_secret?: string }) => post<VerifyGoogleResult>('/api/setup/verify/google', body)
export const verifyAI = (body: { provider: AIProvider; api_key?: string }) => post<VerifyAIResult>('/api/setup/verify/ai', body)
/** Fields the environment provides must be omitted (409 otherwise). Returns the new status. */
export const saveCredentials = (body: CredentialsInput) => post<SetupStatusFull>('/api/setup/credentials', body)

export const getHousehold = () => get<Household>('/api/household')
export const putHousehold = (body: HouseholdInput) => put<Household>('/api/household', body)

/**
 * Builds the POST /api/setup/credentials body: env-provided fields are never sent, empty
 * inputs for already-saved values are left out, and an empty object is dropped.
 */
export function credentialsBody(
  st: SetupStatusFull,
  v: { client_id: string; client_secret: string; provider: AIProvider; api_key: string },
): CredentialsInput | null {
  const body: CredentialsInput = {}
  if (!st.fake_google) {
    const g: { client_id?: string; client_secret?: string } = {}
    if (st.google.client_id_source !== 'env' && v.client_id.trim()) g.client_id = v.client_id.trim()
    if (st.google.client_secret_source !== 'env' && v.client_secret.trim()) g.client_secret = v.client_secret.trim()
    if (g.client_id || g.client_secret) body.google = g
  }
  const ai: { provider?: AIProvider; api_key?: string } = {}
  const providerChanged = st.ai.provider_source !== 'env' && (v.provider !== st.ai.provider || !st.ai.configured)
  const keyTyped = st.ai.api_key_source !== 'env' && v.provider === 'anthropic' && v.api_key.trim() !== ''
  if (providerChanged || keyTyped) {
    if (st.ai.provider_source !== 'env') ai.provider = v.provider
    if (keyTyped) ai.api_key = v.api_key.trim()
    body.ai = ai
  }
  return body.google || body.ai ? body : null
}

// ── AI settings after setup (admin; docs/api/setup-auth.md › AI settings) ──
export interface AISettings {
  provider: AIProvider
  configured: boolean
  source: ValueSource
  model: string
  api_key_source: ValueSource
}

export const getAISettings = () => get<AISettings>('/api/settings/ai')
/** Omit `api_key` to keep the configured key; omit `provider` when the environment sets it. */
export const putAISettings = (body: { provider?: AIProvider; api_key?: string; model?: string }) => put<AISettings>('/api/settings/ai', body)
export const verifyAISettings = (body: { provider: AIProvider; api_key?: string }) => post<VerifyAIResult>('/api/settings/ai/verify', body)

export interface AIModelInfo {
  id: string
  display_name: string
  created_at?: string
}
/** Models the typed key (or the stored key when omitted) may use, newest first. */
export const listAIModels = (body: { api_key?: string } = {}) => post<{ items: AIModelInfo[] }>('/api/settings/ai/models', body).then((r) => r.items)
