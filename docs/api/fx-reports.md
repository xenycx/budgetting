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
- Every response carries `scope`, `currency` and `fx_rate_micros` (`1000000` for GEL). Exceptions: `goals-history` and `members` have no `scope` (goals have none; members always counts household rows), so they carry only `currency` and `fx_rate_micros` and ignore `?scope=`.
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

## GET /api/reports/categories-by-month

Expense spending per category per month for the N months ending at `end`, oldest first (stacked bars / category trend lines).

| Query | Default | Meaning |
|---|---|---|
| `months` | `6` | 1–24 (422 `fields.months`) |
| `end` | current month | Last month of the window, `YYYY-MM` (422 `fields.end`). This endpoint reads `end`, not `period`. |
| `scope`, `cur` | | As above |

- `months` lists the window's months. Every category's `months` array has one entry per window month, zero-filled, in the same order.
- `categories` lists only categories with spending in the window (archived ones included). It is sorted by `total_minor` descending; ties go by the category's seed order, then slug. It is `[]` when nothing was spent.
- `totals` has the sum of all categories per month.
- Uncategorised spending would show as `"category_id": null, "slug": "other", "color_slot": 0, "name_ka": "სხვა", "name_en": "Other"`. `color_slot` 0 means neutral (outside the 1–6 palette). The schema requires a category on every expense today, so this does not occur in practice.

```http
GET /api/reports/categories-by-month?months=6&end=2026-12
```
```json
{
  "scope": "all",
  "currency": "GEL",
  "fx_rate_micros": 1000000,
  "months": ["2026-07", "2026-08", "2026-09", "2026-10", "2026-11", "2026-12"],
  "categories": [
    { "category_id": "f17c…", "slug": "health", "color_slot": 6, "name_ka": "ჯანმრთელობა", "name_en": "Health",
      "months": [
        { "month": "2026-07", "spent_minor": 0 },
        { "month": "2026-08", "spent_minor": 0 },
        { "month": "2026-09", "spent_minor": 0 },
        { "month": "2026-10", "spent_minor": 0 },
        { "month": "2026-11", "spent_minor": 40000 },
        { "month": "2026-12", "spent_minor": 700 }
      ],
      "total_minor": 40700 },
    { "category_id": "c913…", "slug": "dining", "color_slot": 4, "name_ka": "კვება", "name_en": "Dining",
      "months": [
        { "month": "2026-07", "spent_minor": 0 },
        { "month": "2026-08", "spent_minor": 0 },
        { "month": "2026-09", "spent_minor": 0 },
        { "month": "2026-10", "spent_minor": 0 },
        { "month": "2026-11", "spent_minor": 0 },
        { "month": "2026-12", "spent_minor": 25500 }
      ],
      "total_minor": 25500 }
  ],
  "totals": [
    { "month": "2026-07", "spent_minor": 0 },
    { "month": "2026-08", "spent_minor": 0 },
    { "month": "2026-09", "spent_minor": 0 },
    { "month": "2026-10", "spent_minor": 0 },
    { "month": "2026-11", "spent_minor": 41000 },
    { "month": "2026-12", "spent_minor": 62200 }
  ]
}
```
`categories` is shortened here (transport and groceries follow).

## GET /api/reports/top-merchants

The period's expenses grouped by merchant (top merchants list).

| Extra query | Default | Meaning |
|---|---|---|
| `limit` | `8` | 1–50 (422 `fields.limit`) |

- Merchants are grouped after trimming spaces, ignoring case: `"Carrefour"` and `"  carrefour "` are one merchant. Expenses with an empty or blank merchant are left out of `items`.
- `merchant` is the trimmed spelling of that merchant's most recent transaction.
- `count` is the number of transactions.
- `category_slug` is the category used most often for the merchant. Ties go to the category with more spending, then alphabetically by slug.
- `total_minor` is **all** of the period's expenses, including those without a merchant. `share_pct` = spent / total × 100, an integer rounded half-even, computed in GEL. Shares don't have to add up to 100.
- `items` is sorted by `spent_minor` descending, then `count` descending, then name. It is `[]` when there are none.

```http
GET /api/reports/top-merchants?period=2026-12
```
```json
{
  "period": "2026-12",
  "items": [
    { "merchant": "carrefour", "count": 3, "spent_minor": 9000, "category_slug": "groceries", "share_pct": 53 },
    { "merchant": "Aversi",    "count": 1, "spent_minor": 2000, "category_slug": "health",    "share_pct": 12 },
    { "merchant": "Bolt",      "count": 1, "spent_minor": 1500, "category_slug": "transport", "share_pct": 9 }
  ],
  "total_minor": 17000,
  "scope": "all",
  "currency": "GEL",
  "fx_rate_micros": 1000000
}
```

`?cur=USD` with USD at 2.5000: `"spent_minor": 3600` for carrefour, `"total_minor": 6800`; `share_pct` stays 53.

## GET /api/reports/compare

This period's spending per category vs the previous month.

- **Current month** (`to_date: true`): day 1 through today (today included) is compared with the same number of days at the start of the previous month. `days` is the number of elapsed days including today. If the previous month is shorter, the whole previous month is used (March 31 compares with all of February).
- **Any other month** (`to_date: false`): full month vs full previous month. `days` is the number of days in `period`.
- `previous` is the month compared with (`YYYY-MM`).
- `delta_pct` = (current − previous) / previous × 100, an integer rounded half-even, computed in GEL. It can be negative. It is `null` when previous is 0.
- `categories` lists every category with spending in either window. It is sorted by `current_minor` descending, then `previous_minor` descending, then seed order. It is `[]` when there is none. Uncategorised spending uses the same `"other"` labels as categories-by-month.
- `total` sums all categories.

```http
GET /api/reports/compare?period=2026-12
```
```json
{
  "period": "2026-12",
  "previous": "2026-11",
  "to_date": true,
  "days": 13,
  "total": { "current_minor": 62200, "previous_minor": 2000, "delta_pct": 3010 },
  "categories": [
    { "category_id": "c913…", "slug": "dining",    "color_slot": 4, "name_ka": "კვება",       "name_en": "Dining",
      "current_minor": 25500, "previous_minor": 0,    "delta_pct": null },
    { "category_id": "a2f7…", "slug": "transport", "color_slot": 3, "name_ka": "ტრანსპორტი",  "name_en": "Transport",
      "current_minor": 21000, "previous_minor": 0,    "delta_pct": null },
    { "category_id": "5b0c…", "slug": "groceries", "color_slot": 1, "name_ka": "სურსათი",     "name_en": "Groceries",
      "current_minor": 15000, "previous_minor": 0,    "delta_pct": null },
    { "category_id": "f17c…", "slug": "health",    "color_slot": 6, "name_ka": "ჯანმრთელობა", "name_en": "Health",
      "current_minor": 700,   "previous_minor": 2000, "delta_pct": -65 }
  ],
  "scope": "all",
  "currency": "GEL",
  "fx_rate_micros": 1000000
}
```

Past month (`?period=2026-11`): `"previous": "2026-10"`, `"to_date": false`, `"days": 30`.

`?cur=USD` with USD at 2.5000: `"total": {"current_minor": 24880, "previous_minor": 800, "delta_pct": 3010}`.

## GET /api/reports/goals-history

Saved amount of each non-archived goal at the end of each of the last N months, oldest first (goal progress lines). Goals are household-wide, so there is no `scope` and no `period`: the window always ends at the current month.

| Query | Default | Meaning |
|---|---|---|
| `months` | `12` | 1–24 (422 `fields.months`) |
| `cur` | `GEL` | Display currency (422 `fields.cur`) |

- Each goal has one point per month in `months`. The last point (current month) is the goal's current `saved_minor`. Earlier points are worked backwards: current saved − net contributions (withdrawals are negative) made after that month ended, Asia/Tbilisi. A saved amount not covered by contributions therefore shows in every month since the goal was created.
- Months that ended before the goal was created are 0. Points are never below 0.
- Goals are listed in creation order. `goals` is `[]` when there are none.
- Each goal has its own currency. `target_minor` and `saved_minor` are converted from the goal's currency to `cur` at **today's** NBG rates, through GEL, rounded once half-even. A goal already in `cur` is not converted. A rate that can't be obtained, for `cur` or for a goal's currency, gives 502 `upstream`.

```http
GET /api/reports/goals-history?months=4
```
```json
{
  "currency": "GEL",
  "fx_rate_micros": 1000000,
  "months": ["2026-09", "2026-10", "2026-11", "2026-12"],
  "goals": [
    { "id": "0d6e…", "name": "Car", "color_slot": 2, "target_minor": 100000,
      "points": [
        { "month": "2026-09", "saved_minor": 10000 },
        { "month": "2026-10", "saved_minor": 25000 },
        { "month": "2026-11", "saved_minor": 35000 },
        { "month": "2026-12", "saved_minor": 30000 }
      ] },
    { "id": "7a19…", "name": "Trip", "color_slot": 3, "target_minor": 125000,
      "points": [
        { "month": "2026-09", "saved_minor": 0 },
        { "month": "2026-10", "saved_minor": 0 },
        { "month": "2026-11", "saved_minor": 50000 },
        { "month": "2026-12", "saved_minor": 50000 }
      ] }
  ]
}
```
"Trip" is a USD goal (target $500.00, saved $200.00, created 2026-11-20) shown in GEL at 2.5000. With `?cur=USD` it is returned unchanged (`"target_minor": 50000`) and "Car" becomes `"target_minor": 40000` with points 4000, 10000, 14000, 12000.

## GET /api/reports/members

Household spending per person for the period (Family page). Only `scope = 'household'` expenses count. Personal rows are never included, not even the caller's. There is no `scope` parameter.

| Query | Default | Meaning |
|---|---|---|
| `period` | current month | `YYYY-MM` (422 `fields.period`) |
| `cur` | `GEL` | Display currency (422 `fields.cur`) |

- `items` lists every current member: the ADMIN, and each MEMBER whose email is on the whitelist, even with zero spending. A user who is no longer a member is listed only if they have household spending in the period, so the items always add up to `total_minor`.
- `count` is the number of household expenses the person entered.
- `share_pct` = spent / total × 100, an integer rounded half-even, computed in GEL. It is 0 when the total is 0.
- Sorted by `spent_minor` descending, then name, then email.

```http
GET /api/reports/members?period=2026-12
```
```json
{
  "currency": "GEL",
  "fx_rate_micros": 1000000,
  "period": "2026-12",
  "total_minor": 59200,
  "items": [
    { "user_id": "3f2a…", "name": "A", "email": "a@example.ge", "avatar_url": "", "spent_minor": 38200, "count": 3, "share_pct": 65 },
    { "user_id": "91bc…", "name": "B", "email": "b@example.ge", "avatar_url": "", "spent_minor": 21000, "count": 1, "share_pct": 35 },
    { "user_id": "c07d…", "name": "C", "email": "c@example.ge", "avatar_url": "https://lh3.googleusercontent.com/…", "spent_minor": 0, "count": 0, "share_pct": 0 }
  ]
}
```

`?cur=USD` with USD at 2.5000: `"total_minor": 23680`, A `15280`, B `8400`; `share_pct` unchanged.

Report errors, for example:
- `{"error":{"code":"validation","message":"invalid input","fields":{"scope":"must be all, personal or household"}}}`
- `fields.period`: "must be YYYY-MM"
- `fields.cur`: "must be GEL, USD or EUR"
- `fields.months`: "must be an integer from 1 to 24" (cashflow, categories-by-month, goals-history)
- `fields.end`: "must be YYYY-MM" (categories-by-month)
- `fields.limit`: "must be an integer from 1 to 50" (top-merchants)
- categories-by-month, top-merchants and goals-history report several bad parameters together, e.g. `{"fields":{"end":"must be YYYY-MM","months":"must be an integer from 1 to 24"}}`
- 502 `{"error":{"code":"upstream","message":"exchange rates unavailable"}}`, only when `cur` is not GEL (goals-history: also when a goal's own currency needs a rate that can't be obtained)
