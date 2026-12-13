// Thin fetch wrapper for the Go API (docs/CONVENTIONS.md).
// - Same-origin cookies carry the session.
// - Unsafe methods send X-CSRF-Token read from the `csrf_token` cookie.
// - Errors come back as { error: { code, message, fields? } } and are thrown as ApiError.

export interface ApiErrorBody {
  code: string
  message: string
  fields?: Record<string, string>
}

export class ApiError extends Error {
  status: number
  code: string
  fields?: Record<string, string>
  constructor(status: number, body: ApiErrorBody) {
    super(body.message)
    this.status = status
    this.code = body.code
    this.fields = body.fields
  }
}

export function csrfToken(): string {
  const m = document.cookie.match(/(?:^|;\s*)csrf_token=([^;]+)/)
  return m ? decodeURIComponent(m[1]) : ''
}

export async function api<T>(method: string, path: string, body?: unknown, init?: RequestInit): Promise<T> {
  const headers: Record<string, string> = { Accept: 'application/json' }
  let payload: BodyInit | undefined
  if (body instanceof FormData) {
    payload = body
  } else if (body !== undefined) {
    headers['Content-Type'] = 'application/json'
    payload = JSON.stringify(body)
  }
  if (!['GET', 'HEAD'].includes(method)) headers['X-CSRF-Token'] = csrfToken()
  const res = await fetch(path, { method, headers, body: payload, credentials: 'same-origin', ...init })
  if (res.status === 204) return undefined as T
  const text = await res.text()
  const data = text ? JSON.parse(text) : undefined
  if (!res.ok) {
    throw new ApiError(res.status, data?.error ?? { code: 'http_' + res.status, message: res.statusText })
  }
  return data as T
}

export const get = <T,>(p: string) => api<T>('GET', p)
export const post = <T,>(p: string, b?: unknown) => api<T>('POST', p, b)
export const put = <T,>(p: string, b?: unknown) => api<T>('PUT', p, b)
export const patch = <T,>(p: string, b?: unknown) => api<T>('PATCH', p, b)
export const del = <T,>(p: string) => api<T>('DELETE', p)
