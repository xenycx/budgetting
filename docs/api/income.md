# Income API (`internal/income`)

The income engine (PLAN.md §1.2, §7). Every route here is in the **Member** group: you need a signed-in session, and unsafe methods also need the `X-CSRF-Token` header. Paths are relative to the host.

- **Static income:** recurring rules (monthly or bi-weekly) are expanded into dated *occurrences*. An occurrence is `expected` until someone confirms it (one click, or automatically for `auto_confirm` rules). It can also be `skipped`.
- **Dynamic income:** ad-hoc entries go through `POST /api/income`.
- **Safe-to-Spend:** only confirmed income counts, meaning income transactions. Expected occurrences are shown greyed and never added.

## Conventions

- Money is `{"amount_minor": 350000, "currency": "GEL"}`: integer minor units. Where noted, input may instead use a decimal `amount` in major units, either as the string `"3500.00"` or the number `3500.00`. It is parsed exactly and rounded half-even. Send either `amount_minor` or `amount`, not both. If both are sent, `amount_minor` wins.
- Dates are `YYYY-MM-DD` Asia/Tbilisi calendar days. Timestamps are RFC 3339 in `+04:00`.
- **Visibility:**
  - `scope: "household"` rules, occurrences and transactions are visible to and editable by every member.
  - `scope: "personal"` ones are visible only to their owner. Anyone else gets `404`.
  - List endpoints take `?scope=all|personal|household` (default `all` = household + your personal).
- **Errors** use the standard envelope `{"error":{"code","message","fields?"}}`:

| HTTP | code | when |
|---|---|---|
| 401 | `unauthorized` | no session |
| 403 | `csrf` | missing or invalid `X-CSRF-Token` on POST/PATCH/DELETE |
| 403 | `forbidden` | a non-owner tries to make a household rule personal |
| 404 | `not_found` | unknown id, malformed id, or another user's personal row |
| 409 | `conflict` | the occurrence is already confirmed (see confirm) |
| 409 | `setup_required` | no admin exists yet |
| 422 | `validation` | bad input; `fields` maps each field to a reason |
| 502 | `upstream` | NBG exchange rate unavailable (foreign-currency income only) |

---

## Rules

### Rule object

```json
{
  "id": "6f1c1e9a-3c1b-4d9e-9f57-0d7d3b8f2a11",
  "user_id": "0b8c9a51-6e43-4c1e-a0ab-5f1f2c9b7d10",
  "scope": "household",
  "source": "Salary · Acme LLC",
  "amount_minor": 350000,
  "currency": "GEL",
  "cadence": "monthly",
  "anchor_day": 22,
  "anchor_date": null,
  "starts_on": "2026-12-13",
  "auto_confirm": false,
  "active": true,
  "next_due_date": "2026-12-22",
  "created_at": "2026-12-13T10:00:00+04:00"
}
```

| field | meaning |
|---|---|
| `cadence` | `monthly` or `biweekly` |
| `anchor_day` | monthly only, `1`–`31`. Clamped to the month's last day (31 becomes Feb 28/29, Apr 30). `null` for biweekly. |
| `anchor_date` | biweekly only. A payday; the others are every 14 days before and after it. `null` for monthly. |
| `starts_on` | first date the schedule applies. No occurrence is created before it, so a new rule never books past paydays. Defaults to today. |
| `auto_confirm` | `true`: the daily job confirms paydays automatically. `false`: the UI shows a one-click "Confirm received". |
| `next_due_date` | next scheduled date on or after today, whatever its status. `null` when inactive. |
| `user_id` | owner (creator). Income booked from the rule belongs to this user. |

### `GET /api/income/rules?scope=all&include_inactive=false`

Lists the rules you can see. Deactivated rules are included only with `include_inactive=true`; they are listed after the active ones.

```json
{ "items": [ { "...rule object..." } ] }
```

### `GET /api/income/rules/:id`

→ `200` rule object · `404`

### `POST /api/income/rules`

```json
{
  "source": "Salary · Acme LLC",
  "amount": "3500.00",
  "currency": "GEL",
  "cadence": "monthly",
  "anchor_day": 22,
  "auto_confirm": false,
  "scope": "personal"
}
```

A bi-weekly rule: `{"source":"Contract · Studio","amount_minor":120000,"currency":"USD","cadence":"biweekly","anchor_date":"2026-12-04","auto_confirm":true}`.

- **Required:** `source` (≤ 120 characters), `amount_minor` or `amount` (> 0), `cadence`, and `anchor_day` (monthly) or `anchor_date` (biweekly).
- **Optional:** `currency` (`GEL`, `USD` or `EUR`; default `GEL`), `auto_confirm` (default `false`), `scope` (default `household`), `starts_on`.

The rule's occurrences for today−35 … today+90 are created right away, in the same transaction.

→ `201` rule object · `422`, for example:

```json
{"error":{"code":"validation","message":"invalid input","fields":{"anchor_day":"required for monthly","amount_minor":"required"}}}
```

### `PATCH /api/income/rules/:id`

Send any subset of the POST fields, plus `"active": true` to reactivate a deactivated rule.

- **Switching cadence:** send the matching anchor too, e.g. `{"cadence":"biweekly","anchor_date":"2026-12-18"}`. The other anchor is cleared.
- **Changing the amount, currency, cadence, anchor or `starts_on`, or reactivating:** expected occurrences due today or later are deleted and rebuilt. Confirmed, skipped and past occurrences are kept.
- **Changing the cadence or anchor, or reactivating:** `starts_on` moves to today, unless you send `starts_on` yourself.
- **Making a household rule personal:** only its owner can (otherwise `403 forbidden`).
- **Deactivating:** `"active": false` is rejected; use DELETE.

```json
{ "amount": "3700", "auto_confirm": true }
```

→ `200` rule object · `403` · `404` · `422`

### `DELETE /api/income/rules/:id`

Deactivates the rule (history is kept) and deletes its **expected** occurrences due today or later. Calling it again does nothing.

→ `204` · `404`

---

## Occurrences

### Occurrence object

```json
{
  "id": "c4b0f7f2-8f0e-4a43-9a8a-2a3f3f1d0e55",
  "rule_id": "6f1c1e9a-3c1b-4d9e-9f57-0d7d3b8f2a11",
  "source": "Salary · Acme LLC",
  "scope": "household",
  "user_id": "0b8c9a51-6e43-4c1e-a0ab-5f1f2c9b7d10",
  "due_date": "2026-12-22",
  "amount_minor": 350000,
  "currency": "GEL",
  "status": "expected",
  "transaction_id": null,
  "confirmed_at": null,
  "auto_confirm": false
}
```

`amount_minor` and `currency` are copied from the rule when the occurrence is created; this is the expected amount. `status` is `expected`, `confirmed` or `skipped`.

### `GET /api/income/occurrences?from=YYYY-MM-DD&to=YYYY-MM-DD&status=&scope=all`

- **Defaults:** `from` = today−35, `to` = today+90, `status` = any.
- **Limit:** at most 400 days from `from` to `to`.
- **Sort:** by `due_date`.

Every active rule you can see is expanded over the range on read, so the list is never stale. Typical UI calls:

- **Payday card:** `?status=expected&from=<today-35>&to=<today>` lists unconfirmed paydays due so far.
- **Upcoming:** `?status=expected&from=<today>&to=<today+30>`.

```json
{ "items": [ { "...occurrence object..." } ] }
```

→ `200` · `422` with `fields.from`, `fields.to`, `fields.status` or `fields.scope`

### `POST /api/income/occurrences/:id/confirm`

Books the payday. **In one DB transaction** it:

1. inserts an income transaction (`kind: "income"`, `source: "income_rule"`, `merchant` = the rule's source, `user_id` and `scope` from the rule, `fx_rate_micros` from NBG on the transaction date, `amount_gel_minor` half-even);
2. marks the occurrence `confirmed`, with `transaction_id` and `confirmed_at`;
3. writes `audit_log`.

A `skipped` occurrence can be confirmed too.

The body is optional; an empty body confirms the expected amount now:

```json
{ "amount": "3480.00", "occurred_at": "2026-12-22", "note": "net after tax" }
```

| field | default | notes |
|---|---|---|
| `amount_minor` / `amount` | the occurrence amount | received amount, in the occurrence currency, > 0 |
| `occurred_at` | now | RFC 3339 or `YYYY-MM-DD` (00:00 Tbilisi). Cannot be after today. |
| `note` | `""` | ≤ 1000 characters |

→ `201`

```json
{
  "occurrence": {
    "id": "c4b0f7f2-8f0e-4a43-9a8a-2a3f3f1d0e55",
    "rule_id": "6f1c1e9a-3c1b-4d9e-9f57-0d7d3b8f2a11",
    "source": "Contract · Studio",
    "scope": "household",
    "user_id": "0b8c9a51-6e43-4c1e-a0ab-5f1f2c9b7d10",
    "due_date": "2026-12-18",
    "amount_minor": 150001,
    "currency": "USD",
    "status": "confirmed",
    "transaction_id": "9d7a0c55-41f0-4a36-9a51-3f2b8b9e4c01",
    "confirmed_at": "2026-12-18T10:02:11+04:00",
    "auto_confirm": false
  },
  "transaction": {
    "id": "9d7a0c55-41f0-4a36-9a51-3f2b8b9e4c01",
    "user_id": "0b8c9a51-6e43-4c1e-a0ab-5f1f2c9b7d10",
    "scope": "household",
    "kind": "income",
    "amount_minor": 150001,
    "currency": "USD",
    "fx_rate_micros": 2500000,
    "amount_gel_minor": 375002,
    "category_id": null,
    "category": null,
    "merchant": "Contract · Studio",
    "note": "",
    "occurred_at": "2026-12-18T10:02:11+04:00",
    "source": "income_rule",
    "bill_id": null,
    "deleted_at": null,
    "created_at": "2026-12-18T10:02:11+04:00",
    "updated_at": "2026-12-18T10:02:11+04:00"
  }
}
```

(1500.01 USD × 2.5 = 3750.025 GEL; half-even gives 3750.02.)

**Idempotency:** confirming an occurrence that is already confirmed returns `409`, and nothing is created:

```json
{"error":{"code":"conflict","message":"occurrence already confirmed","fields":{"status":"confirmed","transaction_id":"9d7a0c55-41f0-4a36-9a51-3f2b8b9e4c01"}}}
```

Other responses: `404` · `422` (`amount_minor`, `amount`, `occurred_at`, `note`) · `502 upstream` (no FX rate for a USD/EUR rule).

### `POST /api/income/occurrences/:id/unconfirm`

The undo behind the 5-second toast. A `confirmed` occurrence goes back to `expected`: its income transaction is soft-deleted (`deleted_at` set), and `transaction_id` and `confirmed_at` are cleared.

The same call also un-skips a `skipped` occurrence. On an `expected` occurrence it does nothing.

The server does not enforce the 5 s window. After an undo, the daily auto-confirm job leaves that occurrence alone; it can still be confirmed manually.

→ `200`

```json
{ "occurrence": { "...status": "expected", "transaction_id": null, "confirmed_at": null }, "transaction": null }
```

### `POST /api/income/occurrences/:id/skip`

Marks an `expected` occurrence as not received. Skipping a `skipped` occurrence again does nothing.

→ `200` `{"occurrence": {...,"status":"skipped"}, "transaction": null}` · `409 conflict` when the occurrence is confirmed (unconfirm first; `fields.transaction_id` is included) · `404`

---

## Dynamic (ad-hoc) income

The Income page logs dynamic income with **this** endpoint, not `POST /api/transactions`. For its 5-second undo, use the ledger's soft delete (`DELETE /api/transactions/:id`, and `POST /api/transactions/:id/restore` to bring it back); see the ledger doc.

For **rule-confirmed** income, undo with `POST /api/income/occurrences/:id/unconfirm`. If the transaction is deleted through the ledger instead, income heals itself on the next read or daily job:

- **Transaction soft-deleted or gone:** the occurrence goes back to `expected` and won't be auto-confirmed again.
- **Transaction restored later:** the occurrence becomes `confirmed` again with the same `transaction_id`.

`transaction_id` in the occurrence object is only shown when the status is `confirmed`.

### `POST /api/income`

```json
{
  "amount": "450.00",
  "currency": "GEL",
  "source": "Logo for café",
  "occurred_at": "2026-12-10",
  "scope": "household",
  "note": "Freelance"
}
```

- **Required:** `source` (≤ 120 characters, stored as the transaction's `merchant`), `amount_minor` or `amount` (> 0).
- **Optional:** `currency` (default `GEL`), `occurred_at` (default now, cannot be after today), `scope` (default `household`), `note` (≤ 1000 characters). Put the canvas "kind" chip (Freelance, Gift, Refund, Other) in `note`, or prefix it to `source`.

The transaction is created with `kind: "income"`, `source: "manual"`, and the caller as owner. Foreign currency is stamped with the NBG rate of `occurred_at`.

→ `201` transaction object (same shape as `confirm`'s `transaction`, which is the ledger's transaction shape) · `422` · `502`

### `GET /api/income?month=YYYY-MM&scope=all&limit=100`

Lists the income transactions you can see in a Tbilisi month (default: the current month), newest first. It includes both rule-confirmed and ad-hoc income, but not deleted transactions. `limit` is 1–500.

```json
{ "items": [ { "...transaction object..." } ] }
```

### `GET /api/income/summary?month=YYYY-MM&scope=all`

```json
{
  "month": "2026-12",
  "currency": "GEL",
  "confirmed_minor": 353750,
  "expected_minor": 250002,
  "next_payday": "2026-12-28",
  "by_source": [
    { "source": "Salary", "confirmed_minor": 350000, "expected_minor": 0 },
    { "source": "Contract", "confirmed_minor": 0, "expected_minor": 250002 },
    { "source": "Logo for café", "confirmed_minor": 3750, "expected_minor": 0 }
  ]
}
```

All amounts are GEL minor units.

| field | how it is computed |
|---|---|
| `confirmed_minor` | Σ `amount_gel_minor` of non-deleted income transactions in the month (any source) |
| `expected_minor` | `expected` occurrences due in the month, converted at **today's** rate. Not counted as funds. |
| `next_payday` | first payday on or after today that is still expected, across the active rules you can see. `null` without rules. |
| `by_source` | grouped by `merchant` / rule source. Sorted by total, largest first. |

→ `200` · `422` (`month`, `scope`) · `502`

---

## Scheduled job and Go port (for other backend packages)

### Job `income.daily` (`5 0 * * *`, Asia/Tbilisi)

1. Heals occurrences whose transaction was deleted or restored in the ledger (see above).
2. Creates today−35 … today+90 occurrences for every active rule.
3. Auto-confirms every `expected` occurrence of an active `auto_confirm` rule due between today−35 and today, catching up missed days, unless a user undid it. These run as actor `system`, are booked on the **due date** (00:00 Tbilisi) at that day's FX rate, and are audited.

The job can be run repeatedly with the same result. Also run it at boot.

### `core.Paydays` (implemented by `*income.Service`)

- `NextPayday(ctx, after, scope, userID)`: the first scheduled date strictly after `after`'s Tbilisi date, across active visible rules.
  - Dates already confirmed or skipped are passed over: income that arrived early does not count as a future payday.
  - It is computed from the rules, so it works beyond the materialised horizon.
  - Returns 00:00 Asia/Tbilisi of that date; `ok=false` when there are no active rules.
- `Expected(ctx, from, to, scope, userID)`: `expected` occurrences due in [from, to] (Tbilisi dates, at most 400 days). Occurrences are created on read. `DueDate` is 00:00 Asia/Tbilisi.
