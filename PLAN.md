# Budgetting — build plan

The source of truth for building the app. Read this first, then open the design canvas for visuals.

- **Design canvas (Claude artifact):** slug `659ab0ca-534b-4bbe-81ee-d1ee249381e8` — https://claude.ai/artifact/DYhX1siVnmCXZqFXnxjmqy
  Read its files with the artifacts `read_file` tool. Local copies of every artboard are in `design/canvas/`.

| Artboard | File | What it defines |
|---|---|---|
| Dashboard | `project/Main.dc.html` | Safe-to-Spend hero + chart, budget card, recent, next 14 days, Add Entry modal, undo toast, AI drawer with confirmation cards, Customize panel (themes, chart, widgets) |
| Budgets | `project/Budgets.dc.html` | Envelopes with limits + rollover, pace/forecast, budget vs actual, income vs spending, goals |
| Login | `project/Login.dc.html` | `/login` states: idle, redirecting, signed in, not invited, no admin yet |
| Setup | `project/Setup.dc.html` | `/setup` wizard: credentials with per-field verification, first sign-in = ADMIN, whitelist, preferences |
| Income | `project/Income.dc.html` | Payday confirmation, static rules (auto / 1-click), dynamic income |
| Build plan | `project/GinPlan.dc.html` | Visual summary of this file |

The prototypes are behaviour references, not code to port: rebuild them as React components against the real API.

---

## 1. Product requirements (from the original brief)

Bilingual (Georgian `ka` default, English `en`) personal & household budgeting web app with Google OAuth, two-way Google Calendar integration and an AI multimodal agent.

**Design constraints**
1. Minimal, high-craft dark glass UI (Apple Weather / Notion / Linear). Obsidian background, translucent surfaces with blur, 1px light borders, no neon purple/blue gradients.
2. Fonts: Noto Sans Georgian (ka), Inter (en), JetBrains Mono with `font-variant-numeric: tabular-nums` for every financial figure. `line-height: 1.5` everywhere so Georgian never clips.
3. No chat-first bottleneck: the dashboard shows Safe-to-Spend, monthly budget progress, recent transactions and a 2-click "+ Add Entry" modal. The AI agent lives in a slide-over drawer / command bar (`Cmd/Ctrl + K`).
4. Human-in-the-loop AI: every AI tool call that creates, edits or deletes a transaction or calendar event shows a compact confirmation card with exact parameters (or runs with an immediate 5-second Undo). Never mutate silently.
5. Money stored as integer minor units (tetri / cents). GEL ₾, USD $, EUR € with conversion from the National Bank of Georgia API `https://nbg.gov.ge/gw/api/ct/monetarypolicy/currencies/ka/json/`.

**Core features**
1. **Setup & admin gate:** no admin in PostgreSQL → redirect to `/setup`. Step 1 verify Google OAuth credentials (`GOOGLE_CLIENT_ID`, `GOOGLE_CLIENT_SECRET`, `calendar.events` scope) and the AI provider key (encrypted at rest). Step 2 sign in with Google; first user becomes `ADMIN`; admin whitelists household emails as `MEMBER`. Step 3 primary currency (GEL), language (ka default), opening cash balance.
2. **Income engine:** static recurring rules (monthly / bi-weekly, amount, currency, source) with automatic or 1-click confirmation on payday; dynamic ad-hoc income. **Safe-to-Spend = confirmed funds − fixed bills due before next payday**; unreceived income is never counted.
3. **AI agent + vision-to-calendar:** text and image input (receipts, bank transfer screenshots, TKT.ge / Biletebi.ge tickets, flight/bus tickets). Extract `{ amount, currency, merchant, category, transactionDate, isEventTicket, eventTitle, eventStartDateTime, eventEndDateTime, location }`. If `isEventTicket`, stage a budget expense AND a Google Calendar event linked to it. Tools: `createTransaction`, `updateTransaction`, `deleteTransaction`, `queryBudgetSummary`, `listCalendarEvents`, `createCalendarEvent`, `updateCalendarEvent`, `deleteCalendarEvent`.
4. **Deployment:** complete PostgreSQL schema, `.env.example`, `docker-compose.yml` for a VPS. Seed categories: Groceries/სურსათი, Utilities/კომუნალურები, Transport/ტრანსპორტი, Dining/კვება, Tickets & Events/ბილეთები და გართობა, Health/ჯანმრთელობა.

## 2. Added in design review

1. **Login page `/login`** — the app's own screen with a "Continue with Google" button. Real app uses Google's official branded button asset (per Google identity branding guidelines); never draw a fake Google form. States: idle → redirecting → (a) signed in → dashboard, (b) "this Google account isn't on the household list", (c) no admin yet → link to `/setup`. Shows what is requested from Google (name + email, `calendar.events`) and why.
2. **Colour, themes and user styling** — five theme presets (§6.2) that change accent, ambient glow and surface tint; fixed, colour-blind-validated category palette; Customize panel: theme, hero-chart metric (daily spending / pace vs budget), chart type (area / line / bars), widget visibility. Saved per user.
3. **Custom charts** — hand-built SVG chart kit (§6.5), animated, with hover readouts.
4. **Budgeting depth** — envelopes (per-category monthly limits) with optional rollover of unspent money, pace + month-end forecast, budget vs actual, income vs spending by month, savings goals (sinking funds) with monthly-needed math, alerts at 85 % of a category.
5. **Month selector + workspace filter** on the dashboard (All / Personal / Household); transactions carry an owner scope.

---

## 3. Architecture

- **Backend:** Go 1.23+, Gin, `pgx/v5` + `sqlc`, `golang-migrate`, `golang.org/x/oauth2` + `google.golang.org/api/calendar/v3`, `robfig/cron/v3`, `log/slog`.
- **AI:** provider adapter interface; default Anthropic (official Go SDK `github.com/anthropics/anthropic-sdk-go`, current Claude models, vision + tool use, streaming). Use the `claude-api` skill when implementing.
- **Frontend:** React + TypeScript + Vite, Motion (framer-motion) for animation, `d3-scale` + `d3-shape` for chart geometry (no chart library), i18n via a typed dictionary (ka/en), built to `web/dist` and embedded with `go:embed`. Gin serves the SPA and the API from one binary.
- **Deploy:** `docker-compose.yml` with `app` (multi-stage: node → go → distroless), `postgres:16`, `caddy` (TLS). Nightly `pg_dump` volume.

```
cmd/server/main.go          boot, config, DI, graceful shutdown
internal/
  config/                   env → typed config
  db/ migrations/ queries/  sqlc + golang-migrate
  money/                    Minor int64, FX micros, rounding
  crypto/                   AES-256-GCM sealing for secrets
  auth/                     Google OAuth, sessions, CSRF, RBAC
  setup/                    setup gate + wizard
  ledger/                   transactions, envelopes, Safe-to-Spend
  income/                   rules, occurrences, scheduler
  goals/                    savings goals
  reports/                  pace, forecast, trends
  fx/                       NBG client + daily cache
  calendar/                 Calendar v3, push channel, sync
  agent/                    LLM adapter, tools, pending actions
  prefs/                    user preferences (theme, charts, widgets)
  httpapi/                  Gin routers, middleware, SSE
web/                        React app (src/design, src/charts, src/pages)
deploy/                     docker-compose.yml, Caddyfile, .env.example
design/canvas/              prototype artboards (reference only)
```

## 4. Data model (PostgreSQL)

All money columns `BIGINT` minor units + `CHAR(3)` currency. FX rates `BIGINT` micros (rate × 1 000 000) per 1 unit.

- `users` (id, google_sub UNIQUE, email UNIQUE, name, role ADMIN|MEMBER, locale, created_at)
- `member_whitelist` (email PK, invited_by, created_at)
- `app_settings` (key PK, value_sealed BYTEA, updated_at) — Google client secret, AI key; sealed with AES-256-GCM using `APP_ENCRYPTION_KEY`
- `oauth_tokens` (user_id PK, refresh_token_sealed, scopes, expiry)
- `sessions` (id, user_id, csrf, expires_at)
- `categories` (id, slug, color_slot 1–6, icon, sort) + `category_i18n` (category_id, locale, name)
- `household_settings` (primary_currency, opening_balance_minor, payday rules ref)
- `transactions` (id, user_id, scope personal|household, kind expense|income, amount_minor, currency, fx_rate_micros, amount_gel_minor, category_id, merchant, note, occurred_at, source manual|agent|income_rule, deleted_at, created_at)
- `bills` (id, name, amount_minor, currency, due_rule, autopay, category_id, active)
- `income_rules` (id, source, amount_minor, currency, cadence monthly|biweekly, anchor_day / anchor_date, auto_confirm)
- `income_occurrences` (id, rule_id, due_date, status expected|confirmed|skipped, transaction_id)
- `envelopes` (id, period YYYY-MM, category_id, limit_minor, rollover BOOL, carried_minor) — UNIQUE(period, category_id)
- `goals` (id, name, target_minor, saved_minor, target_date, color_slot) + `goal_contributions` (id, goal_id, amount_minor, transaction_id, created_at)
- `fx_rates` (date, code, rate_micros, PRIMARY KEY(date, code))
- `calendar_links` (event_id, calendar_id, transaction_id, etag, updated_at)
- `calendar_sync` (calendar_id, sync_token, channel_id, resource_id, channel_expiry)
- `pending_actions` (id, user_id, tool, params JSONB, status staged|confirmed|rejected|undone|expired, inverse JSONB, created_at, confirmed_at)
- `audit_log` (id, user_id, actor user|agent|system, action, entity, entity_id, before JSONB, after JSONB, at)
- `user_preferences` (user_id PK, theme, chart JSONB {metric, type}, widgets JSONB, locale, display_currency)

Seed the 6 categories with ka/en names and colour slots in the order of §6.3.

## 5. API (Gin)

| Method | Path | Role | Does |
|---|---|---|---|
| GET | /api/setup/status | public | `{needsSetup}` → SPA routes to /setup or /login |
| POST | /api/setup/verify/{google,ai} | setup only | verify one credential, returns per-field status |
| POST | /api/setup/credentials | setup only | seal + store credentials |
| GET | /auth/google/login, /auth/google/callback | public | OAuth (openid, email, profile, calendar.events); first user → ADMIN; non-whitelisted → `/login?error=not_invited` |
| POST | /auth/logout | member | end session |
| GET/POST/DELETE | /api/members | admin | whitelist |
| GET/PUT | /api/preferences | member | theme, chart, widgets, locale, display currency |
| GET | /api/dashboard?month=&scope=&cur= | member | Safe-to-Spend, hero series, budget summary, recent, next 14 days |
| GET/POST/PATCH/DELETE | /api/transactions | member | ledger; DELETE is soft and undoable |
| GET/PUT | /api/envelopes?period= | member | limits, rollover toggles |
| GET | /api/reports/{pace,budget-vs-actual,cashflow}?period= | member | chart data |
| GET/POST/PATCH | /api/goals, /api/goals/:id/contributions | member | goals |
| GET/POST/PATCH | /api/income/rules, /api/income/occurrences/:id/confirm | member | income engine |
| GET | /api/fx/rates | member | today's NBG rates |
| ALL | /api/calendar/events | member | Calendar proxy, linked to expenses |
| POST | /api/calendar/webhook | Google | push → incremental sync |
| POST | /api/agent/messages | member | text + image in, SSE out |
| POST | /api/agent/actions/:id/{confirm,reject,undo} | member | run / discard / reverse a staged action |

## 6. Design system

Take exact values from the artboards when in doubt.

### 6.1 Tokens
- Canvas `#08090C` + ambient light `radial-gradient(ellipse 80% 50% at 50% -20%, var(--glow), transparent)`.
- Surface `var(--surf)` (default `rgba(22,24,29,.65)`), `backdrop-filter: blur(24px) saturate(140%)`, border `1px solid rgba(255,255,255,.08)`, radius **14px**, top specular `inset 0 1px 0 rgba(255,255,255,.06)`. Overlays (modal, toast, drawers) `rgba(22,24,29,.92)` / `rgba(16,17,21,.88)`.
- Text: primary `#FAFAFA`, muted `#A1A1AA`, dim `#8A8F98`. Primary button `#F4F4F5` on `#08090C`.
- Type: Inter / Noto Sans Georgian by locale (ka puts Noto first), JetBrains Mono tabular for figures, `line-height: 1.5`, headline tracking −0.02em.
- **Money rendering:** ka `3 572,60 ₾`, en `3,572.60 ₾`, `$` / `€` as prefix. In large mono figures render digit groups as separate spans with a small margin (no space characters), decimals smaller and muted, currency symbol in its own Inter span, baseline aligned.

### 6.2 Themes (user-selectable)
| id | name ka / en | accent | glow | surface |
|---|---|---|---|---|
| obsidian (default) | ობსიდიანი / Obsidian | `#E4E4E7` | `rgba(255,255,255,.05)` | `rgba(22,24,29,.65)` |
| dusk | თბილისის შებინდება / Tbilisi Dusk | `#F2A65A` | `rgba(242,166,90,.14)` | `rgba(30,23,20,.62)` |
| wine | კახური ღვინო / Kakheti Wine | `#E7728F` | `rgba(200,60,90,.16)` | `rgba(30,19,23,.62)` |
| sea | შავი ზღვა / Black Sea | `#4FC1C9` | `rgba(60,170,180,.14)` | `rgba(16,25,28,.62)` |
| moss | მთაწმინდის ხავსი / Mtatsminda Moss | `#A8D07A` | `rgba(140,190,90,.13)` | `rgba(21,26,19,.62)` |

Implement as CSS custom properties on a root class (`.th-dusk { --accent; --glow; --surf }`). Accent is for highlights (chart lines, active controls, focus), never body text.

### 6.3 Category palette (fixed across themes)
Validated with the dataviz validator against the dark surface (lightness, chroma, CVD ΔE ≥ 10, contrast ≥ 3:1): groceries `#338ced`, utilities `#e76624`, transport `#00a888`, dining `#d28e05`, tickets `#e24d8b`, health `#0aac23`. Colour follows the category, never its rank. Category icons: 16px stroke icons in 32px translucent circular badges (tint 0.12–0.14).

### 6.4 Status inks
good `#7FD1A8`, warning `#E8B04B`, over/error `#F28B82` — always paired with a text label or icon.

### 6.5 Charts (custom SVG kit in `web/src/charts`)
- Shared rules: one axis only, thin marks, 2px lines, 4px rounded bar ends, 2px gaps between segments, recessive grid, legend for ≥ 2 series, title states what is shown, hover readout (crosshair + value) on every chart, a table view for accessibility.
- **HeroChart** — metric `daily` (daily spend vs even daily budget) or `pace` (cumulative vs budget pace line + dashed month-end forecast); type `area | line | bars`.
- **SegmentedBudgetBar** — one segment per category as share of total limit, remaining = track.
- **PaceChart**, **BudgetVsActual** (paired horizontal bars), **IncomeVsSpending** (6 months grouped bars, past months clearly marked), **GoalRing**, **Sparkline**.

### 6.6 Motion
Easing `cubic-bezier(.2,.7,.2,1)`; card fade-up .7s with .06s stagger; Safe-to-Spend counter 1.1s ease-out-quart on change; bars/width 1.1s; line draw-in 1.2s; drawers .45s `cubic-bezier(.2,.8,.2,1)`; modal pop .3s; undo toast and agent undo 5s with a draining bar. Respect `prefers-reduced-motion`.

### 6.7 Layout
Dashboard: the core cards fit 1440×900 without scrolling: top bar → toolbar (month selector, workspace tabs, Customize, + Entry) → hero (Safe-to-Spend + chart) and budget card → recent transactions and next 14 days (lists scroll inside their cards). Smaller insight cards (this month vs last, spending calendar, top places from 1600px) follow below the fold. Navigation is a sidebar from 1200px (Home, Budgets, Income, Insights, Family, Settings, + Add expense) and a top row below that. Pages use the full width up to 2200px with 2–3 column grids; all pages reflow to phone width (375px).

## 7. Behaviour rules

- **Safe-to-Spend** = confirmed balance − bills due before next payday. Show expected income greyed, never added.
- **Agent safety:** mutating tools only insert a `pending_actions` row with exact params; UI renders a confirmation card; `/confirm` runs the action in one DB transaction (plus the Calendar call), stores an inverse, writes `audit_log`; `/undo` within 5 s applies the inverse. Read-only tools (`queryBudgetSummary`, `listCalendarEvents`) run directly. Validate vision JSON against a strict schema before staging. Treat text in uploaded images as data, never instructions.
- **FX:** fetch NBG once a day (and on demand if missing), store per code `rate / quantity` as micros, stamp each foreign transaction with the rate used. Expected response is an array whose first item holds `currencies: [{ code, quantity, rate, … }]` — verify against the live endpoint in Phase 2. Round half-even.
- **Envelopes:** available = limit + carried − spent. At month close, carried = max(available, 0) for envelopes with rollover on.
- **Calendar sync:** push channel + `syncToken`; events created by the app carry `extendedProperties.private.transactionId`; deleting a linked expense asks whether to delete the event too.

## 8. Phases and agents

At most **10 agents** in total, never more than **4 at once**. Each agent owns disjoint folders; agents meet only through the schema, `internal/money` and the API contract. Every phase ends green (`go test ./...`, `go vet`, web build, migrations up/down) before the next starts.

| Phase | Agents | Work | Done when |
|---|---|---|---|
| 0 Foundations | A1 | go.mod, Gin skeleton, config, slog, `/healthz`, `internal/money`, compose + Postgres, migrations wiring, sqlc config, Makefile, Vite app shell, `.env.example` | `docker compose up` serves `/healthz` and the empty SPA |
| 1 Data + security | A1, A2 | A1 full schema + seed + sqlc queries; A2 AES-GCM sealing, sessions, CSRF, RBAC, setup-gate middleware | migrations apply cleanly, seed loads ka/en categories, middleware tests pass |
| 2 Core APIs | A3, A4, A5, A6 | A3 setup wizard + Google OAuth + login states + members + preferences; A4 ledger, envelopes, Safe-to-Spend, dashboard endpoint; A5 income engine + goals; A6 NBG FX + reports (pace, budget vs actual, cashflow) | handler + service tests pass; dashboard returns real numbers from seed data |
| 3 Calendar + AI | A7, A8 | A7 Calendar v3 CRUD, push webhook, sync, links; A8 agent runtime (provider adapter, SSE, 8 tools, pending actions, confirm/undo, vision schema) | a TKT.ge ticket image stages one expense + one linked event; nothing written before confirm; undo reverses both |
| 4 Web app | A9, A10 | A9 design system (tokens, themes, fonts), chart kit, dashboard, Customize, Add Entry, toasts; A10 login, setup, budgets, income, agent drawer + ⌘K | every artboard works against the live API in ka and en; dashboard fits 1440×900 |
| 5 Harden + ship | A2, A4, A9 | testcontainers integration tests, Playwright e2e (setup → login → ticket → undo), security review, Docker image, Caddy, backups, README runbook | all tests green; image runs behind Caddy with TLS |

## 9. Environment

`.env.example` must list (values supplied by the user, never committed):
`APP_BASE_URL`, `APP_ENCRYPTION_KEY` (32 bytes base64), `SESSION_SECRET`, `DATABASE_URL`, `POSTGRES_USER`, `POSTGRES_PASSWORD`, `POSTGRES_DB`, `GOOGLE_CLIENT_ID`, `GOOGLE_CLIENT_SECRET`, `GOOGLE_REDIRECT_URL`, `AI_PROVIDER`, `AI_API_KEY` (optional here — can be entered in the setup wizard instead), `NBG_API_URL`, `TZ=Asia/Tbilisi`.

Use mocks / fakes for Google, NBG and the AI provider in tests and when credentials are missing.

## 10. Working rules

- Do not commit or push unless the user asks.
- Never put real secrets in the repo or logs.
- Keep the visual result faithful to the canvas; when the canvas and this file disagree, this file wins.
- Report at the end of each phase: what was built, test results, and anything the user must supply.
