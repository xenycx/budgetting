# Engineering conventions

Read with `PLAN.md` (the source of truth). These rules let several agents work in parallel without stepping on each other.

## Layout & ownership

- One Go package per domain under `internal/` (see PLAN.md §3). An agent only edits the folders it owns.
- **Shared files are edited only by the coordinator:** `go.mod`/`go.sum`, `web/package.json`/`package-lock.json`, `cmd/server/*`, `internal/httpapi/*`, `internal/money`, `internal/core`, `internal/db/db.go`, `internal/db/dbq/*` (generated), `sqlc.yaml`, `Makefile`, `docker-compose.yml`, `Dockerfile`.
  Need a dependency or a shared change? Say so in your final report (exact `go get` / `npm i` line, or the diff you need); don't edit these.
- Dependencies already in `go.mod`: gin, pgx/v5, golang-migrate, google/uuid, godotenv, x/oauth2 (+google), google.golang.org/api (calendar/v3, option), robfig/cron/v3. Web: react 19, react-router-dom 7, motion, d3-scale, d3-shape, @fontsource/*, vitest, @testing-library/react, jsdom.

## Wiring

- Each domain package exposes a constructor (`func NewService(...)`) and an HTTP module implementing `httpapi.Module`:
  ```go
  func (m *Module) Register(r *httpapi.Routes) {
      r.Member.GET("/transactions", m.list)     // r.Public, r.Setup, r.Auth, r.Member, r.Admin, r.Webhook
  }
  ```
  Route groups already enforce the role (and CSRF for Member/Admin). Paths are relative to `/api` (or `/auth` for `r.Auth`).
- The coordinator wires constructors in `cmd/server/wire.go`. Report your constructor signatures.
- Cross-domain calls go through interfaces in `internal/core` (e.g. `core.FX`). Never import another domain package's internals; if you need a new port, define a local interface in your package for what you consume.

## Database

- Schema: `internal/db/migrations/` (golang-migrate, embedded). Coordinator owns 000001–000009. If your phase needs a schema change, add a new pair in **your range**: A3 000010–19, A4 000020–29, A5 000030–39, A6 000040–49, A7 000050–59, A8 000060–69. Every `up` must have a working `down`.
- Queries: sqlc with `internal/db/queries/<domain>.sql` (one file per domain, only yours). Generate with `make sqlc` (docker image; deterministic, safe to rerun). Generated code: package `dbq` in `internal/db/dbq` — never edit by hand. Complex/dynamic queries may use pgx directly inside your package.
- Use `pgx.BeginFunc` / `pool.Begin` for multi-statement writes; `dbq.New(tx)` gives queries bound to a transaction.
- Tests: `pool, url := testdb.New(t)` gives an isolated, migrated, seeded database per test (dropped afterwards). Postgres must be running (`make db`). Safe to run concurrently.

## Money

- Always `int64` minor units (`money.Minor`) + 3-letter currency. Never float64 for money or rates, anywhere (Go or TS).
- FX rate = micros (GEL per 1 unit × 1 000 000). Convert with `money.ToGEL`, `money.Convert`; parse user/NBG decimals with `money.ParseMinor` / `money.RateMicros`. Half-even rounding everywhere.
- A transaction stores `amount_minor`, `currency`, `fx_rate_micros` (1 000 000 for GEL), `amount_gel_minor`. Reports sum `amount_gel_minor` and convert to the display currency at today's rate at the edge.

## HTTP / JSON

- JSON fields are `snake_case`. Money in JSON: `{"amount_minor": 12345, "currency": "GEL"}` — integers, never strings or floats. Derived totals follow the same `*_minor` naming.
- Timestamps RFC 3339 (`2026-12-13T16:30:00+04:00`); dates `YYYY-MM-DD`; months `YYYY-MM`. IDs are UUID strings.
- Success: the resource or `{ "items": [...] }` for lists (plus `next_cursor` when paginated). 201 for creates, 204 for deletes without body.
- Errors: always the envelope from `internal/httpapi/respond.go`:
  `{"error":{"code":"validation","message":"…","fields":{"amount_minor":"required"}}}`. Use `httpapi.Fail(c, err)` with `*httpapi.APIError` (`httpapi.Validation`, `httpapi.ErrNotFound`, `httpapi.NewError`). Unknown errors → 500 with no details sent.
- Current user: `auth.CurrentUser(c)` (from `internal/auth`, Phase 1).
- Mutations write `audit_log` (`dbq.InsertAudit`) with actor `user` / `agent` / `system`.
- Never log secrets, tokens, OAuth codes, request bodies with credentials, or full image payloads.

## Visibility (workspace filter)

- Rows with `scope = 'household'` are visible to every member. Rows with `scope = 'personal'` are visible only to their owner (`user_id`).
- API filter `scope=all|personal|household` (default `all`): `all` = household rows + the caller's personal rows; `personal` = caller's personal rows; `household` = household rows.
- Any member may create/edit household rows; only the owner edits their personal rows. Admin has no extra visibility into others' personal rows.

## Scheduled jobs

- Expose `Jobs() []core.Job`; the coordinator registers them on a single cron in Asia/Tbilisi. Jobs must be idempotent (safe to run twice / catch up after downtime).

## API docs for the web app

- Each backend agent writes `docs/api/<domain>.md`: every endpoint, role, query params, exact request/response JSON examples, error codes. Phase 4 builds the UI from these files only.

## Time

- Business dates are Asia/Tbilisi (`cfg.Location`). Store `TIMESTAMPTZ`; month boundaries computed in that zone. Inject `core.Clock` for testability.

## External services

- Google OAuth/Calendar, NBG, and the AI provider must each sit behind an interface with a fake used in tests and when credentials are absent. Tests never hit the network.

## Frontend (`web/`)

- `src/design` tokens/themes/primitives, `src/charts` SVG chart kit, `src/components` shared UI, `src/pages/<page>` per page, `src/agent` AI drawer, `src/api` typed client, `src/i18n` dictionaries (ka is the source shape; every key must exist in en).
- Money formatting lives in `src/design/money.ts` (mirrors `money.Format`): ka `3 572,60 ₾`, en `3,572.60 ₾`, `$`/`€` prefix; mono tabular figures.
- `npm run build` (tsc + vite) must pass; it writes `web/dist`, which Go embeds.

## Phase gate

`make gate` = `go vet ./...` + `go test ./...` (TESTDB_REQUIRED=1) + migrations up/down/up + web build + web tests. Everything green before the next phase.
