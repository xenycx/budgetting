# Calendar API (`internal/calendar`)

A proxy to the signed-in user's **primary Google Calendar**, with events linked to expenses (PLAN.md §1.3, §5, §7). Every call reads from or writes to Google live, and keeps `calendar_links` in sync. That table feeds the dashboard's "next 14 days" list and stores the event ↔ expense link.

- **Who can use it:** every `/api/calendar/*` route except the webhook is in the **Member** group. You need a session, plus `X-CSRF-Token` on POST, PATCH and DELETE. Each user only sees **their own** Google calendar.
- **Expense link:** an event created with `transaction_id` carries `extendedProperties.private.transactionId` in Google. You can only link a transaction you can see (a household one, or your own personal one) that is not deleted. Anything else is `404`.
- **Time:** events are written in `Asia/Tbilisi`. All-day events use whole Tbilisi days, and their `end` is **exclusive** (the day after the last day).
- **Fake mode:** with `GOOGLE_FAKE=1`, an in-memory calendar replaces Google (`status.fake = true`). It is empty at start and lost on restart.

## Errors

All errors use the standard envelope `{"error":{"code","message","fields?"}}`:

| HTTP | code | when |
|---|---|---|
| 401 | `unauthorized` | no session |
| 403 | `csrf` | missing or invalid CSRF token |
| 404 | `not_found` | unknown, malformed, deleted or cancelled event id; a `transaction_id` you cannot see, or that is deleted (on create/patch) |
| 409 | `calendar_not_connected` | no stored Google token, Google refused it (revoked), or the `calendar.events` scope is missing. The UI should offer "Sign in with Google again" (`/auth/google/login`) |
| 409 | `conflict` | the event changed in Google between the read and the write, twice in a row. Reload and retry |
| 409 | `setup_required` | no admin yet |
| 422 | `validation` | bad input (`fields`), unknown JSON fields, bad `from`/`to` |
| 502 | `upstream` | Google Calendar failed or could not be reached |

## Event object

```json
{
  "id": "3q7k0h1c9vbd5m8f2r6n4t0a1s",
  "calendar_id": "ana@example.com",
  "summary": "Concert · Tbilisi Concert Hall",
  "description": "TKT.ge order 42",
  "location": "Tbilisi Concert Hall, Melikishvili Ave 1",
  "start": "2026-12-20T19:00:00+04:00",
  "end": "2026-12-20T21:00:00+04:00",
  "all_day": false,
  "transaction_id": "1a2b3c4d-0000-4000-8000-0000000000aa",
  "html_link": "https://www.google.com/calendar/event?eid=...",
  "etag": "\"3471234567890000\"",
  "status": "confirmed"
}
```

- `calendar_id` is the user's primary calendar id, which is their Google email.
- `transaction_id` is `null` when the event has no link, or when its stored id names a transaction you cannot see.
- `status` is `confirmed` or `tentative`. The API never returns cancelled events.
- All-day example: `"start": "2026-12-24T00:00:00+04:00", "end": "2026-12-25T00:00:00+04:00", "all_day": true` (one day).

## GET /api/calendar/status

Connection state for the settings page and the agent drawer. It does not call Google.

```json
{
  "connected": true,
  "watching": true,
  "push_available": true,
  "last_synced_at": "2026-12-13T16:30:00+04:00",
  "fake": false
}
```

- `connected`: a Google token is stored. It may still turn out to be revoked: the next call then returns `calendar_not_connected`.
- `watching`: a live push channel exists. `push_available` is false when `APP_BASE_URL` is not `https://`; changes are then picked up by the 15-minute poll.
- `last_synced_at`: time of the last background sync, or `null`.

## GET /api/calendar/events?from=&to=

Events overlapping `[from, to)`, read live from Google. Recurring events are expanded into instances. Sorted by start.

| param | default | format |
|---|---|---|
| `from` | start of today (Asia/Tbilisi) | RFC 3339, or `YYYY-MM-DD` (start of that day) |
| `to` | `from` + 14 days | RFC 3339, or `YYYY-MM-DD` (**inclusive**: up to the end of that day) |

The range is at most 366 days, and `to` must be after `from` (otherwise 422).

```json
{
  "items": [ { "id": "3q7k0h1c9vbd5m8f2r6n4t0a1s", "summary": "Concert · Tbilisi Concert Hall", "...": "event object" } ],
  "from": "2026-12-13T00:00:00+04:00",
  "to": "2026-12-27T00:00:00+04:00"
}
```

## GET /api/calendar/events?transaction_id=

Your events linked to an expense. Use it to ask "delete the event too?" when deleting a linked expense. Each link is checked against Google: links to deleted events, or to events that no longer carry the id, are dropped from the result.

- The transaction must be visible to you, otherwise 404. Soft-deleted transactions are allowed, so this also works during the undo window after deleting.
- An empty `transaction_id` returns 422.

```json
{ "items": [ { "id": "3q7k0h1c9vbd5m8f2r6n4t0a1s", "transaction_id": "1a2b3c4d-0000-4000-8000-0000000000aa", "...": "event object" } ] }
```

The result is `{"items": []}` when nothing is linked. In that case Google is not called, so this does not fail with `calendar_not_connected` either.

## GET /api/calendar/events/:id

One event → event object. Returns 404 if it does not exist or was cancelled.

## POST /api/calendar/events → 201

```json
{
  "summary": "Concert · Tbilisi Concert Hall",
  "description": "TKT.ge order 42",
  "location": "Tbilisi Concert Hall",
  "start": "2026-12-20T19:00:00+04:00",
  "end": "2026-12-20T21:00:00+04:00",
  "all_day": false,
  "transaction_id": "1a2b3c4d-0000-4000-8000-0000000000aa"
}
```

| field | rules |
|---|---|
| `summary` | required, ≤ 1024 characters (trimmed) |
| `description` | optional, ≤ 8192 |
| `location` | optional, ≤ 1024 |
| `start` | required. RFC 3339 or `YYYY-MM-DD` |
| `end` | optional. Timed: defaults to `start` + 1 h and must be after `start` (`must_be_after_start`), up to 366 days long. All-day: an exclusive date; when missing or not after `start`, the event lasts one day |
| `all_day` | default `false`. With `true`, only the Tbilisi dates of `start`/`end` are used |
| `transaction_id` | optional UUID (`invalid` → 422). Not visible or deleted → 404 |

All-day example: `{"summary":"Batumi trip","start":"2026-12-24","end":"2026-12-27","all_day":true}` is 24–26 December.

Response: the created event object. The `transaction_id` field is the link that was actually stored.

## PATCH /api/calendar/events/:id → 200

Only the fields present are changed. Same field rules as POST.

```json
{ "summary": "Concert (moved)", "start": "2026-12-21T19:00:00+04:00", "transaction_id": null }
```

- `transaction_id`: a UUID links the event; `null` or `""` unlinks it.
- `description`, `location`: `""` clears the field.
- `start` without `end` moves the event and keeps its duration.
- Switching `all_day` without sending `end` gives the default length for the new kind (1 h, or one day).
- `start`/`end` cannot be `null` (422). An empty body `{}` returns the current event.
- The update is conditional on the event's current etag. If someone edits the event in Google at the same moment, it is retried once, then returns `409 conflict`.

Response: the updated event object.

## DELETE /api/calendar/events/:id → 204

Deletes the event in Google and removes its link. Returns 404 if the event does not exist or was already deleted. This does **not** delete the linked expense; use the ledger API for that.

## POST /api/calendar/webhook (Google only)

Google push notifications. There is no session or CSRF; the request authenticates with the headers Google sends:

| header | use |
|---|---|
| `X-Goog-Channel-ID` | must match a stored channel |
| `X-Goog-Channel-Token` | must match the channel's secret (stored as SHA-256, compared in constant time) |
| `X-Goog-Resource-ID` | when sent, must match the stored resource id |
| `X-Goog-Resource-State` | `sync` (handshake) is acknowledged without syncing; `exists` / `not_exists` start a sync |

Responses: `200` with an empty body for a known channel (always quick: the incremental sync runs in the background, and several notifications within ~3 s are merged into one run). `404 not_found` for an unknown channel, a bad token or a resource-id mismatch.

## Background sync (no endpoints)

- **Incremental sync** uses the stored `syncToken`. The first sync, and any sync after Google answers `410 Gone`, is a full sync of now − 30 days … now + 180 days. Cancelled events remove their link. `transaction_id` comes from `extendedProperties.private.transactionId`, and is kept only when it names a transaction the user can see.
- **Jobs:**
  - `calendar.sync` (every 15 min): incremental sync for every user with a stored Google token.
  - `calendar.channels` (hourly, at :05): opens a push channel for connected users without one, and renews channels expiring within 24 h. It only runs when `APP_BASE_URL` is `https://`, because Google delivers push only to HTTPS.
- Mutations through this API write `audit_log`: entity `calendar_event`, actions `calendar_event.create|update|delete`, actor `user` (or `agent` when the AI agent made the call).
