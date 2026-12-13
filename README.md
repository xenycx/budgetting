# Budgetting

A bilingual (Georgian `ka` default, English `en`) household budgeting web app: Google sign-in, two-way Google Calendar sync, and an AI agent that reads receipts and tickets and stages expenses and calendar events. Nothing is written until you confirm, and a confirmed action can be undone within 5 seconds.

- **Backend:** Go + Gin + PostgreSQL 16 (pgx, sqlc, golang-migrate), one binary with the React app embedded (`go:embed`).
- **Frontend:** React + TypeScript + Vite, hand-built SVG charts, dark glass design system with five themes.
- **Money** is always integer minor units (tetri/cents). FX rates come from the National Bank of Georgia, stored as integer micros, rounded half-even.
- **Safe-to-Spend** = confirmed funds − bills due before the next payday. Expected income is shown, never counted.

`PLAN.md` is the product/architecture source of truth; `docs/CONVENTIONS.md` the engineering rules; `docs/api/*.md` the API reference.

---

## 1. Run it locally (5 minutes, no Google or AI keys needed)

Requirements: Docker (with Compose v2), Go ≥ 1.25, Node ≥ 22, `make`, `openssl`.

Create `.env` with generated secrets (encryption key, session secret, Postgres password; never overwrites an existing file):

```bash
make env
```

Then turn on the offline fakes for a demo:

```
GOOGLE_FAKE=1        # fake Google sign-in + in-memory calendar (refused in production)
AI_PROVIDER=fake     # scripted offline agent (any image = a TKT.ge concert ticket)
```

Start Postgres, build the web app and run the server:

```bash
make db
```

```bash
make web
```

```bash
make run
```

Open http://localhost:8080:

1. `/setup` opens because there is no admin yet. With the fakes on, skip step 1 (credentials).
2. **Sign in** — the fake provider asks for an email and name. The first account becomes **ADMIN**.
3. Step 3: primary currency, language, opening cash balance.
4. Optional demo data (6 months of history): `go run ./cmd/server seed-demo` (only on a database without transactions).

For frontend work with hot reload: `make dev` (Go on :8080 + Vite on http://localhost:5173, proxying `/api` and `/auth`).

## 2. Deploy on RivetPanel (budget.xenyc.ge) — the live setup

No Caddy here: the panel terminates TLS and routes `budget.xenyc.ge` to the container.

What exists on panel.xenyc.ge:

| Thing | Value |
|---|---|
| Stack | **Budgetting** (`72382524-cd54-472d-b6ac-68679b0d328c`), one service `app` |
| Image | `ghcr.io/xenycx/budgetting:latest` (must be a **public** package; the panel has no registry login) |
| Database | PostgreSQL 17 add-on on the app; the panel injects `DATABASE_URL` / `PG*` |
| Web address | site `9440493d-…`, `https://budget.xenyc.ge` (verified via your xenyc.ge domain), port 8080, health `/healthz`, max body 25 MB |
| Secrets | `APP_SECRETS_DIR=/secrets` (a stack volume): `APP_ENCRYPTION_KEY` and `SESSION_SECRET` are generated on first start into `/secrets/app.env` and never pass through env or logs. The panel's backups cover the volume; losing it makes sealed Google/AI credentials unreadable (re-enter them in `/setup`). |

One time, make the image public (the panel can only pull public images). Either use the direct link https://github.com/users/xenycx/packages/container/budgetting/settings, or go to GitHub → your avatar → **Your profile** → **Packages** → **budgetting** → **Package settings**. Then, at the bottom of the page under **Danger Zone**, choose **Change visibility** → **Public**, type `budgetting` and confirm. Only the compiled image becomes public; the source code does not.

Release a new version:

```bash
make release VERSION=0.1.1
```

That builds the image, pushes `:VERSION` and `:latest` to ghcr.io; then restart the stack on the panel (Apps → Budgetting → Restart) so it pulls `latest`. Migrations run at start.

First start: open `https://budget.xenyc.ge/setup`, paste the Google OAuth client and Anthropic key (verified, stored encrypted), sign in with Google (first account = ADMIN), whitelist members, set household currency/language/opening balance.

## 2b. Deploy on any VPS with Docker Compose + Caddy (TLS)

1. Point a DNS A/AAAA record (e.g. `budget.example.ge`) at the server; open ports 80 and 443.
2. Clone the repo, `cp .env.example .env` and set at least:

   | Variable | Value |
   |---|---|
   | `APP_ENV` | `production` (Secure `__Host-` cookies, release mode; fakes refused) |
   | `APP_DOMAIN` | `budget.example.ge` (Caddy gets a Let's Encrypt certificate) |
   | `APP_BASE_URL` | `https://budget.example.ge` |
   | `GOOGLE_REDIRECT_URL` | `https://budget.example.ge/auth/google/callback` |
   | `APP_ENCRYPTION_KEY` | `openssl rand -base64 32` — **back it up**; sealed secrets are unreadable without it |
   | `SESSION_SECRET` | `openssl rand -hex 32` |
   | `POSTGRES_PASSWORD` | random |
   | `GOOGLE_FAKE` | `0` |
   | `ACME_EMAIL` | your email (optional, for certificate notices) |

   Google and AI credentials can go in `.env` or be entered later in the `/setup` wizard (stored encrypted with AES-256-GCM).
3. Start everything:

   ```bash
   docker compose up -d --build
   ```

   Services: `postgres` (127.0.0.1 only), `app` (127.0.0.1:8080, health-checked), `caddy` (80/443, TLS, HTTP/3), `backup` (nightly `pg_dump`).
4. Open `https://budget.example.ge/setup`, verify the credentials, sign in with Google (first account = ADMIN), whitelist household members' emails, set currency/language/opening balance.

Upgrades: `git pull && docker compose up -d --build` — migrations run automatically at start.

## 3. What you need to supply

### Google OAuth + Calendar
1. Google Cloud console → create a project → **APIs & Services → Library** → enable **Google Calendar API**.
2. **OAuth consent screen**: user type External (or Internal for Workspace), app name, support email; scopes `openid`, `email`, `profile`, `https://www.googleapis.com/auth/calendar.events`. While the app is in *Testing*, add every household member as a test user.
3. **Credentials → Create credentials → OAuth client ID → Web application**. Authorized redirect URI = `GOOGLE_REDIRECT_URL` exactly (the setup wizard shows the value it expects).
4. Put the client ID/secret in `.env` (`GOOGLE_CLIENT_ID`, `GOOGLE_CLIENT_SECRET`) or paste them into `/setup` step 1, which verifies them against Google before saving.
5. Push notifications for calendar changes need a public `https://` `APP_BASE_URL`; without it the app polls every 15 minutes.

### AI provider (Anthropic)
An Anthropic API key in `AI_API_KEY` or in `/setup` step 1 (verified before saving). Default model: `claude-opus-5-5`; override with `AI_MODEL`. `AI_PROVIDER=fake` runs offline.

### Nothing else
NBG exchange rates are public (no key).

## 4. Everyday commands

| Command | Does |
|---|---|
| `make db` | start only Postgres |
| `make run` / `make dev` | run the server / server + Vite hot reload |
| `make web` | build the SPA into `web/dist` (embedded into the binary) |
| `make build` | `bin/server` with the SPA inside |
| `make gate` | everything that must be green: `go vet`, all Go tests (each test gets a throwaway database), migrations up → down → up, web build, web tests |
| `make e2e` | Playwright end-to-end (setup → login → ticket → confirm → undo) against a running server with fakes |
| `make sqlc` | regenerate `internal/db/dbq` from `internal/db/migrations` + `internal/db/queries` (Docker image, no install) |
| `make migrate-up` / `make migrate-down N=1` / `make migrate-version` | schema migrations on `DATABASE_URL` |
| `go run ./cmd/server seed-demo` | demo household (empty database only) |
| `make up` / `make down` / `make logs` | Compose stack |

## 5. Backups and restore

The `backup` service writes `./backups/budgetting-YYYYMMDD-HHMM.sql.gz` daily at 03:15 (Asia/Tbilisi) and keeps 14 days (`BACKUP_KEEP_DAYS`). Copy `./backups` **and your `.env`** (the encryption key) off the server.

Manual backup now:

```bash
docker compose exec postgres sh -c 'pg_dump -U "$POSTGRES_USER" -d "$POSTGRES_DB" --no-owner' | gzip > backups/manual-$(date +%F).sql.gz
```

Restore into an empty database (stops the app first):

```bash
docker compose stop app
```

```bash
gunzip -c backups/budgetting-YYYYMMDD-HHMM.sql.gz | docker compose exec -T postgres sh -c 'psql -U "$POSTGRES_USER" -d "$POSTGRES_DB"'
```

```bash
docker compose start app
```

## 6. Architecture in one screen

```
cmd/server        boot, wiring (wire.go), cron, subcommands (migrate, seed-demo, healthcheck)
internal/
  config money core crypto settings auth     foundations, sealed secrets, sessions/CSRF/RBAC
  googleauth setup members prefs             OAuth (PKCE), setup wizard, whitelist, preferences
  ledger dashboard income goals fx reports   money domain
  calendar agent                             Google Calendar sync, AI agent (staged actions)
  httpapi db testdb devseed                  router, migrations + sqlc, test DBs, demo data
web/src           design (tokens, themes, primitives) · charts · components · pages · agent · i18n
deploy/           Caddyfile, backup.sh
```

Security model: sessions are random tokens (only SHA-256 stored), `HttpOnly`/`SameSite=Lax` cookies (`__Host-` + Secure in production), CSRF double-submit + Origin check on every unsafe request, role groups (Member/Admin/Setup), setup endpoints sealed once an admin exists, secrets encrypted at rest with AES-256-GCM bound to their row, strict CSP. The AI agent can only *stage* mutations; the user confirms; every change is in `audit_log`.

## 7. Troubleshooting

- **`/setup` keeps returning 409** — an admin already exists; setup credentials can only be changed before the first sign-in (or edit `.env`).
- **`/login?error=not_invited`** — the admin must add that Google email under Members.
- **`calendar_not_connected`** — sign out and in again so Google grants `calendar.events` and a refresh token.
- **`ai_not_configured`** — no API key in `.env` or the wizard (or set `AI_PROVIDER=fake`).
- **Rates show yesterday** — NBG publishes around 17:00 for the next day; weekends reuse the last official rate.
- Logs: `docker compose logs -f app` (JSON, no secrets or tokens are logged).
