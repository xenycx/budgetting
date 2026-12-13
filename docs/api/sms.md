# SMS import API — bank SMS → expenses

Owner: `internal/smsimport`. The phone forwards each bank SMS to Qisa (iPhone Shortcuts
"Message" automation, Android MacroDroid "SMS Received" macro); a payment becomes a
transaction with `source: "sms"`. Banks don't offer an export API, so this is the only automatic
path. The UI is `web/src/components/SmsImport.tsx`, shown in the first-run guide (step "SMS")
and in Settings.

Privacy: the SMS text is **never stored or logged**. Only its SHA-256 (to drop duplicates) and
a short summary of what was understood (`"12.50 ₾ · WOLT TBILISI"`) are kept. The import key
is shown once; only its SHA-256 is stored.

## POST /api/sms/import — the phone (no session, no CSRF)

Auth: `Authorization: Bearer qisa_…` (or `X-Qisa-Key: qisa_…`). Body (max 16 KiB):
`{"text": "…"}` (`message` / `body` are accepted too; extra fields ignored) or the raw SMS as
plain text.

```json
{"status": "imported", "summary": "12.50 ₾ · WOLT TBILISI", "transaction_id": "…"}
```

| `status` | when |
|---|---|
| `imported` | a payment or income; the entry is added in the key's scope, category guessed (see below) |
| `ignored` | `reason`: `one_time_code`, `declined`, `no_amount` |
| `test` | empty message or one containing `QISA TEST` (Shortcuts ▶ / MacroDroid "Test actions") |
| `duplicate` | the same text arrived before (a failed one is retried instead) |

Errors: 401 `unauthorized` (missing/unknown key), 422 `validation` (`fields.text`),
429 `rate_limited` (more than 300 messages in an hour for this user).

Parsing (`parse.go`) is generic, not bank-specific: first amount + currency (GEL/₾/ლარი, USD/$,
EUR/€) that isn't a balance, limit or fee; income by keyword (ჩაირიცხა, received, …); a date
within 40 days, otherwise "now"; merchant from a label (`ობიექტი:`, `Merchant:`), the text after
the amount, or a Latin line. Category: the user's last category for the same merchant →
built-in keyword map → their most-used category in 90 days → the first category.

## Member routes (session + CSRF on unsafe methods)

### GET /api/sms

```json
{"enabled": true, "scope": "household", "created_at": "…", "last_used_at": "…",
 "messages": [{"received_at": "…", "status": "imported", "reason": "", "summary": "12.50 ₾ · WOLT TBILISI", "transaction_id": "…"}]}
```

`messages`: the caller's last 10, newest first. The UI polls this every 4 s while a key exists.

### POST /api/sms/key

`{"scope"?: "household"|"personal"}` → the GET body plus `"key": "qisa_…"` (shown once).
Replaces any earlier key (the old one stops working).

### DELETE /api/sms/key

204. Turns the import off; message history stays.

### PUT /api/sms/settings

`{"scope": "household"|"personal"}` → the GET body. 409 `conflict` when there is no key.

### POST /api/sms/preview

`{"text": "…"}` → what the message would become; nothing is saved.

```json
{"ok": true, "kind": "expense", "amount_minor": 2000, "currency": "USD", "merchant": "CLAUDE.AI SUBSCRIPTION", "category": "groceries", "occurred_at": "2026-12-12T09:15:00+04:00"}
```

`{"ok": false, "reason": "one_time_code", "occurred_at": null}` when it would be skipped.
