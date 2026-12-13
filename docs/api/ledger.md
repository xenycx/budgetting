# Ledger API — transactions, categories, bills, envelopes, Safe-to-Spend

Owner: A4 (`internal/ledger`). All routes are under `/api`, role **member** (ADMIN or MEMBER),
session cookie required; unsafe methods (POST/PATCH/PUT/DELETE) need the `X-CSRF-Token` header.

Conventions (see `docs/CONVENTIONS.md`): money is integer minor units + `currency`; `*_minor`
totals without a currency field are **GEL**. Timestamps RFC 3339 in Asia/Tbilisi (`+04:00`),
dates `YYYY-MM-DD`, months `YYYY-MM`. Errors always use the envelope:

```json
{"error": {"code": "validation", "message": "invalid input", "fields": {"amount_minor": "must be greater than 0"}}}
```

| status | code | when |
|---|---|---|
| 401 | `unauthorized` | no session |
| 403 | `csrf` | missing/invalid `X-CSRF-Token` on unsafe methods |
| 404 | `not_found` | unknown id, soft-deleted row, or **another member's personal row** (never 403, so existence is not leaked) |
| 409 | `conflict` | restore of a row that is not deleted |
| 409 | `setup_required` | no admin exists yet |
| 422 | `validation` | bad input; `fields` maps field → reason |
| 502 | `upstream` | NBG rate unavailable for a USD/EUR entry |

## Visibility (workspace filter)

`scope` query param on list endpoints: `all` (default) = household rows + the caller's personal
rows; `personal` = the caller's personal rows; `household` = household rows. Rows have
`scope: "personal" | "household"`; personal rows are visible to and editable by their owner only.
Any member may edit household rows; only the row's owner may turn a household row personal.

---

## Categories

### GET /api/categories

```json
{"items": [
  {"id": "52bd4f0a-4c21-4e62-88b2-f488a794212f", "slug": "groceries", "color_slot": 1, "icon": "cart", "name_ka": "სურსათი", "name_en": "Groceries"},
  {"id": "4cb22ab6-d8da-4899-8d09-663476ede7a0", "slug": "utilities", "color_slot": 2, "icon": "bolt", "name_ka": "კომუნალურები", "name_en": "Utilities"}
]}
```

Order: groceries, utilities, transport, dining, tickets, health (colour slot = palette §6.3).

---

## Transactions

### Transaction object

```json
{
  "id": "36bf4851-6e68-47ef-8c25-65b91b88209c",
  "user_id": "0fd92abc-4fdf-424f-8cf9-4c79426a3bd1",
  "scope": "household",
  "kind": "expense",
  "amount_minor": 1001,
  "currency": "USD",
  "fx_rate_micros": 2734500,
  "amount_gel_minor": 2737,
  "category_id": "8b95baf1-cb09-4c2c-8f16-adca4009c2f6",
  "category": {"id": "8b95baf1-cb09-4c2c-8f16-adca4009c2f6", "slug": "dining", "color_slot": 4, "icon": "cup", "name_ka": "კვება", "name_en": "Dining"},
  "merchant": "Coffee Lab",
  "note": "",
  "occurred_at": "2026-12-12T10:00:00+04:00",
  "source": "manual",
  "bill_id": null,
  "deleted_at": null,
  "created_at": "2026-12-13T17:42:02.621845+04:00",
  "updated_at": "2026-12-13T17:42:02.621845+04:00"
}
```

- `amount_minor` is always positive; `kind` (`expense` | `income`) gives the sign.
- `fx_rate_micros` = GEL per 1 unit × 1 000 000 of the NBG rate valid on the **Tbilisi calendar
  day of `occurred_at`** (1 000 000 for GEL). `amount_gel_minor = amount_minor × rate / 10⁶`,
  half-even. Reports and totals use `amount_gel_minor`.
- `source`: `manual` (UI), `agent` (AI agent after confirmation), `income_rule` (income engine), `sms` (bank SMS forwarded by the phone, see `sms.md`).
- `bill_id`: set when the expense pays a bill (makes that bill occurrence "Paid · linked to expense").
- `category` is `null` for income without a category.

### GET /api/transactions

Newest first (`occurred_at DESC, id DESC`), keyset pagination. Soft-deleted rows are never listed.

| param | example | notes |
|---|---|---|
| `month` | `2026-12` | Tbilisi month; mutually exclusive with `from`/`to` |
| `from`, `to` | `2026-12-01`, `2026-12-13` | inclusive dates (Tbilisi) |
| `scope` | `all` \| `personal` \| `household` | default `all` |
| `category` | `dining` | category slug |
| `kind` | `expense` \| `income` | |
| `q` | `coffee` | case-insensitive substring of merchant or note |
| `limit` | `50` | 1–200, default 50 |
| `cursor` | from `next_cursor` | opaque |

```json
{
  "items": [ { "...transaction object..." : "" } ],
  "next_cursor": "MjAyNi0xMS0yMlQxMzo0MDowMFp8YmJmODhhNGItMWNjYy00Y2I5LTk5OWYtNTVjM2RjN2JiNmI2"
}
```

`next_cursor` is `null` on the last page. Pass it back unchanged with the same filters.

### GET /api/transactions/:id

The transaction object. 404 if unknown, soft-deleted, or another member's personal row.

### POST /api/transactions → 201

```json
{
  "kind": "expense",
  "amount_minor": 1250,
  "currency": "GEL",
  "category": "groceries",
  "merchant": "Nikora",
  "note": "",
  "occurred_at": "2026-12-13",
  "scope": "household"
}
```

| field | required | notes |
|---|---|---|
| `kind` | yes | `expense` \| `income` |
| `amount_minor` | yes* | integer > 0, ≤ 1 000 000 000 000 |
| `amount` | * | decimal string convenience for the Add Entry modal: `"12,50"`, `"12.50"`, `"1 234,5"`. `amount_minor` wins if both are sent |
| `currency` | no | `GEL` (default) \| `USD` \| `EUR` (case-insensitive) |
| `category_id` / `category` | expense: yes | UUID or slug; `category_id` wins |
| `merchant` | no | ≤ 200 chars, trimmed |
| `note` | no | ≤ 2000 chars, trimmed |
| `occurred_at` | no | RFC 3339, or `YYYY-MM-DD` (today → now; other days → 12:00 Tbilisi). Default now. Not more than 1 year in the future |
| `scope` | no | `household` (default) \| `personal` (owned by the caller) |
| `bill_id` | no | expense paying a visible bill |

Response: the created transaction (FX stamped). Validation example:

```json
{"error": {"code": "validation", "message": "invalid input", "fields": {"category_id": "required for expenses", "currency": "unsupported currency"}}}
```

### PATCH /api/transactions/:id → 200

Partial update: send only fields to change (same names as POST, plus `"bill_id": null` to
unlink a bill). The merged row is re-validated (e.g. switching to `expense` requires a category).
The FX rate is re-fetched when `currency` or the `occurred_at` **day** changes; `amount_gel_minor`
is recomputed when amount, currency or date changes. Only the owner can edit personal rows
(others get 404).

```json
{"amount_minor": 2000, "note": "split with Nino"}
```

### DELETE /api/transactions/:id → 200

Soft delete. Returns the row with `deleted_at` set so the UI can show the 5-second **Undo** toast.
Deleting an already-deleted row → 404.

```json
{"id": "36bf4851-6e68-47ef-8c25-65b91b88209c", "kind": "expense", "amount_minor": 1500, "currency": "GEL", "deleted_at": "2026-12-13T15:00:04.120391+04:00", "...": "..."}
```

### POST /api/transactions/:id/restore → 200

Undo a soft delete (no time limit server-side; the 5-s window is a UI rule). Returns the restored
row (`deleted_at: null`). 409 `conflict` if the row is not deleted.

Every create / update / delete / restore writes `audit_log` (`actor` user|agent, `before`/`after` JSON).

---

## Bills

Fixed monthly bills. Due date in a month = `min(due_day, days in month)` (e.g. `due_day: 31` →
28 Feb, 30 Apr).

### Bill object

```json
{
  "id": "d5f40c97-1ae3-4038-87a2-b483c9579793",
  "name": "Rent",
  "amount_minor": 120000,
  "currency": "GEL",
  "due_day": 1,
  "autopay": false,
  "category_id": "4cb22ab6-d8da-4899-8d09-663476ede7a0",
  "category": {"id": "4cb22ab6-d8da-4899-8d09-663476ede7a0", "slug": "utilities", "color_slot": 2, "icon": "bolt", "name_ka": "კომუნალურები", "name_en": "Utilities"},
  "scope": "household",
  "user_id": "0fd92abc-4fdf-424f-8cf9-4c79426a3bd1",
  "active": true,
  "next_due": "2027-01-01",
  "created_at": "2026-12-13T17:42:02.621845+04:00"
}
```

`user_id` = creator/owner (personal bills are visible only to them). `next_due` = first due date ≥ today.

| method | path | body / params | response |
|---|---|---|---|
| GET | `/api/bills` | `?scope=all\|personal\|household&active=true` | `{"items": [bill…]}` sorted by due_day, name |
| GET | `/api/bills/:id` | | bill |
| POST | `/api/bills` | `{"name","amount_minor"\|"amount","currency","due_day","autopay","category_id"\|"category","scope","active"}` | 201 bill |
| PATCH | `/api/bills/:id` | any subset; `"category_id": null` clears the category | bill |
| DELETE | `/api/bills/:id` | | 204 (linked expenses stay, unlinked) |

Required on POST: `name` (≤ 120), `amount_minor` > 0, `due_day` 1–31. Defaults: `currency` GEL,
`scope` household, `autopay` false, `active` true.

```json
{"name": "Internet · Silknet", "amount_minor": 4500, "due_day": 18, "autopay": true, "category": "utilities"}
```

A bill occurrence counts as **paid** when a non-deleted expense with that `bill_id` exists in the
due date's calendar month. To mark a bill paid, create the expense with `bill_id`.

---

## Envelopes (monthly budgets)

Envelopes are **household-level**: one row per (period, category). `available = limit + carried − spent`.

**Spent rule.** `spent_minor` counts the expenses visible under the `scope` filter of the request
(`all` = household + your personal expenses; `household` = household-scope expenses only;
`personal` = your personal expenses only). Month close (rollover) always uses **household-scope
expenses only**, so a member's personal spending never leaks into the shared carried amounts. The
UI's Budgets page should therefore use `scope=household` when it wants the figure that rollover will use.

### GET /api/envelopes?period=YYYY-MM&scope=all

`period` defaults to the current Tbilisi month. Returns every non-archived category in display
order (categories without a stored row show limit 0). Example below is cut to 2 of 6 items. When the period has **no rows yet**, limits
and rollover flags are copied from the latest earlier period (carried 0) and `defaulted: true`;
nothing is stored until a PUT (or a month close) happens.

```json
{
  "period": "2026-12",
  "scope": "all",
  "currency": "GEL",
  "defaulted": false,
  "closed": false,
  "items": [
    {
      "category_id": "625a41a6-4158-4fca-a939-635fe1e2ab6a",
      "category": {
        "id": "625a41a6-4158-4fca-a939-635fe1e2ab6a",
        "slug": "groceries",
        "color_slot": 1,
        "icon": "cart",
        "name_ka": "სურსათი",
        "name_en": "Groceries"
      },
      "limit_minor": 45000,
      "rollover": true,
      "carried_minor": 14750,
      "spent_minor": 17730,
      "available_minor": 42020,
      "pct": 30,
      "status": "ok",
      "closed": false
    },
    {
      "category_id": "a655821e-ce77-4e51-ba05-b28b7d2c6b65",
      "category": {
        "id": "a655821e-ce77-4e51-ba05-b28b7d2c6b65",
        "slug": "utilities",
        "color_slot": 2,
        "icon": "bolt",
        "name_ka": "კომუნალურები",
        "name_en": "Utilities"
      },
      "limit_minor": 140000,
      "rollover": false,
      "carried_minor": 0,
      "spent_minor": 124500,
      "available_minor": 15500,
      "pct": 89,
      "status": "warning",
      "closed": false
    }
  ],
  "totals": {
    "limit_minor": 279000,
    "carried_minor": 22470,
    "spent_minor": 181302,
    "available_minor": 120168,
    "pct": 60,
    "status": "ok"
  }
}
```

- `pct` = spent / (limit + carried) × 100, half-even integer.
- `status`: `ok`; `warning` when spent ≥ 85 % of (limit + carried); `over` when spent > limit + carried
  (a zero budget with any spending is `over`, pct 100).
- `closed` (item / period): the month has been closed (carried amounts moved to the next month).

### PUT /api/envelopes?period=YYYY-MM&scope=all → 200

Upsert limits and rollover flags; `carried_minor` is never changed by PUT. If the period has no rows
yet, the defaults (copied from the latest earlier period) are stored first, then the items applied.
Body `{"items": [...]}` (a bare array is also accepted):

```json
{"items": [
  {"category_id": "52bd4f0a-4c21-4e62-88b2-f488a794212f", "limit_minor": 40000, "rollover": true},
  {"category_id": "8b95baf1-cb09-4c2c-8f16-adca4009c2f6", "limit_minor": 25000, "rollover": true}
]}
```

Response: same shape as GET. Errors: `items[0].category_id` unknown/duplicate,
`items[0].limit_minor` must be ≥ 0.

### Month close (server job)

`ledger.close-months` runs daily at 00:10 Asia/Tbilisi. For every finished month with open
envelopes (oldest first, so missed months chain): next month's `carried_minor = max(available, 0)`
for rollover envelopes (household-scope spend), 0 otherwise; next-month rows are created (copying
limit + rollover) where missing; then `closed_at` is stamped. Idempotent: already-closed rows are
skipped. The current month is never closed. Editing a closed month's transactions later does not
re-compute carried amounts.

---

## Safe-to-Spend

### GET /api/safe-to-spend?scope=all

Also embedded in `/api/dashboard` (converted to the display currency there). GEL minor units.
Example: demo seed on 2026-12-13, payday on the 22nd (the Internet bill due on the 18th was already
paid via a linked expense, so it is not in `bills`).

```json
{
  "safe_minor": 552188,
  "funds_minor": 582428,
  "bills_minor": 30240,
  "per_day_minor": 61354,
  "days_to_payday": 9,
  "next_payday": "2026-12-22",
  "payday_known": true,
  "bills": [
    {
      "bill_id": "1d8e9522-8c35-40ab-9e51-2c187cda4dee",
      "name": "Electricity · Telasi",
      "due_date": "2026-12-20",
      "amount_minor": 6240,
      "currency": "GEL",
      "amount_gel_minor": 6240,
      "autopay": true
    },
    {
      "bill_id": "147c8cb5-4ea7-4a5d-b1ea-eb9ac90940cd",
      "name": "Car loan",
      "due_date": "2026-12-21",
      "amount_minor": 24000,
      "currency": "GEL",
      "amount_gel_minor": 24000,
      "autopay": true
    }
  ],
  "expected_income": [
    {
      "occurrence_id": "8f0c2a4e-1d7b-4c36-9a51-0b6e4f2d9c11",
      "rule_id": "c1b2d3e4-5f60-4718-9a2b-3c4d5e6f7081",
      "source": "Salary",
      "due_date": "2026-12-22",
      "amount_minor": 350000,
      "currency": "GEL",
      "scope": "household",
      "counted": false
    }
  ],
  "as_of": "2026-12-13T15:00:00+04:00"
}
```

Rules (PLAN.md §1.2, §7):

- **funds** = household opening balance (only for `scope` all/household; converted from the
  household primary currency at the rate of `opening_balance_at`) + Σ income − Σ expense
  (`amount_gel_minor`, non-deleted, `opening_balance_at ≤ occurred_at ≤ now`, visible scope).
  Future-dated entries are not counted until their time comes.
- **bills** = active visible bills with a due date in **[today, next payday)**, excluding
  occurrences already paid (linked expense in the due month), converted to GEL at today's rate.
- **next payday** = first expected payday after now from the income engine. If there is no income
  rule, `payday_known: false` and `next_payday` = the 1st of next month (bills through month end count).
- **safe** = funds − bills (may be negative); **per_day** = safe / days_to_payday, half-even;
  `days_to_payday` ≥ 1.
- **Unconfirmed income is never added**; it is listed in `expected_income` (up to and including
  payday) with `counted: false`.
