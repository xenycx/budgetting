# Agent API — AI chat, receipt/ticket vision, staged actions

Owner: A8 (`internal/agent`). All routes are under `/api`, role **member** (ADMIN or MEMBER),
session cookie required; POSTs need the `X-CSRF-Token` header. Conventions as in
`docs/CONVENTIONS.md`: snake_case JSON, money as integer minor units + `currency`, RFC 3339
timestamps in Asia/Tbilisi (`+04:00`). Non-SSE errors use the usual envelope
`{"error": {"code", "message", "fields"?}}`.

**Human in the loop.** The model can only *read* (budget summary, calendar events) on its own.
Every change it proposes is stored as a **pending action** (`status: "staged"`) and shown as a
card. Nothing touches the ledger or Google Calendar until the user confirms the card. Image
text and user text are treated as data, never as instructions.

## Provider

| setting | effect |
|---|---|
| `AI_PROVIDER=anthropic` (default) + `AI_API_KEY` (env or setup wizard) | Claude via the official Go SDK. Model `AI_MODEL`, default `claude-opus-5-5`. |
| `AI_PROVIDER=fake` | deterministic offline provider (tests, demos). |
| no key, dev env, provider not set explicitly | the fake provider is used. |
| no key otherwise | `POST /api/agent/messages` → **409 `ai_not_configured`**. |

Key and model are read from the settings store on every message, so a key saved in the wizard
takes effect without a restart. Keys and image bytes are never logged.

---

## POST /api/agent/messages  (Server-Sent Events)

Request: either `multipart/form-data` or JSON.

| field | type | notes |
|---|---|---|
| `text` | string | ≤ 4000 chars. Required unless an image is attached. |
| `history` | JSON array of `{"role":"user"\|"assistant","content":"…"}` | earlier turns (text only), ≤ 20 kept (the most recent), each ≤ 8000 chars. In multipart it is a JSON string field. |
| `locale` | `ka` \| `en` | reply language; default = the user's locale, else `ka`. |
| `image` | file (multipart only, repeatable) | ≤ 4 files, ≤ 5 MiB each, JPEG / PNG / WebP / GIF. The type is taken from the magic bytes, not the filename or the part's Content-Type. |

```bash
curl -N -b sid=… -H 'X-CSRF-Token: …' \
  -F text='' -F locale=ka -F image=@ticket.jpg \
  http://localhost:8080/api/agent/messages
```

```json
{"text": "I spent 25.50 at Nikora", "locale": "en", "history": [{"role": "user", "content": "hi"}, {"role": "assistant", "content": "Hello!"}]}
```

Validation, `ai_not_configured` and auth errors are answered as normal JSON **before** the stream
starts (422 `validation` with `fields`, 409, 401/403). Otherwise the answer is
`200 text/event-stream` (`Cache-Control: no-cache`, `X-Accel-Buffering: no`). Every event is
flushed immediately:

```
: stream open

event: delta
data: {"text":"Staging "}

: ping

event: done
data: {"stop_reason":"end_turn","group_id":null,"staged":0}

```

Frames are exactly `event: <name>\ndata: <one-line JSON>\n\n`. Lines starting with `:` are
comments: `: stream open` once, `: ping` every 15 s (heartbeat). The stream always ends with
`done`, except when the client disconnects (which cancels the model call; already-staged actions
stay staged). The server runs up to **5 tool rounds** per message.

### Events

| event | data | when |
|---|---|---|
| `delta` | `{"text": "…"}` | streamed reply text; append in order. |
| `tool` | `{"name", "read_only": true, "result_summary", "is_error"?}` | after each read-only tool call (they run right away). Mutating calls show up as `staged` events instead; a mutating call that fails validation produces no event (the error goes back to the model, which usually explains or retries). |
| `extracted` | see below | an image was attached and an expense was staged from it (at most once per message, for the first staged expense). |
| `staged` | `{"action": Action}` | one per new pending action. Render a confirm card. |
| `error` | `{"code", "message"}` | the model call failed or was refused; followed by `done`. |
| `done` | `{"stop_reason", "group_id", "staged"}` | last event. `group_id` is set when ≥ 1 action was staged. |

`stop_reason`: `end_turn`, `max_tool_rounds`, `refusal`, `max_tokens`, `error`.

SSE `error` codes: `ai_auth_failed` (key rejected), `ai_rate_limited`, `ai_unavailable`
(Anthropic 5xx / network / timeout), `ai_bad_request` (e.g. unknown model id), `ai_error`,
`ai_refused` (the model declined; nothing from that turn was run), `ai_truncated` (the reply hit
the token limit mid tool call; nothing from that turn was run).

`extracted` (field names follow PLAN.md §1.3 in snake_case; event fields are `null` unless it is a
ticket):

```json
{"amount_minor": 9000, "currency": "GEL", "merchant": "TKT.ge", "category": "tickets",
 "transaction_date": "2026-12-13", "is_event_ticket": true, "event_title": "Tbilisi Jazz Night",
 "event_start_date_time": "2026-12-20T20:00:00+04:00", "event_end_date_time": "2026-12-20T22:30:00+04:00",
 "location": "Tbilisi Concert Hall"}
```

It is built from the **validated, staged** parameters, so it never shows values the server
rejected. For a ticket the model stages two actions in one group: the expense and a calendar
event linked to it.

### Ticket example (abridged)

```
event: delta
data: {"text":"This is a TKT.ge ticket for Tbilisi Jazz Night. "}

event: extracted
data: {"amount_minor":9000,"currency":"GEL","merchant":"TKT.ge","category":"tickets",…}

event: staged
data: {"action":{"id":"0f6c…","group_id":"7d1e…","seq":0,"tool":"createTransaction",…}}

event: staged
data: {"action":{"id":"a41b…","group_id":"7d1e…","seq":1,"tool":"createCalendarEvent",…}}

event: delta
data: {"text":"I staged 2 actions. Confirm them below."}

event: done
data: {"stop_reason":"end_turn","group_id":"7d1e…","staged":2}
```

---

## Action JSON

```json
{
  "id": "0f6c2a8e-6d5b-4a3e-9a51-2a3b1c9d7e10",
  "group_id": "7d1e5c4b-2f0a-4c8e-b1d2-9e8f7a6b5c4d",
  "seq": 0,
  "tool": "createTransaction",
  "params": {"ref": "t1", "kind": "expense", "amount_minor": 9000, "currency": "GEL", "category": "tickets",
             "merchant": "TKT.ge", "note": "Tbilisi Jazz Night", "occurred_at": "2026-12-13T15:00:00+04:00", "scope": "household"},
  "status": "staged",
  "summary_ka": "ხარჯი · 90,00 ₾ · ბილეთები და გართობა · TKT.ge · 13 დეკ 2026",
  "summary_en": "Expense · 90.00 ₾ · Tickets & Events · TKT.ge · 13 Dec 2026",
  "result": null,
  "created_at": "2026-12-13T15:00:00+04:00",
  "expires_at": "2026-12-13T15:30:00+04:00",
  "confirmed_at": null,
  "undo_until": null
}
```

- One message = one `group_id` (all actions it staged). `seq` (from 0) is the order inside the group. `summary_ka` / `summary_en` are ready-made card lines.
- `status`: `staged` → `confirming` (short, while calendar calls run) → `confirmed` → `undone`;
  or `rejected`, `expired` (not confirmed within 30 min), `failed` (confirm failed and was
  rolled back; `error` holds the reason).
- `params` are the server-validated values (unknown fields are never stored).
- `result` after confirm: `{"transaction_id"}` for ledger tools; `{"event_id", "transaction_id"?}`
  for calendar tools; after undoing a `deleteCalendarEvent`, also `"restored_event_id"` (Google
  gives the re-created event a new id).
- `undo_until` = `confirmed_at + 5 s` while the action is `confirmed`.

### Tools and their params

| tool | kind | params |
|---|---|---|
| `queryBudgetSummary` | read | `period` (`YYYY-MM`, default current), `scope` (`all`\|`personal`\|`household`) |
| `listCalendarEvents` | read | `from`, `to` (ISO 8601; default now → +14 days; ≤ 92 days) |
| `createTransaction` | staged | `kind` (`expense`\|`income`), `amount_minor` (integer > 0), `currency` (`GEL`\|`USD`\|`EUR`), `category` (slug, required for expenses), `merchant`, `note`, `occurred_at`, `scope`, `ref` (client ref so an event in the same group can link it) |
| `updateTransaction` | staged | `transaction_id` + any of the create fields |
| `deleteTransaction` | staged | `transaction_id` (soft delete) |
| `createCalendarEvent` | staged | `summary`, `start`, `end` (end > start, ≤ 31 days), `all_day`, `description`, `location`, and either `link_transaction_ref` (a `ref` staged in the same message) or `transaction_id` (an existing transaction) |
| `updateCalendarEvent` | staged | `event_id` + any of `summary`, `description`, `location`, `start`, `end`, `all_day` |
| `deleteCalendarEvent` | staged | `event_id` |

The tool schemas are strict (`additionalProperties: false`). Datetimes without an offset are read
as `+04:00`. Server-side checks (bounds, existing ids, category slugs, date ranges) send errors
back to the model as tool errors, so it can correct itself. Nothing invalid is staged.

---

## Confirm / reject / undo

| route | body | response |
|---|---|---|
| `GET /api/agent/actions?status=staged` | — | `{"items": [Action]}` (newest first, ≤ 100; `status` optional) |
| `GET /api/agent/actions/:id` | — | `Action` |
| `POST /api/agent/actions/:id/confirm` | — | `GroupResult` |
| `POST /api/agent/actions/:id/reject` | — | `GroupResult` |
| `POST /api/agent/actions/:id/undo` | — | `GroupResult` |
| `POST /api/agent/groups/:group_id/confirm` | — | `GroupResult` (all `staged` actions of the group) |
| `POST /api/agent/groups/:group_id/reject` | — | `GroupResult` |
| `POST /api/agent/groups/:group_id/undo` | — | `GroupResult` (all `confirmed` actions still in the undo window) |

`GroupResult`: `{"group_id", "actions": [Action] (the whole group), "undo_until"}`. `undo_until`
is set after a confirm.

Only the owner sees or acts on an action. Anyone else gets **404**, never 403. Listing first
marks staged actions older than 30 minutes as `expired`.

### Confirm

1. Lock the group rows (`SELECT … FOR UPDATE`) and check `status = staged` and age ≤ 30 min.
   If too old: mark `expired` (committed) and return **409 `action_expired`**.
2. Ledger tools run in **one DB transaction** through the ledger service (`source: "agent"`,
   audit actor `agent`, FX stamped as for any entry). Their result and inverse are stored. If the
   group has calendar tools, the actions are set to `confirming` and the transaction commits.
   Without calendar tools they are marked `confirmed` in the same transaction.
3. Calendar calls run after the commit, because the calendar service checks that a linked
   transaction exists. `createCalendarEvent` with `link_transaction_ref` gets the id of the
   expense committed in step 2. A client disconnect does not stop this step.
4. A second short transaction marks the actions `confirmed` and writes the audit rows
   `agent_action.confirm` (actor `agent`).

If a calendar call fails in step 3, the confirm is undone: events already created for the group
are deleted, the inverses of the committed ledger writes are applied (for example, the new
expense is soft-deleted, actor `agent`), and all the actions become `failed` with `error` set.
The response is the calendar error (usually **502 `upstream`**, or 409 `calendar_not_connected`)
with "nothing was saved" added to the message. Failed actions can't be confirmed again. Ask the
assistant again.

Known limitation: if the server stops between the ledger commit (step 2) and step 4, the actions
stay `confirming` with the ledger write in place and no undo. Nothing sweeps them yet. Fix
them by hand (soft-delete the expense in the UI) if this ever happens.

Confirming a single `createCalendarEvent` whose linked expense is still `staged` returns
**409 `linked_action_staged`**. Confirm the group, or the expense first. If the linked expense
was rejected, expired, failed or undone, the event is created without a link.

### Reject

Sets `status: rejected`. Nothing is written to the ledger or the calendar.

### Undo

Allowed while `now ≤ confirmed_at + 5 s` (+ 2 s server grace for network latency); afterwards
**409 `undo_window_closed`**. Undo applies the stored inverses in reverse order: ledger inverses
first (create → soft delete, update → previous values, delete → restore), committed together with
`status: undone` and the `agent_action.undo` audit rows; then calendar inverses (create → delete,
update → previous values, delete → re-create). An event or transaction that is already gone
(404) counts as undone. If a calendar inverse fails, the ledger changes are applied again first,
then the events already deleted are re-created (linked to their expense again), the actions
return to `confirmed`, and the calendar error is returned. Undo by action id undoes every
confirmed action of its group that is still in the window.

### Ticket flow (UI)

1. Upload the image → `staged` ×2 (expense + linked event), one `group_id`.
2. "Confirm" → `POST /api/agent/groups/{group_id}/confirm` → toast with Undo until `undo_until`.
3. "Undo" → `POST /api/agent/groups/{group_id}/undo`.
4. "Reject" → `POST /api/agent/groups/{group_id}/reject`.
5. After a reload, `GET /api/agent/actions?status=staged` restores the cards.

## Error codes

| status | code | when |
|---|---|---|
| 401 / 403 | `unauthorized` / `csrf` | no session / bad CSRF token |
| 404 | `not_found` | unknown id or another user's action |
| 409 | `ai_not_configured` | provider `anthropic` without an API key |
| — | `ai_bad_request` / `ai_no_credit` / `ai_model_unknown` | SSE `error` event: Anthropic refused the request (400), the account has no credit, or the model id doesn't exist; the upstream reason is logged server-side as `detail` |
| 409 | `action_expired` | confirm of an action older than 30 min |
| 409 | `action_not_staged` | confirm/reject of an action that is not `staged` |
| 409 | `action_not_confirmed` | undo of an action that is not `confirmed` |
| 409 | `undo_window_closed` | undo later than 5 s (+ grace) after confirm |
| 409 | `linked_action_staged` | single confirm of an event whose linked expense is still staged |
| 409 | `nothing_to_do` | group confirm/reject/undo with no eligible action |
| 409 | `calendar_not_connected` | calendar tool without a connected Google Calendar |
| 413 / 422 | `validation` | bad message: empty, too long, > 4 images, image > 5 MiB, not an image, bad `history`/`locale`, unknown JSON field |
| 502 | `upstream` | Google Calendar or NBG failure on confirm/undo (the confirm was rolled back) |

## POST /api/budgets/suggest — admin

Proposes monthly category budgets (nothing is saved; the guide then `PUT`s envelopes).
`?locale=ka|en` for the note. The model gets monthly income (active income rules, GEL),
active bills and 3-month average spend per category, and must call `set_budgets`
(whole GEL per category slug + a short note). The server clamps the values and scales the total
down to income − bills. Without a key, or when the model call fails, a built-in split is used
(80 % of what's left after bills, by fixed weights, rounded to 10 ₾).

```json
{"source": "ai", "reason": "", "currency": "GEL", "income_minor": 350000, "bills_minor": 154740,
 "items": [{"category_id": "…", "slug": "groceries", "limit_minor": 60000}], "note": "…"}
```

- `source`: `ai`, `rules` (`reason`: `ai_not_configured`, an `ai_*` provider code, or `ai_error` for an unusable answer) or `facts`.
- `?facts=1` returns only `income_minor` and `bills_minor` (`source: "facts"`, no items, no
  model call): the guide uses it to show "left over" next to already-saved budgets.
