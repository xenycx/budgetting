// Pure helpers owned by A10: SSE parsing, income FX maths + Tbilisi dates, setup credentials body.
import { describe, expect, it } from 'vitest'
import { readSSE, SSEParser, toAgentEvent, type AgentEvent } from './agent'
import { fromGelMinor, tbilisiToday, toGelMinor } from './income'
import { credentialsBody, type SetupStatusFull } from './setup'

function streamOf(chunks: Uint8Array[]): ReadableStream<Uint8Array> {
  return new ReadableStream({
    start(c) {
      chunks.forEach((x) => c.enqueue(x))
      c.close()
    },
  })
}

describe('SSEParser', () => {
  it('splits frames across pushes, skips comments, handles CRLF and multi-line data', () => {
    const p = new SSEParser()
    expect(p.push(': ping\n\nevent: delta\ndata: {"te')).toEqual([])
    expect(p.push('xt":"hi"}\r\n\r\nevent: done\ndata: {"a":1}\ndata: 2\n\n')).toEqual([
      { event: 'delta', data: '{"text":"hi"}' },
      { event: 'done', data: '{"a":1}\n2' },
    ])
  })

  it('maps frames to typed events and drops unknown / malformed ones', () => {
    expect(toAgentEvent({ event: 'delta', data: '{"text":"x"}' })).toEqual({ type: 'delta', text: 'x' })
    expect(toAgentEvent({ event: 'staged', data: '{}' })).toBeNull()
    expect(toAgentEvent({ event: 'nope', data: '{}' })).toBeNull()
    expect(toAgentEvent({ event: 'delta', data: 'not json' })).toBeNull()
    expect(toAgentEvent({ event: 'done', data: '{"stop_reason":"end_turn","group_id":"g1","staged":2}' })).toEqual({ type: 'done', stop_reason: 'end_turn', group_id: 'g1', staged: 2 })
  })

  it('readSSE keeps Georgian text intact when a character is split between chunks', async () => {
    const bytes = new TextEncoder().encode('event: delta\ndata: {"text":"გამარჯობა"}\n\nevent: done\ndata: {"staged":0}')
    // split in the middle of the first Georgian character (3-byte UTF-8)
    const cut = bytes.indexOf(0xe1) + 1
    const out: AgentEvent[] = []
    await readSSE(streamOf([bytes.slice(0, cut), bytes.slice(cut, cut + 4), bytes.slice(cut + 4)]), (e) => out.push(e))
    expect(out[0]).toEqual({ type: 'delta', text: 'გამარჯობა' })
    // the final frame without a trailing blank line is flushed at end of stream
    expect(out[1]).toMatchObject({ type: 'done', staged: 0 })
  })
})

describe('income helpers', () => {
  it('converts with half-even rounding in integer maths', () => {
    expect(toGelMinor(120000, 2_587_600)).toBe(310512) // 1,200.00 USD × 2.5876
    expect(toGelMinor(1, 500_000)).toBe(0) // 0.5 → even (0)
    expect(toGelMinor(3, 500_000)).toBe(2) // 1.5 → even (2)
    expect(toGelMinor(-3, 500_000)).toBe(-2)
    expect(fromGelMinor(310512, 2_587_600)).toBe(120000)
    expect(fromGelMinor(500, 0)).toBe(500)
    // larger than 2^53 intermediate product stays exact
    expect(toGelMinor(9_000_000_000_000, 2_587_600)).toBe(23_288_400_000_000)
  })

  it('tbilisiToday uses the Asia/Tbilisi calendar day (UTC+4)', () => {
    expect(tbilisiToday(new Date('2026-12-13T19:59:00Z'))).toBe('2026-12-13')
    expect(tbilisiToday(new Date('2026-12-13T20:01:00Z'))).toBe('2026-12-14')
  })
})

describe('credentialsBody', () => {
  const base = (): SetupStatusFull => ({
    needs_setup: true,
    household_configured: false,
    fake_google: false,
    google: { configured: false, source: '', client_id_source: '', client_secret_source: '', redirect_uri: 'http://localhost:8080/auth/google/callback' },
    ai: { configured: false, provider: '', source: '', provider_source: '', api_key_source: '', model: '' },
  })
  const v = { client_id: ' id.apps ', client_secret: 'sec', provider: 'anthropic' as const, api_key: 'key' }

  it('sends typed values, trimmed', () => {
    expect(credentialsBody(base(), v)).toEqual({ google: { client_id: 'id.apps', client_secret: 'sec' }, ai: { provider: 'anthropic', api_key: 'key' } })
  })

  it('never sends env-sourced fields, nor Google fields in fake mode', () => {
    const st = base()
    st.google.client_id_source = 'env'
    st.ai.api_key_source = 'env'
    expect(credentialsBody(st, v)).toEqual({ google: { client_secret: 'sec' }, ai: { provider: 'anthropic' } })
    st.fake_google = true
    expect(credentialsBody(st, v)?.google).toBeUndefined()
  })

  it('returns null when nothing changed', () => {
    const st = base()
    st.fake_google = true
    st.ai = { ...st.ai, configured: true, provider: 'fake', provider_source: 'env', api_key_source: 'env' }
    expect(credentialsBody(st, { ...v, provider: 'fake', api_key: '' })).toBeNull()
  })
})
