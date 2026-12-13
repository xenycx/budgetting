<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/assets/banner-dark.svg">
    <source media="(prefers-color-scheme: light)" srcset="docs/assets/banner-light.svg">
    <img alt="Qisa — know what's safe to spend, every day until payday" src="docs/assets/banner.svg" width="100%">
  </picture>
</p>

<h1 align="center">Qisa · ქისა</h1>

<p align="center">
  <b>The household budget that tells you what's safe to spend — every day until payday.</b><br>
  <sub>ქისა — Georgian for <i>purse</i>: the household's shared money pouch.</sub><br>
  <sub>ოჯახის ბიუჯეტი, რომელიც გეუბნება, რამდენის დახარჯვა შეგიძლია ხელფასამდე.</sub>
</p>

<p align="center">
  <img alt="Go 1.26" src="https://img.shields.io/badge/Go-1.26-00ADD8?logo=go&logoColor=white&labelColor=16181D">
  <img alt="React 19" src="https://img.shields.io/badge/React-19-61DAFB?logo=react&logoColor=white&labelColor=16181D">
  <img alt="PostgreSQL 16" src="https://img.shields.io/badge/PostgreSQL-16-4169E1?logo=postgresql&logoColor=white&labelColor=16181D">
  <img alt="Claude" src="https://img.shields.io/badge/AI-Claude-D97757?logo=anthropic&logoColor=white&labelColor=16181D">
  <img alt="ქართული / English" src="https://img.shields.io/badge/i18n-ka%20%2F%20en-7FD1A8?labelColor=16181D">
</p>

<p align="center">
  <a href="#quick-start">Quick start</a> ·
  <a href="#features">Features</a> ·
  <a href="#deploy">Deploy</a> ·
  <a href="docs/RUNBOOK.md">Runbook</a> ·
  <a href="https://budget.xenyc.ge">budget.xenyc.ge</a>
</p>

---

Qisa is a bilingual (Georgian by default, English) budgeting web app for one household. It answers one question at a glance: **how much can we spend today without coming up short before payday?** Around that it keeps envelopes, goals, paydays, three currencies, your Google Calendar and an AI assistant that turns a photo of a receipt or ticket into entries you approve. Nothing changes until you say so.

It is self-hosted: one Go binary with the React app inside, plus PostgreSQL.

<p align="center">
  <img alt="Qisa dashboard in English: Safe to spend, monthly budget, recent transactions and the next 14 days" src="docs/assets/screenshots/dashboard-en.png" width="100%">
</p>

<table>
  <tr>
    <td width="50%"><img alt="The dashboard in Georgian" src="docs/assets/screenshots/dashboard-ka.png"></td>
    <td width="50%"><img alt="The dashboard in the Tbilisi Dusk theme with the spending-pace chart" src="docs/assets/screenshots/dashboard-en-dusk.png"></td>
  </tr>
  <tr>
    <td align="center"><sub>ქართული, the default language</sub></td>
    <td align="center"><sub>Tbilisi Dusk theme, pace-vs-budget chart</sub></td>
  </tr>
</table>

## Features

- **Safe-to-Spend.** Confirmed funds minus bills due before the next payday, split into a daily amount until payday. Expected salary is shown but never counted until it arrives.
- **Envelopes and goals.** Monthly limits per category with optional rollover, warnings at 85 %, pace and a month-end forecast. Savings goals work out what you need to put aside each month.
- **Paydays that run themselves.** Monthly or bi-weekly income rules confirm automatically or with one click on payday. One-off income goes in by hand.
- **GEL ₾, USD $, EUR €.** Live National Bank of Georgia rates. Each foreign transaction keeps the rate it was booked at. Money is stored as integer tetri/cents, never floats.
- **Household-only sign-in.** Google sign-in. The first account becomes admin, and only emails on the household list get in. Spending can be personal or household, with filters for each.
- **Google Calendar, both ways.** A concert ticket becomes an expense plus a linked calendar event. Your events sit next to upcoming bills in *Next 14 days*.
- **An AI assistant that asks first.** Press <kbd>⌘K</kbd> / <kbd>Ctrl K</kbd>, type or drop a photo of a receipt, a bank-transfer screenshot or a TKT.ge / Biletebi.ge ticket. Claude reads it and *stages* the expense (and event). You see a card with the exact amounts and confirm, and you can undo for 5 seconds. Every change lands in an audit log.
- **Five themes.** Obsidian, Tbilisi Dusk, Kakheti Wine, Black Sea and Mtatsminda Moss. Pick the hero chart (daily or pace; area, line or bars) and which widgets to show. Saved per person.
- **Built for Georgian.** Noto Sans Georgian, Inter and JetBrains Mono with tabular figures. Numbers are formatted the local way (`3 572,60 ₾` in ka, `3,572.60 ₾` in en).

## How it works

```
React SPA ──► Go + Gin API (one binary, SPA embedded) ──► PostgreSQL
               ├─ NBG rates: daily, public
               ├─ Google: sign-in + Calendar v3 (push, or 15-min sync)
               └─ Claude: staged action ──► you confirm ──► ledger + calendar
```

1. Money comes in through income rules and manual or AI-staged entries. Each entry is stored in its own currency and stamped with that day's NBG rate.
2. The dashboard works out Safe-to-Spend from confirmed funds and the bills due before the next payday.
3. The AI assistant only proposes changes. A confirmed change runs in one database transaction (plus the Calendar call) and stores its inverse, so *Undo* can reverse it.

## Quick start

Runs offline with built-in fakes: no Google project and no AI key needed. You need Docker (Compose v2), Go ≥ 1.26, Node ≥ 22, `make` and `openssl`.

```bash
git clone https://github.com/xenycx/budgetting.git && cd budgetting
make env                      # writes .env with generated secrets (never overwrites)
```

In `.env`, turn on the fakes:

```
GOOGLE_FAKE=1        # fake Google sign-in + in-memory calendar (refused in production)
AI_PROVIDER=fake     # scripted offline agent (any image = a TKT.ge concert ticket)
```

```bash
make db                       # Postgres in Docker
make web                      # build the SPA into web/dist
make run                      # http://localhost:8080
go run ./cmd/server seed-demo # optional: 6 months of demo history (empty database only)
```

Open http://localhost:8080. Setup opens first. Sign in through the fake provider (the first account becomes admin), then set currency, language and opening balance. For hot reload use `make dev` (Vite on http://localhost:5173).

The full walkthrough, all `make` targets and the test gate are in the [runbook](docs/RUNBOOK.md#1-run-it-locally-5-minutes-no-google-or-ai-keys-needed).

## Deploy

| Option | Summary | Guide |
|---|---|---|
| **Docker Compose + Caddy** on any VPS | `docker compose up -d --build` gives you Postgres, the app, Caddy with automatic Let's Encrypt TLS and HTTP/3, and nightly `pg_dump` backups kept for 14 days. | [Runbook §2b](docs/RUNBOOK.md#2b-deploy-on-any-vps-with-docker-compose--caddy-tls) |
| **A hosting panel** (the live setup uses RivetPanel) | The panel terminates TLS, provides PostgreSQL and builds the Go binary. Encryption and session keys are generated on first start into a persistent secrets directory. | [Runbook §2](docs/RUNBOOK.md#2-deploy-on-rivetpanel-budgetxenycge--the-live-setup) |

After either one, open `https://<domain>/setup`. Paste your Google OAuth client and Anthropic API key (each is verified before saving), sign in with Google (first account = admin), add household members' emails, and set currency, language and opening balance.

What you need to bring:

- **Google OAuth client.** In Google Auth Platform, set up Branding, Audience (publish the app; sign-in needs no review because it only asks for name and email), Data Access (`openid`, `email`, `profile`, plus `calendar.events` for the optional *Connect Google Calendar*) and Clients (Web application). Redirect URI: `https://<domain>/auth/google/callback`. Also enable the Google Calendar API. Step by step: [runbook §3](docs/RUNBOOK.md#3-what-you-need-to-supply).
- **Anthropic API key** for the assistant. The default model is `claude-opus-5-5`; override it with `AI_MODEL`.
- Nothing for exchange rates. NBG's feed is public.

Backups, restore and troubleshooting: [runbook §5–7](docs/RUNBOOK.md#5-backups-and-restore).

## Privacy and security

- **Your keys stay yours.** API keys and OAuth secrets live only in `.env` or are entered in the `/setup` wizard. Secrets from the wizard are encrypted at rest with AES-256-GCM, each bound to its row, and nothing secret is ever logged.
- **Household-only access.** Google sign-in plus an email whitelist kept by the admin. Members and admins have separate roles, and the setup endpoints lock once an admin exists.
- **Hardened sessions.** Session tokens are random and only their SHA-256 hash is stored. Cookies are `HttpOnly` and `SameSite=Lax` (`__Host-` and Secure in production). Every unsafe request needs a CSRF token and passes an Origin check, and the CSP is strict.
- **AI with a human in the loop.** The assistant can only stage changes. Text inside uploaded images is treated as data, never as instructions. Every confirmed change is recorded in `audit_log` and can be undone for 5 seconds.
- **Self-hosted.** Your ledger stays in your own PostgreSQL. The only outside services are Google (sign-in and calendar), Anthropic (only when you use the assistant) and the public NBG rates feed.

## Tech stack

| Layer | |
|---|---|
| Backend | Go 1.26, Gin, PostgreSQL 16 (pgx, sqlc, golang-migrate), `robfig/cron`, `log/slog` |
| Frontend | React 19, TypeScript, Vite, Motion, hand-built SVG charts (`d3-scale` / `d3-shape` for geometry only) |
| Integrations | Google OAuth (PKCE) + Calendar v3, Anthropic Claude (vision + tool use), National Bank of Georgia rates |
| Ship | One static binary with the SPA embedded (`go:embed`), distroless image, Docker Compose, Caddy |

## Project layout

```
cmd/server        boot, wiring, cron, subcommands (migrate, seed-demo, healthcheck)
internal/
  config money core crypto settings auth     foundations, sealed secrets, sessions/CSRF/RBAC
  googleauth setup members prefs             OAuth (PKCE), setup wizard, whitelist, preferences
  ledger dashboard income goals fx reports   money domain
  calendar agent                             Google Calendar sync, AI agent (staged actions)
  httpapi db testdb devseed                  router, migrations + sqlc, test DBs, demo data
web/src           design (tokens, themes, brand) · charts · components · pages · agent · i18n
deploy/           Caddyfile, backup.sh
docs/             RUNBOOK.md, CONVENTIONS.md, api/*.md, assets/ (logo, banners, screenshots)
design/canvas/    design artboards (reference)
```

Further reading: [`PLAN.md`](PLAN.md) (product and architecture source of truth), [`docs/CONVENTIONS.md`](docs/CONVENTIONS.md) (engineering rules), [`docs/api/`](docs/api) (API reference).

## License

No license has been chosen yet, so all rights are reserved by default. Open an issue if you'd like to use the code.

<p align="center"><img alt="" src="docs/assets/logo-mark.svg" width="32"></p>
