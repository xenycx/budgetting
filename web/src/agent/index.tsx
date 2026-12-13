// AI agent drawer (⌘K / Ctrl+K): chat over SSE, receipt/ticket image upload, staged actions as
// confirmation cards (single + group), inline + toast undo, calendar links. Main.dc.html › Agent.
// Contract used by AppShell: AgentDrawer({ open, onClose }) and useAgentHotkey(open).
import { useEffect, useLayoutEffect, useRef, useState, type ClipboardEvent, type DragEvent, type KeyboardEvent } from 'react'
import { AGENT_LIMITS, IMAGE_TYPES, type AgentAction, type Extracted } from '../api/agent'
import { categoryName } from '../api/ledger'
import { Button, dayMonth, Dots, Drawer, Icon, IconButton, Money, showToast, timeOf } from '../design'
import { useI18n } from '../i18n'
import { confirm, initAgent, reject, rejectOne, reset, send, stop, undo, useAgentState, type GroupUi, type Turn } from './store'
import './agent.css'

export function AgentDrawer({ open, onClose }: { open: boolean; onClose: () => void }) {
  const { t } = useI18n()
  const a = t.agent
  const st = useAgentState()
  const inputRef = useRef<HTMLTextAreaElement>(null)

  useEffect(() => {
    if (open) initAgent()
  }, [open])

  return (
    <Drawer
      open={open}
      onClose={onClose}
      title={a.title}
      padded={false}
      initialFocus={inputRef}
      headerExtra={
        <>
          <span className="num ag-tag">{a.tag}</span>
          {st.turns.length > 0 && <IconButton icon="plus" size="sm" label={a.newChat} onClick={reset} disabled={st.streaming} />}
        </>
      }
      footer={<Composer inputRef={inputRef} />}
    >
      <Conversation />
    </Drawer>
  )
}

/** Opens the agent on ⌘K / Ctrl+K. The only place this shortcut is bound (AppShell just calls it). */
export function useAgentHotkey(open: () => void) {
  const ref = useRef(open)
  ref.current = open
  useEffect(() => {
    const onKey = (e: globalThis.KeyboardEvent) => {
      if ((e.metaKey || e.ctrlKey) && !e.altKey && !e.shiftKey && e.key.toLowerCase() === 'k') {
        e.preventDefault()
        ref.current()
      }
    }
    window.addEventListener('keydown', onKey)
    return () => window.removeEventListener('keydown', onKey)
  }, [])
}

// ── Conversation ─────────────────────────────────────────────────────────
function Conversation() {
  const { t } = useI18n()
  const a = t.agent
  const st = useAgentState()
  const scroller = useRef<HTMLDivElement>(null)
  const stick = useRef(true)

  useLayoutEffect(() => {
    const el = scroller.current
    if (el && stick.current) el.scrollTop = el.scrollHeight
  })

  return (
    <div
      ref={scroller}
      className="ag-body"
      onScroll={(e) => {
        const el = e.currentTarget
        stick.current = el.scrollHeight - el.scrollTop - el.clientHeight < 80
      }}
    >
      {st.calendar && !st.calendar.connected && !st.calendar.fake && (
        <p className="ag-note">
          <Icon name="calendar" size={14} />
          <span>{a.calendarOff}</span>
          <a href="/auth/google/login?next=%2F">{a.reconnect}</a>
        </p>
      )}
      {st.turns.length === 0 ? (
        <div className="ag-intro fade-in">
          <span className="ag-intro__icon" aria-hidden="true">
            <Icon name="sparkle" size={18} />
          </span>
          <p>{a.intro}</p>
        </div>
      ) : (
        <ol className="ag-turns" aria-live="polite" aria-relevant="additions text">
          {st.turns.map((turn) => (
            <TurnView key={turn.id} turn={turn} />
          ))}
        </ol>
      )}
    </div>
  )
}

function TurnView({ turn }: { turn: Turn }) {
  const { t } = useI18n()
  const a = t.agent
  const st = useAgentState()
  if (turn.role === 'user') {
    return (
      <li className="ag-user pop-in">
        <span className="sr-only">{a.you}: </span>
        {!!turn.images?.length && (
          <div className="ag-user__imgs">
            {turn.images.map((img) => (
              <img key={img.url} src={img.url} alt={img.name} />
            ))}
          </div>
        )}
        {turn.text && <div className="ag-bubble ag-bubble--user">{turn.text}</div>}
      </li>
    )
  }
  const actions = (turn.actionIds ?? []).map((id) => st.actions[id]).filter(Boolean)
  const groups = Array.from(new Set(actions.map((x) => x.group_id)))
  const waiting = turn.streaming && !turn.text && !turn.tools?.length && !actions.length
  const hasImage = !!st.turns[st.turns.indexOf(turn) - 1]?.images?.length
  return (
    <li className="ag-assistant">
      <span className="sr-only">{a.assistant}: </span>
      {turn.restored && <div className="ag-hint">{a.restored}</div>}
      {turn.tools?.map((tool, i) => (
        <div key={i} className="ag-bubble ag-bubble--agent pop-in">
          <div className="num ag-tool" data-error={tool.is_error || undefined}>
            {tool.name} · {a.readonly}
          </div>
          {tool.result_summary}
        </div>
      ))}
      {waiting && (
        <div className="ag-thinking fade-in">
          <Dots /> {hasImage ? a.reading : a.thinking}
        </div>
      )}
      {turn.text && <div className="ag-bubble ag-bubble--agent">{turn.text}</div>}
      {turn.extracted && <ExtractedCard data={turn.extracted} />}
      {groups.map((g) => (
        <GroupBlock key={g} groupId={g} actions={actions.filter((x) => x.group_id === g).sort((x, y) => x.seq - y.seq)} />
      ))}
      {turn.error && (
        <p className="ag-error" role="alert">
          <Icon name="alert" size={14} strokeWidth={2} />
          {a.errors[turn.error] ?? a.errors.unknown}
        </p>
      )}
    </li>
  )
}

function ExtractedCard({ data }: { data: Extracted }) {
  const { t, locale } = useI18n()
  const a = t.agent
  const st = useAgentState()
  const cat = st.categories.find((c) => c.slug === data.category)
  const rows: [string, string, string?][] = [
    [a.ext.amount, `${data.amount_minor}`, ''],
    [a.ext.merchant, data.merchant],
    [a.ext.category, cat ? categoryName(cat, locale) : data.category],
    [a.ext.date, data.transaction_date],
    [a.ext.ticket, data.is_event_ticket ? a.ext.yes : a.ext.no, data.is_event_ticket ? 'good' : undefined],
  ]
  if (data.is_event_ticket) {
    if (data.event_title) rows.push([a.ext.event, data.event_title])
    if (data.event_start_date_time) rows.push([a.ext.start, data.event_start_date_time.replace('T', ' ').slice(0, 16)])
    if (data.event_end_date_time) rows.push([a.ext.end, data.event_end_date_time.replace('T', ' ').slice(0, 16)])
    if (data.location) rows.push([a.ext.location, data.location])
  }
  return (
    <div className="ag-extracted pop-in">
      <div className="ag-extracted__title">{a.extracted}</div>
      <dl className="num ag-extracted__grid">
        {rows.map(([k, v, tone], i) => (
          <div key={k} className="ag-extracted__row">
            <dt>{k}</dt>
            <dd data-tone={tone}>{i === 0 ? <Money minor={data.amount_minor} currency={data.currency} size="inherit" /> : v}</dd>
          </div>
        ))}
      </dl>
    </div>
  )
}

function fmtWhen(ts: string | undefined, t: ReturnType<typeof useI18n>['t'], withTime = true): string {
  if (!ts) return '—'
  const time = timeOf(ts)
  return `${dayMonth(ts, t.shell)} ${ts.slice(0, 4)}${withTime && time && time !== '00:00' ? ` · ${time}` : ''}`
}

function ActionCard({ action, groupPhase, link, canRejectOne }: { action: AgentAction; groupPhase: GroupUi['phase']; link?: string; canRejectOne: boolean }) {
  const { t, locale } = useI18n()
  const a = t.agent
  const st = useAgentState()
  const p = action.params
  const tool = action.tool === 'createTransaction' && p.kind === 'income' ? 'createIncome' : action.tool
  const title = a.tools[tool] ?? action.tool
  const isCal = action.tool.endsWith('CalendarEvent')
  const cat = p.category ? st.categories.find((c) => c.slug === p.category) : null
  const rows: [string, React.ReactNode][] = []
  if (!isCal) {
    if (p.transaction_id && action.tool !== 'createTransaction') rows.push([a.f.transaction, <span className="num ag-id">{p.transaction_id.slice(0, 8)}</span>])
    if (p.amount_minor != null) rows.push([a.f.amount, <Money minor={p.amount_minor} currency={p.currency ?? 'GEL'} size="inherit" />])
    if (p.category) rows.push([a.f.category, cat ? categoryName(cat, locale) : p.category])
    if (p.merchant) rows.push([a.f.merchant, p.merchant])
    if (p.note) rows.push([a.f.note, p.note])
    if (p.occurred_at) rows.push([a.f.date, fmtWhen(p.occurred_at, t)])
    if (p.scope) rows.push([a.f.scope, a.scopes[p.scope]])
  } else {
    if (p.event_id) rows.push([a.f.event, <span className="num ag-id">{p.event_id.slice(0, 10)}</span>])
    if (p.summary) rows.push([a.f.title, p.summary])
    if (p.start) rows.push([a.f.when, p.all_day ? `${fmtWhen(p.start, t, false)} · ${a.f.allDay}` : `${fmtWhen(p.start, t)}${p.end ? `–${timeOf(p.end)}` : ''}`])
    if (p.location) rows.push([a.f.where, p.location])
    if (p.link_transaction_ref) rows.push([a.f.link, a.f.linkExpense])
    else if (p.transaction_id) rows.push([a.f.link, <span className="num ag-id">{p.transaction_id.slice(0, 8)}</span>])
  }
  if (!rows.length || action.tool.startsWith('delete')) rows.push(['', locale === 'ka' ? action.summary_ka : action.summary_en])
  const stale = action.status !== 'staged' && action.status !== 'confirmed'
  return (
    <div className="ag-card" data-status={action.status}>
      <div className="ag-card__head">
        <span className="ag-card__title">{title}</span>
        <span className="ag-card__tags">
          {action.status !== 'staged' && <span className={`ag-status ag-status--${action.status}`}>{a.status[action.status] ?? action.status}</span>}
          <span className="num ag-card__tool" data-cal={isCal || undefined}>
            {action.tool}
          </span>
          {canRejectOne && action.status === 'staged' && groupPhase === 'idle' && (
            <IconButton icon="close" size="sm" label={`${a.reject}: ${title}`} onClick={() => void rejectOne(action.id, action.group_id)} />
          )}
        </span>
      </div>
      <dl className="ag-card__rows" data-stale={stale || undefined}>
        {rows.map(([k, v], i) => (
          <div key={i} className="ag-card__row">
            <dt>{k}</dt>
            <dd>{v}</dd>
          </div>
        ))}
      </dl>
      {action.status === 'failed' && action.error && <p className="ag-card__err">{action.error}</p>}
      {link && action.status === 'confirmed' && (
        <a className="ag-card__link" href={link} target="_blank" rel="noreferrer noopener">
          <Icon name="calendar" size={13} />
          {a.openCalendar}
          <Icon name="arrow-up" size={12} className="ag-ext" />
        </a>
      )}
    </div>
  )
}

function GroupBlock({ groupId, actions }: { groupId: string; actions: AgentAction[] }) {
  const { t } = useI18n()
  const a = t.agent
  const st = useAgentState()
  const ui = st.groups[groupId] ?? { phase: 'idle' as const }
  const staged = actions.filter((x) => x.status === 'staged')
  const anyConfirmed = actions.some((x) => x.status === 'confirmed')
  const allUndone = actions.length > 0 && actions.every((x) => x.status === 'undone' || x.status === 'rejected')

  const doUndo = async () => {
    try {
      await undo(groupId)
      showToast({ message: a.undone, tone: 'info' })
    } catch (e) {
      const code = (e as { code?: string }).code
      showToast({ message: a.errors[code ?? ''] ?? a.errors.unknown, tone: 'over' })
    }
  }

  const doConfirm = async () => {
    try {
      const { count, undoUntil } = await confirm(groupId)
      showToast({
        message: a.doneToast(count),
        durationMs: Math.max(1500, undoUntil - Date.now()),
        undo: async () => {
          try {
            await undo(groupId)
          } catch (e) {
            const code = (e as { code?: string }).code
            // The toast's own failure message is generic; say why instead.
            showToast({ message: a.errors[code ?? ''] ?? a.errors.unknown, tone: 'over' })
          }
        },
      })
    } catch {
      /* error shown inline from the store */
    }
  }

  let settled: string | null = null
  if (ui.phase === 'undone' || (allUndone && actions.some((x) => x.status === 'undone'))) settled = a.undone
  else if (ui.phase === 'rejected' || (actions.length > 0 && actions.every((x) => x.status === 'rejected'))) settled = a.rejected
  else if (ui.phase === 'closed' || (anyConfirmed && ui.phase !== 'undo')) settled = a.closed

  return (
    <div className="ag-group pop-in">
      {staged.length > 0 && ui.phase !== 'undo' && <div className="ag-group__msg">{a.staged(staged.length)}</div>}
      {actions.map((x) => (
        <ActionCard key={x.id} action={x} groupPhase={ui.phase} link={ui.links?.[x.id]} canRejectOne={actions.length > 1 && staged.length > 1} />
      ))}
      {staged.length > 0 && (ui.phase === 'idle' || ui.phase === 'busy') && (
        <div className="ag-group__btns">
          <Button onClick={() => void reject(groupId).catch(() => undefined)} disabled={ui.phase === 'busy'}>
            {staged.length > 1 ? a.rejectAll : a.reject}
          </Button>
          <Button variant="primary" icon="check" onClick={() => void doConfirm()} loading={ui.phase === 'busy'}>
            {staged.length > 1 ? a.confirmAll(staged.length) : a.confirm}
          </Button>
        </div>
      )}
      {ui.phase === 'undo' && ui.undoUntil && <UndoBar until={ui.undoUntil} onUndo={doUndo} />}
      {ui.error && ui.phase !== 'undo' && (
        <p className="ag-error" role="alert">
          <Icon name="alert" size={14} strokeWidth={2} />
          {a.errors[ui.error] ?? a.errors.unknown}
        </p>
      )}
      {settled && staged.length === 0 && <div className="ag-settled fade-in">{settled}</div>}
    </div>
  )
}

function UndoBar({ until, onUndo }: { until: number; onUndo: () => Promise<void> }) {
  const { t } = useI18n()
  const [busy, setBusy] = useState(false)
  const ms = Math.max(0, until - Date.now())
  return (
    <div className="ag-undo pop-in" role="status">
      <div className="ag-undo__row">
        <Icon name="check" size={16} strokeWidth={2.2} color="var(--good)" />
        <span>{t.agent.doneMsg}</span>
        <Button
          size="sm"
          icon="undo"
          loading={busy}
          onClick={async () => {
            setBusy(true)
            await onUndo()
            setBusy(false)
          }}
        >
          {t.agent.undo}
        </Button>
      </div>
      <div className="ag-undo__bar" style={{ animationDuration: `${ms}ms` }} />
    </div>
  )
}

// ── Composer ─────────────────────────────────────────────────────────────
function Composer({ inputRef }: { inputRef: React.RefObject<HTMLTextAreaElement | null> }) {
  const { t, locale } = useI18n()
  const a = t.agent
  const st = useAgentState()
  const [text, setText] = useState('')
  const [files, setFiles] = useState<{ file: File; url: string }[]>([])
  const [err, setErr] = useState<string | null>(null)
  const [drag, setDrag] = useState(false)
  const fileRef = useRef<HTMLInputElement>(null)

  useEffect(() => () => files.forEach((f) => URL.revokeObjectURL(f.url)), []) // eslint-disable-line react-hooks/exhaustive-deps

  // autosize
  useLayoutEffect(() => {
    const el = inputRef.current
    if (!el) return
    el.style.height = 'auto'
    el.style.height = `${Math.min(el.scrollHeight, 140)}px`
  }, [text, inputRef])

  const add = (list: FileList | File[]) => {
    const incoming = Array.from(list)
    const ok: { file: File; url: string }[] = []
    let msg: string | null = null
    for (const f of incoming) {
      if (f.type === 'application/pdf' || /\.pdf$/i.test(f.name)) msg = a.pdf
      else if (!(IMAGE_TYPES as readonly string[]).includes(f.type)) msg = a.badType(f.name)
      else if (f.size > AGENT_LIMITS.imageBytes) msg = a.tooBig(f.name)
      else ok.push({ file: f, url: URL.createObjectURL(f) })
    }
    const room = AGENT_LIMITS.images - files.length
    if (ok.length > room) {
      ok.slice(room).forEach((x) => URL.revokeObjectURL(x.url))
      msg = a.tooMany
    }
    setFiles((xs) => [...xs, ...ok.slice(0, Math.max(0, room))])
    setErr(msg)
  }

  const submit = (override?: string) => {
    const body = (override ?? text).trim()
    if (st.streaming || (!body && !files.length)) return
    if (body.length > AGENT_LIMITS.text) {
      setErr(a.tooLong)
      return
    }
    const imgs = files.map((f) => f.file)
    files.forEach((f) => URL.revokeObjectURL(f.url))
    setFiles([])
    setText('')
    setErr(null)
    void send(body, imgs, locale)
    inputRef.current?.focus()
  }

  const onKey = (e: KeyboardEvent<HTMLTextAreaElement>) => {
    if (e.key === 'Enter' && !e.shiftKey && !e.nativeEvent.isComposing) {
      e.preventDefault()
      submit()
    }
  }
  const onPaste = (e: ClipboardEvent<HTMLTextAreaElement>) => {
    const imgs = Array.from(e.clipboardData.files)
    if (imgs.length) {
      e.preventDefault()
      add(imgs)
    }
  }
  const onDrop = (e: DragEvent) => {
    e.preventDefault()
    setDrag(false)
    if (e.dataTransfer.files.length) add(e.dataTransfer.files)
  }

  return (
    <div
      className="ag-compose"
      data-drag={drag || undefined}
      onDragOver={(e) => {
        if (Array.from(e.dataTransfer.types).includes('Files')) {
          e.preventDefault()
          setDrag(true)
        }
      }}
      onDragLeave={() => setDrag(false)}
      onDrop={onDrop}
    >
      {drag && <div className="ag-drop">{a.dropHere}</div>}
      <div className="ag-suggs">
        {a.suggestions.map((s) => (
          <button key={s} type="button" className="ag-sugg" onClick={() => submit(s)} disabled={st.streaming}>
            {s}
          </button>
        ))}
      </div>
      {files.length > 0 && (
        <ul className="ag-thumbs">
          {files.map((f, i) => (
            <li key={f.url}>
              <img src={f.url} alt={f.file.name} />
              <button
                type="button"
                className="ag-thumbs__x"
                aria-label={a.removeImage(f.file.name)}
                onClick={() => {
                  URL.revokeObjectURL(f.url)
                  setFiles((xs) => xs.filter((_, j) => j !== i))
                }}
              >
                <Icon name="close" size={11} strokeWidth={2.4} />
              </button>
            </li>
          ))}
        </ul>
      )}
      {err && (
        <p className="ag-error ag-error--compose" role="alert">
          <Icon name="alert" size={13} strokeWidth={2} />
          {err}
        </p>
      )}
      <form
        className="ag-input"
        onSubmit={(e) => {
          e.preventDefault()
          submit()
        }}
      >
        <IconButton icon="paperclip" label={a.attach} onClick={() => fileRef.current?.click()} />
        <input
          ref={fileRef}
          type="file"
          hidden
          multiple
          accept="image/jpeg,image/png,image/webp,image/gif,application/pdf"
          onChange={(e) => {
            if (e.target.files) add(e.target.files)
            e.target.value = ''
          }}
        />
        <textarea
          ref={inputRef}
          rows={1}
          className="ag-input__text"
          aria-label={a.inputLabel}
          placeholder={a.place}
          value={text}
          maxLength={AGENT_LIMITS.text + 100}
          onChange={(e) => setText(e.target.value)}
          onKeyDown={onKey}
          onPaste={onPaste}
        />
        {st.streaming ? (
          <IconButton icon="close" variant="ghost" label={a.stop} onClick={stop} />
        ) : (
          <IconButton type="submit" icon="arrow-up" variant="primary" label={a.send} disabled={!text.trim() && !files.length} />
        )}
      </form>
    </div>
  )
}
