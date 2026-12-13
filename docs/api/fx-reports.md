# FX rates & reports API

Owner: `internal/fx`, `internal/reports`. All endpoints need a signed-in member (ADMIN or MEMBER) and are `GET`, so no CSRF header is needed. Paths are under `/api`.

Common rules:
- Money is integer minor units (`*_minor`). FX rates are integer micros: GEL per 1 unit × 1 000 000.
- Dates are `YYYY-MM-DD` and months `YYYY-MM`, both in Asia/Tbilisi.
- Errors use the standard envelope: `{"error":{"code":"…","message":"…","fields":{…}}}`.

| Status | code | When |
|---|---|---|
| 401 | `unauthorized` | not signed in |
| 409 | `setup_required` | no admin exists yet |
| 422 | `validation` | bad query parameter; `fields` names the parameter |
| 502 | `upstream` | NBG is unreachable and no stored rate exists; for reports, also when `cur` needs a rate that can't be obtained |
| 500 | `internal` | anything else (no details) |

---

## GET /api/fx/rates

Official National Bank of Georgia rates.

| Query | Default | Meaning |
|---|---|---|
| `date` | today | `YYYY-MM-DD`. Future dates use today. |
| `all` | — | `1` returns every currency NBG publishes (42). The default returns only USD and EUR. |

- `date` in the response is the NBG **validity day** of the rates. It is the latest day on or before `requested_date`. On weekends and holidays it is earlier, because the last official rate stays in force.
- `rates` is sorted USD, EUR, then the rest alphabetically.
- If nothing is stored within the 7 days before the requested day, the server fetches that day from NBG on demand. If NBG fails, it uses the latest older stored rate. If no rate is stored at all, it returns 502 `upstream`.

```http
GET /api/fx/rates
```
```json
{
  "date": "2026-12-12",
  "requested_date": "2026-12-13",
  "source": "nbg",
  "rates": [
    { "code": "USD", "rate_micros": 2587600 },
    { "code": "EUR", "rate_micros": 2802900 }
  ]
}
```

`GET /api/fx/rates?date=2026-12-06&all=1` has the same shape, with `"date": "2026-12-05"` and 42 rates. NBG's quantity is already divided out. For example, JPY is quoted per 100 units (1.6050), and it becomes `{"code":"JPY","rate_micros":16050}`.

Errors: 422 `{"error":{"code":"validation","message":"invalid input","fields":{"date":"must be YYYY-MM-DD"}}}` · 502 `{"error":{"code":"upstream","message":"exchange rates unavailable"}}`

---

## Reports — common query parameters

| Query | Default | Meaning |
|---|---|---|
| `period` | current month | `YYYY-MM` (422 `fields.period` otherwise) |
| `scope` | `all` | `all` = household rows + your personal rows; `personal` = your personal rows; `household` = household rows (422 `fields.scope`) |
| `cur` | `GEL` | Display currency: `GEL`, `USD` or `EUR`, case-insensitive (422 `fields.cur`) |

How the numbers are built:
- Every figure is a sum of `amount_gel_minor` over non-deleted transactions, bucketed by Asia/Tbilisi day or month.
- With `cur=USD|EUR`, each figure is converted on its own from its GEL value at **today's** NBG rate, rounding half-even. Because of that, sums such as Σ days = cumulative, or income − spending = net, can be off by 1 minor unit after conversion. They are exact in GEL. Percentages and statuses are always computed in GEL.
- Every response carries `scope`, `currency` and `fx_rate_micros` (`1000000` for GEL).
- Envelopes (budgets) have no scope. `budget_minor` and the limits are household-wide for every `scope`, so `scope=personal` compares your personal spending against the household budget.

## GET /api/reports/pace

Spending pace with the even budget line and a month-end forecast (HeroChart `pace` metric, PaceChart).

- `budget_minor` is Σ (`limit_minor` + `carried_minor`) of the period's envelopes.
- `days` lists actual spending per day, with `cumulative_minor` running from day 1:
  - current month: day 1 to today
  - past month: every day
  - future month: `[]`
- `budget_pace` has one point per day of the month: budget × d / days_in_month, rounded half-even.
- `forecast` is only set for the current month (`null` for past and future months):
  - `method` is `"run_rate"`.
  - Elapsed days include today.
  - `month_end_minor` = spent × days_in_month / today.
  - `points` run from today to the last day, with value spent × d / today. The first point equals today's cumulative spending.
- `today` is `null` unless `period` is the current month.
- `spent_minor` is spent through today (current month) or the whole month (past month).
- `status`:
  - current month: compares spending to `budget_pace` at today. Within ±5 % is `on_pace`, above is `over`, below is `under`.
  - past month: `over` if spent > budget, `on_pace` if spent ≥ 95 % of budget, else `under`.
  - future month: `on_pace`.
  - A zero budget with any spending is `over`.

```http
GET /api/reports/pace?period=2026-12&scope=all
```
```json
{
  "period": "2026-12",
  "days_in_month": 31,
  "today": "2026-12-13",
  "budget_minor": 155000,
  "spent_minor": 62200,
  "days": [
    { "date": "2026-12-01", "spent_minor": 12700, "cumulative_minor": 12700 },
    { "date": "2026-12-02", "spent_minor": 0,     "cumulative_minor": 12700 },
    { "date": "2026-12-13", "spent_minor": 3000,  "cumulative_minor": 62200 }
  ],
  "budget_pace": [
    { "date": "2026-12-01", "cumulative_minor": 5000 },
    { "date": "2026-12-13", "cumulative_minor": 65000 },
    { "date": "2026-12-31", "cumulative_minor": 155000 }
  ],
  "forecast": {
    "method": "run_rate",
    "month_end_minor": 148323,
    "points": [
      { "date": "2026-12-13", "cumulative_minor": 62200 },
      { "date": "2026-12-14", "cumulative_minor": 66985 },
      { "date": "2026-12-31", "cumulative_minor": 148323 }
    ]
  },
  "status": "on_pace",
  "scope": "all",
  "currency": "GEL",
  "fx_rate_micros": 1000000
}
```
The arrays above are shortened. In real responses, `days` has one entry per day through today (13 here), `budget_pace` one per day of the month (31), and `forecast.points` one per day from today to month end (19).

Past month (`?period=2026-11`): `"today": null`, `"forecast": null`, and 30 `days`.

`?cur=USD` with USD at 2.5000 gives `"currency":"USD"`, `"fx_rate_micros":2500000`, `"budget_minor":62000`, `"spent_minor":24880` and `"month_end_minor":59329`.

## GET /api/reports/budget-vs-actual

One item per active category, in seed order, plus archived categories that have an envelope or spending in the period (BudgetVsActual paired bars).

- `available_minor` = limit + carried − spent. It can be negative.
- `pct` = spent / (limit + carried) × 100, as an integer rounded half-even. It is `null` when limit + carried = 0.
- `status` is checked in this order:
  1. `over` when available < 0
  2. `warning` when spent ≥ 85 % of (limit + carried); this is an exact comparison, so a rounded `pct` of 85 can still be `ok`
  3. otherwise `ok`
- `totals` uses the same fields and rules over all items.

```http
GET /api/reports/budget-vs-actual?period=2026-12
```
```json
{
  "period": "2026-12",
  "items": [
    { "category_id": "5b0c…", "slug": "groceries", "color_slot": 1, "name_ka": "სურსათი", "name_en": "Groceries",
      "limit_minor": 100000, "carried_minor": 5000, "spent_minor": 15000, "available_minor": 90000, "pct": 14, "status": "ok" },
    { "category_id": "8e41…", "slug": "utilities", "color_slot": 2, "name_ka": "კომუნალურები", "name_en": "Utilities",
      "limit_minor": 0, "carried_minor": 0, "spent_minor": 0, "available_minor": 0, "pct": null, "status": "ok" },
    { "category_id": "a2f7…", "slug": "transport", "color_slot": 3, "name_ka": "ტრანსპორტი", "name_en": "Transport",
      "limit_minor": 20000, "carried_minor": 0, "spent_minor": 21000, "available_minor": -1000, "pct": 105, "status": "over" },
    { "category_id": "c913…", "slug": "dining", "color_slot": 4, "name_ka": "კვება", "name_en": "Dining",
      "limit_minor": 30000, "carried_minor": 0, "spent_minor": 25500, "available_minor": 4500, "pct": 85, "status": "warning" },
    { "category_id": "d0aa…", "slug": "tickets", "color_slot": 5, "name_ka": "ბილეთები და გართობა", "name_en": "Tickets & Events",
      "limit_minor": 0, "carried_minor": 0, "spent_minor": 0, "available_minor": 0, "pct": null, "status": "ok" },
    { "category_id": "f17c…", "slug": "health", "color_slot": 6, "name_ka": "ჯანმრთელობა", "name_en": "Health",
      "limit_minor": 0, "carried_minor": 0, "spent_minor": 700, "available_minor": -700, "pct": null, "status": "over" }
  ],
  "totals": { "limit_minor": 150000, "carried_minor": 5000, "spent_minor": 62200, "available_minor": 92800, "pct": 40, "status": "ok" },
  "scope": "all",
  "currency": "GEL",
  "fx_rate_micros": 1000000
}
```
`category_id` values are full UUIDs; they are shortened here.

## GET /api/reports/cashflow

Income vs spending for the N months ending at `period`, oldest first (IncomeVsSpending grouped bars).

| Extra query | Default | Meaning |
|---|---|---|
| `months` | `6` | 1–24 (422 `fields.months`) |

- Income is the sum of `kind=income` transactions. These are confirmed income only; expected income is never counted.
- Spending is the sum of `kind=expense` transactions.
- `net_minor` = income − spending.
- `is_past` is true for months before the current month, and `is_current` for the current month. Future months have both false.

```http
GET /api/reports/cashflow?period=2026-12&months=6
```
```json
{
  "period": "2026-12",
  "months": [
    { "period": "2026-07", "income_minor": 0,      "spending_minor": 0,     "net_minor": 0,      "is_past": true,  "is_current": false },
    { "period": "2026-08", "income_minor": 0,      "spending_minor": 0,     "net_minor": 0,      "is_past": true,  "is_current": false },
    { "period": "2026-09", "income_minor": 0,      "spending_minor": 0,     "net_minor": 0,      "is_past": true,  "is_current": false },
    { "period": "2026-10", "income_minor": 0,      "spending_minor": 0,     "net_minor": 0,      "is_past": true,  "is_current": false },
    { "period": "2026-11", "income_minor": 300000, "spending_minor": 41000, "net_minor": 259000, "is_past": true,  "is_current": false },
    { "period": "2026-12", "income_minor": 360000, "spending_minor": 62200, "net_minor": 297800, "is_past": false, "is_current": true }
  ],
  "scope": "all",
  "currency": "GEL",
  "fx_rate_micros": 1000000
}
```

Report errors, for example:
- `{"error":{"code":"validation","message":"invalid input","fields":{"scope":"must be all, personal or household"}}}`
- `fields.period`: "must be YYYY-MM"
- `fields.cur`: "must be GEL, USD or EUR"
- `fields.months`: "must be an integer from 1 to 24"
- 502 `{"error":{"code":"upstream","message":"exchange rates unavailable"}}`, only when `cur` is not GEL
