# Dashboard API

Owner: A4 (`internal/dashboard`). One request returns everything the dashboard renders
(design: `design/canvas/Main.dc.html`). Role **member**; session cookie required. Errors use the
standard envelope (see `docs/api/ledger.md`).

## GET /api/dashboard?month=YYYY-MM&scope=all&cur=GEL

| param | default | values |
|---|---|---|
| `month` | current Asia/Tbilisi month | `YYYY-MM` (past and future months work) |
| `scope` | `all` | `all` \| `personal` \| `household` (workspace tabs; visibility rules in `ledger.md`) |
| `cur` | the user's `display_currency` preference, else `GEL` | `GEL` \| `USD` \| `EUR` |

**Currency.** Every `*_minor` field without its own `currency` is in the response `currency`.
Totals are summed in GEL (`amount_gel_minor`, stamped at each transaction's date) and converted
once at the edge with the NBG rate for **today** (`rate_micros`, `rate_date`), half-even. Items
that have their own `amount_minor` + `currency` (recent transactions, bills, income) keep the
original amount and add `display_amount_minor`.

**Month selector.** `budget`, `hero` and `recent` follow `month`. `safe_to_spend` and `upcoming`
are always "as of now" (today's balance and the next 14 days), whatever month is selected.

Validation errors (422): `fields.month`, `fields.scope`, `fields.cur`.

### Response

Real output of the demo seed (`server seed-demo`) on 2026-12-13 with the salary rule paying on the
22nd. `hero.days`, `hero.pace`, `hero.forecast`, `budget.categories` and `recent` are cut to their
first entries here; the real response has all of them (13 / 31 / 19 / 6 / 6). `upcoming` is complete.

```json
{
  "month": "2026-12",
  "scope": "all",
  "currency": "GEL",
  "rate_micros": 1000000,
  "rate_date": "2026-12-13",
  "today": "2026-12-13",
  "safe_to_spend": {
    "safe_minor": 552188,
    "funds_minor": 582428,
    "bills_minor": 30240,
    "per_day_minor": 61354,
    "days_to_payday": 9,
    "next_payday": "2026-12-22",
    "payday_known": true,
    "expected_income": [
      {
        "occurrence_id": "8f0c2a4e-1d7b-4c36-9a51-0b6e4f2d9c11",
        "rule_id": "c1b2d3e4-5f60-4718-9a2b-3c4d5e6f7081",
        "source": "Salary",
        "due_date": "2026-12-22",
        "amount_minor": 350000,
        "currency": "GEL",
        "display_amount_minor": 350000,
        "scope": "household",
        "counted": false
      }
    ]
  },
  "budget": {
    "limit_minor": 279000,
    "carried_minor": 22470,
    "spent_minor": 181302,
    "remaining_minor": 120168,
    "pct": 60,
    "status": "ok",
    "days_left": 18,
    "categories": [
      {
        "category_id": "625a41a6-4158-4fca-a939-635fe1e2ab6a",
        "slug": "groceries",
        "color_slot": 1,
        "icon": "cart",
        "name_ka": "სურსათი",
        "name_en": "Groceries",
        "limit_minor": 45000,
        "carried_minor": 14750,
        "spent_minor": 17730,
        "available_minor": 42020,
        "pct": 30,
        "status": "ok",
        "rollover": true
      },
      {
        "category_id": "a655821e-ce77-4e51-ba05-b28b7d2c6b65",
        "slug": "utilities",
        "color_slot": 2,
        "icon": "bolt",
        "name_ka": "კომუნალურები",
        "name_en": "Utilities",
        "limit_minor": 140000,
        "carried_minor": 0,
        "spent_minor": 124500,
        "available_minor": 15500,
        "pct": 89,
        "status": "warning",
        "rollover": false
      }
    ]
  },
  "hero": {
    "days_in_month": 31,
    "days_elapsed": 13,
    "days": [
      {
        "date": "2026-12-01",
        "spent_minor": 120000,
        "cumulative_minor": 120000
      },
      {
        "date": "2026-12-02",
        "spent_minor": 8280,
        "cumulative_minor": 128280
      },
      {
        "date": "2026-12-03",
        "spent_minor": 0,
        "cumulative_minor": 128280
      }
    ],
    "even_daily_minor": 9725,
    "pace": [
      {
        "date": "2026-12-01",
        "budget_cumulative_minor": 9725
      },
      {
        "date": "2026-12-02",
        "budget_cumulative_minor": 19450
      },
      {
        "date": "2026-12-03",
        "budget_cumulative_minor": 29175
      }
    ],
    "forecast_month_end_minor": 432336,
    "forecast": [
      {
        "date": "2026-12-13",
        "cumulative_minor": 181302
      },
      {
        "date": "2026-12-14",
        "cumulative_minor": 195248
      },
      {
        "date": "2026-12-15",
        "cumulative_minor": 209195
      }
    ]
  },
  "recent": [
    {
      "id": "3be15010-d013-4395-a1d6-584f8577695d",
      "user_id": "0bb78367-7c22-42de-9c7d-4688aedc713d",
      "scope": "household",
      "kind": "expense",
      "amount_minor": 6000,
      "currency": "GEL",
      "fx_rate_micros": 1000000,
      "amount_gel_minor": 6000,
      "category_id": "11bd49f2-1831-4a52-855a-96c40ac1d791",
      "category": {
        "id": "11bd49f2-1831-4a52-855a-96c40ac1d791",
        "slug": "tickets",
        "color_slot": 5,
        "icon": "ticket",
        "name_ka": "ბილეთები და გართობა",
        "name_en": "Tickets & Events"
      },
      "merchant": "TKT.ge · Tbilisi Jazz Night",
      "note": "",
      "occurred_at": "2026-12-13T14:00:00+04:00",
      "source": "manual",
      "bill_id": null,
      "deleted_at": null,
      "created_at": "2026-12-13T17:49:04.424431+04:00",
      "updated_at": "2026-12-13T17:49:04.424431+04:00",
      "display_amount_minor": 6000
    },
    {
      "id": "3e516708-6dce-4ab5-a60c-73daaa21090a",
      "user_id": "0bb78367-7c22-42de-9c7d-4688aedc713d",
      "scope": "household",
      "kind": "expense",
      "amount_minor": 4500,
      "currency": "GEL",
      "fx_rate_micros": 1000000,
      "amount_gel_minor": 4500,
      "category_id": "a655821e-ce77-4e51-ba05-b28b7d2c6b65",
      "category": {
        "id": "a655821e-ce77-4e51-ba05-b28b7d2c6b65",
        "slug": "utilities",
        "color_slot": 2,
        "icon": "bolt",
        "name_ka": "კომუნალურები",
        "name_en": "Utilities"
      },
      "merchant": "Internet · Silknet",
      "note": "",
      "occurred_at": "2026-12-12T18:00:00+04:00",
      "source": "manual",
      "bill_id": "34423c88-d862-4c0f-a054-395c85b1d645",
      "deleted_at": null,
      "created_at": "2026-12-13T17:49:04.424431+04:00",
      "updated_at": "2026-12-13T17:49:04.424431+04:00",
      "display_amount_minor": 4500
    }
  ],
  "upcoming": [
    {
      "date": "2026-12-16",
      "kind": "event",
      "title": "Dentist · Aversi Clinic",
      "paid": false,
      "counted": false,
      "event_id": "demo-evt-dentist",
      "starts_at": "2026-12-16T11:00:00+04:00",
      "ends_at": "2026-12-16T12:00:00+04:00",
      "location": "Aversi Clinic, Vazha-Pshavela Ave"
    },
    {
      "date": "2026-12-18",
      "kind": "bill",
      "title": "Internet · Silknet",
      "amount_minor": 4500,
      "currency": "GEL",
      "display_amount_minor": 4500,
      "autopay": true,
      "paid": true,
      "counted": false,
      "category_slug": "utilities",
      "transaction_id": "3e516708-6dce-4ab5-a60c-73daaa21090a",
      "bill_id": "34423c88-d862-4c0f-a054-395c85b1d645"
    },
    {
      "date": "2026-12-20",
      "kind": "bill",
      "title": "Electricity · Telasi",
      "amount_minor": 6240,
      "currency": "GEL",
      "display_amount_minor": 6240,
      "autopay": true,
      "paid": false,
      "counted": true,
      "category_slug": "utilities",
      "bill_id": "1d8e9522-8c35-40ab-9e51-2c187cda4dee"
    },
    {
      "date": "2026-12-20",
      "kind": "event",
      "title": "Tbilisi Jazz Night",
      "amount_minor": 6000,
      "currency": "GEL",
      "display_amount_minor": 6000,
      "paid": true,
      "counted": false,
      "category_slug": "tickets",
      "transaction_id": "3be15010-d013-4395-a1d6-584f8577695d",
      "event_id": "demo-evt-jazz",
      "starts_at": "2026-12-20T20:00:00+04:00",
      "ends_at": "2026-12-20T22:30:00+04:00",
      "location": "Tbilisi Concert Hall"
    },
    {
      "date": "2026-12-21",
      "kind": "bill",
      "title": "Car loan",
      "amount_minor": 24000,
      "currency": "GEL",
      "display_amount_minor": 24000,
      "autopay": true,
      "paid": false,
      "counted": true,
      "category_slug": "transport",
      "bill_id": "147c8cb5-4ea7-4a5d-b1ea-eb9ac90940cd"
    },
    {
      "date": "2026-12-22",
      "kind": "income",
      "title": "Salary",
      "amount_minor": 350000,
      "currency": "GEL",
      "display_amount_minor": 350000,
      "counted": false,
      "occurrence_id": "8f0c2a4e-1d7b-4c36-9a51-0b6e4f2d9c11"
    },
    {
      "date": "2026-12-23",
      "kind": "event",
      "title": "Family dinner",
      "paid": false,
      "counted": false,
      "event_id": "demo-evt-dinner",
      "starts_at": "2026-12-23T19:30:00+04:00",
      "ends_at": "2026-12-23T21:30:00+04:00",
      "location": "Shavi Lomi"
    }
  ]
}
```

### Field notes

**safe_to_spend** — rules in `ledger.md` › Safe-to-Spend. Hero card: big number `safe_minor`,
"a day until payday · N days" = `per_day_minor` / `days_to_payday`, breakdown
`funds_minor − bills_minor = safe_minor`. `expected_income` is greyed "not counted until received"
(`counted` is always `false`). `payday_known: false` means no income rule; `next_payday` is then
the 1st of next month.

**budget** — totals of the month's envelopes for the selected `scope`
(`remaining = limit + carried − spent`, `pct`/`status` as envelopes: warning ≥ 85 %, over > 100 %).
`days_left` = days after today until month end (current month), 0 for past months, all days for
future months. `categories` lists all 6 categories in palette order (for the segmented bar use
`spent_minor` / `limit_minor + carried_minor`).

**hero** — supports both chart metrics:
- `daily`: bars/line of `days[].spent_minor` against the flat `even_daily_minor`
  (= (limit + carried) / days_in_month).
- `pace`: `days[].cumulative_minor` against `pace[].budget_cumulative_minor` (linear to the full
  budget on the last day), plus the dashed `forecast` from today to month end ending at
  `forecast_month_end_minor` (= spent so far × days_in_month / days_elapsed, run-rate).

`days` covers day 1 … today for the current month, the whole month for past months, and is empty
for future months. `pace` always has every day. Past months: `forecast` is empty and
`forecast_month_end_minor` = the month's actual total. Future months: both empty / 0.

**recent** — the 6 latest visible, non-deleted transactions with `occurred_at` in the selected
month (newest first): the full transaction object (original `amount_minor` + `currency`, category
info) plus `display_amount_minor` (= `amount_gel_minor` converted to `currency`). Show the original
amount as the secondary line when `currency` differs from the response currency.

**upcoming** — today … today + 13 (14 days), sorted by date, then bills, events, income. Kinds:
- `bill`: visible active bills. `paid` = linked expense exists in that month (then
  `transaction_id` is set when that expense is visible to you); `counted: true` when it is unpaid
  and due before `next_payday` (it is part of `bills_minor`). `autopay` → "Autopay" / "Manual".
- `income`: unconfirmed income occurrences; always `counted: false` (greyed).
- `event`: the caller's own linked/synced Google Calendar events (`calendar_links`, cancelled ones
  hidden). When linked to a visible expense: `paid: true` ("Paid · linked to expense"),
  `transaction_id`, amount and `category_slug`. Events are never counted.

Optional fields are omitted when they don't apply (`amount_minor`, `currency`,
`display_amount_minor`, `autopay`, `paid`, `category_slug`, `transaction_id`, `bill_id`,
`occurrence_id`, `event_id`, `starts_at`, `ends_at`, `location`).
