# Goals API (`internal/goals`)

Savings goals (sinking funds) with monthly-needed math (PLAN.md §2.4, Budgets artboard).

- **Who can use them:** every route is in the **Member** group, so you need a session, plus `X-CSRF-Token` on POST and PATCH. Goals are **household-wide**: there is no owner or scope, and every member sees and edits every goal.
- **Ledger:** contributions only track the fund. They do not create ledger transactions.
- **Money:** integer minor units in the goal's own currency (no FX).

## Errors

All errors use the standard envelope `{"error":{"code","message","fields?"}}`:

| HTTP | code | when |
|---|---|---|
| 401 | `unauthorized` | no session |
| 403 | `csrf` | missing or invalid CSRF token |
| 404 | `not_found` | unknown or malformed goal id |
| 409 | `conflict` | contributing to an archived goal |
| 409 | `setup_required` | no admin yet |
| 422 | `validation` | bad input (`fields`), including a withdrawal larger than the saved amount |

## Goal object

```json
{
  "id": "1a2b3c4d-0000-4000-8000-00000000a001",
  "name": "Vacation · Batumi",
  "target_minor": 600000,
  "saved_minor": 300000,
  "currency": "GEL",
  "target_date": "2027-11-30",
  "color_slot": 3,
  "archived": false,
  "pct": 50,
  "remaining_minor": 300000,
  "months_left": 12,
  "monthly_needed_minor": 25000,
  "status": "on_track",
  "created_at": "2026-12-13T10:00:00+04:00"
}
```

These fields are derived on every read, using today's date in Asia/Tbilisi:

| field | rule |
|---|---|
| `pct` | floor(saved / target × 100), capped at 100. It reads 100 only when the goal is reached. |
| `remaining_minor` | max(target − saved, 0) |
| `months_left` | calendar months from this month to the target month, **both included** (Dec 13 → Dec 31 = 1; Dec → Nov next year = 12). `0` once the target month has passed. `null` without `target_date`. |
| `monthly_needed_minor` | remaining / max(months_left, 1), rounded **half-even** (not ceil). `0` when reached. When the target month has passed, it is the whole remainder. `null` without `target_date`. |
| `status` | `done` when saved ≥ target. `behind` when there is a `target_date` and saved < the linear expectation, target × (days since creation) / (days from creation to target_date); if the target date is on or before the creation date, the expectation is the full target. Otherwise `on_track`. |

`color_slot` 1–6 is the fixed category palette slot (PLAN.md §6.3). Use it for the GoalRing colour.

## `GET /api/goals?include_archived=false`

→ `200` `{"items": [goal, …]}`. Active goals come first, oldest first; archived goals are included only with `include_archived=true`.

## `GET /api/goals/:id`

→ `200` goal · `404`

## `POST /api/goals`

```json
{ "name": "Vacation · Batumi", "target_minor": 600000, "currency": "GEL", "target_date": "2027-11-30", "color_slot": 3 }
```

- **Required:** `name` (1–80 characters), `target_minor` (> 0).
- **Optional:** `currency` (`GEL`, `USD` or `EUR`; default `GEL`; cannot be changed later), `target_date` (`YYYY-MM-DD`, not in the past), `color_slot` (1–6, default 1).

→ `201` goal · `422`, for example:

```json
{"error":{"code":"validation","message":"invalid input","fields":{"color_slot":"must be 1–6","target_date":"must not be in the past"}}}
```

## `PATCH /api/goals/:id`

Send any subset of the fields below. `"target_date": null` clears the date; leaving the key out keeps it. `currency` cannot be changed and returns `422`.

```json
{ "name": "Batumi", "target_minor": 650000, "target_date": "2027-08-31", "color_slot": 6, "archived": true }
```

→ `200` goal · `404` · `422`

## `GET /api/goals/:id/contributions?limit=100`

Lists contributions, newest first. `limit` is 1–500.

```json
{
  "items": [
    {
      "id": "5e6f7a8b-0000-4000-8000-00000000c001",
      "goal_id": "1a2b3c4d-0000-4000-8000-00000000a001",
      "user_id": "0b8c9a51-6e43-4c1e-a0ab-5f1f2c9b7d10",
      "amount_minor": -50000,
      "currency": "GEL",
      "note": "car repair",
      "created_at": "2026-12-13T10:05:00+04:00"
    }
  ]
}
```

→ `200` · `404`

## `POST /api/goals/:id/contributions`

```json
{ "amount_minor": 5000, "note": "+50 ₾ button" }
```

- **Amount:** `amount_minor` (integer) or a decimal `amount` (`"-500.00"` or `-500.00`), in the goal currency. Negative means a withdrawal; `0` is rejected.
- **Note:** optional, ≤ 500 characters.

`saved_minor` changes in a single atomic `UPDATE … WHERE saved_minor + amount >= 0`, so concurrent withdrawals can never take the fund below zero. The contribution row and the `audit_log` entry are written in the same transaction.

→ `201`

```json
{
  "contribution": { "id": "5e6f7a8b-0000-4000-8000-00000000c002", "goal_id": "1a2b3c4d-0000-4000-8000-00000000a001", "user_id": "0b8c9a51-6e43-4c1e-a0ab-5f1f2c9b7d10", "amount_minor": 5000, "currency": "GEL", "note": "+50 ₾ button", "created_at": "2026-12-13T10:06:00+04:00" },
  "goal": { "...goal object with the new saved_minor, pct, monthly_needed_minor, status..." }
}
```

Other responses:

- `422` `{"error":{"code":"validation","message":"invalid input","fields":{"amount_minor":"withdrawal exceeds saved amount"}}}`
- `409` goal archived
- `404`
