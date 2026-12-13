# Setup, sign-in, members, preferences — API

Packages: `internal/setup`, `internal/googleauth`, `internal/members`, `internal/prefs` (plus `GET /api/me` and `POST /auth/logout` from `internal/auth`).
JSON is `snake_case`; timestamps are RFC 3339; all errors use the standard envelope:

```json
{"error": {"code": "validation", "message": "invalid input", "fields": {"email": "must be a valid email address"}}}
```

Common codes: `validation` (422), `unauthorized` (401), `forbidden` (403), `csrf` (403), `not_found` (404),
`conflict` (409), `setup_required` (409: no ADMIN yet; returned by every Member/Admin route), `setup_complete`
(409: `/api/setup/*` after an ADMIN exists), `upstream` (502: Google/Anthropic unreachable or odd answer), `internal` (500).

**Roles / guards**

| Role | Meaning |
|---|---|
| public | no session |
| setup | only while **no ADMIN exists**; otherwise `409 setup_complete`. Unsafe methods need a same-origin (or absent) `Origin` header. |
| member | signed-in ADMIN or MEMBER. Unsafe methods need `X-CSRF-Token: <value of the csrf_token cookie>`. |
| admin | signed-in ADMIN + CSRF as above |

Cookies set at sign-in: `session` (`__Host-session` in production; HttpOnly) and `csrf_token` (readable by JS). Both Lax, 30 days sliding.

---

## UI flows

### `/login` states (Login.dc.html)

1. On load call `GET /api/setup/status`.
   - `needs_setup: true` → show **no admin yet** state with a link to `/setup` (the button may still be shown; sign-in would make that person ADMIN).
2. **idle** → "Continue with Google" is a plain link/navigation to `GET /auth/google/login` (add `?next=/path` to return somewhere specific).
3. **redirecting** → shown immediately after the click (the browser leaves for Google; with `fake_google: true` it goes to a local development page instead).
4. Google sends the browser back to `/auth/google/callback`, which ends in one of:
   - **signed in** → redirect to `next` or `/` (dashboard). ADMIN while household setup is unfinished → `/setup?step=3`.
   - **not invited** → `/login?error=not_invited` — "This Google account isn't on the household list".
   - other errors → `/login?error=<code>` (table below).
5. On `/login?error=…` render the matching message; "Try another account" = navigate to `/auth/google/login` again (`prompt=consent` lets the user pick another account).

| `error` | When | Suggested copy |
|---|---|---|
| `not_invited` | Google account is not ADMIN and its email is not on the whitelist (or a removed member) | Not on the household list — ask the admin to add this email |
| `not_configured` | No Google OAuth credentials in env or saved by the wizard (and not fake mode) | Sign-in isn't configured yet — finish `/setup` step 1 |
| `state_mismatch` | Missing/expired (10 min)/tampered state cookie, or state differs | Sign-in expired, please try again |
| `denied` | User pressed Cancel on Google's consent screen | You cancelled sign-in |
| `email_unverified` | Google says the email isn't verified | Verify your Google email first |
| `oauth_failed` | Code exchange, userinfo or database failure | Something went wrong, try again |

### `/setup` wizard (Setup.dc.html)

Every `/api/setup/*` write is only allowed **before the first sign-in**, so credentials must be saved in step 1, before step 2.

1. **Connect services**: `GET /api/setup/status` → fields whose `*_source` is `env` are locked ("set in .env") and need no input. For each editable field: `POST /api/setup/verify/google` / `POST /api/setup/verify/ai` (per-field `ok` + `message`); show `redirect_uri` for the user to paste into Google Cloud Console. Then `POST /api/setup/credentials`.
2. **Sign in and invite**: navigate to `/auth/google/login`. The first account becomes ADMIN and comes back to `/setup?step=3` (the UI may show the invite list there: `GET/POST/DELETE /api/members`).
3. **Preferences**: `PUT /api/household` (admin). Afterwards the admin lands on `/` on every sign-in.

---

## Setup

### GET /api/setup/status — public

Never contains secret values. `source` values: `"env"` (environment wins), `"db"` (saved by the wizard, sealed), `""` (not set).

```json
{
  "needs_setup": true,
  "google": {
    "configured": false,
    "source": "",
    "client_id_source": "",
    "client_secret_source": "",
    "redirect_uri": "https://budget.example.ge/auth/google/callback"
  },
  "ai": {
    "configured": false,
    "provider": "anthropic",
    "source": "",
    "provider_source": "",
    "api_key_source": "",
    "model": ""
  },
  "household_configured": false,
  "fake_google": false
}
```

- `google.source` = source of the secret (or of the client id when no secret).
- `ai.configured` is true when a key is present or the provider is `fake`.
- `household_configured` = step 3 done (`PUT /api/household` ran once).
- `fake_google` = server runs with `GOOGLE_FAKE=1` (development only; sign-in goes to a local fake page). In that mode `google.configured` may be false although sign-in works: the UI should skip the Google fields when `fake_google` is true.

### POST /api/setup/verify/google — setup

Request (unknown keys → 422). An empty/omitted field is filled from the already configured value (env or saved), so env-provided values can be checked without sending them.

```json
{"client_id": "1043-abc.apps.googleusercontent.com", "client_secret": "GOCSPX-…"}
```

The client id format is checked first (`…apps.googleusercontent.com`). If both fields look valid the server probes Google's token endpoint with a dummy authorization code: `invalid_grant` means Google accepted the client id and secret.

200:

```json
{
  "ok": true,
  "fields": {
    "client_id": {"ok": true, "message": "valid"},
    "client_secret": {"ok": true, "message": "accepted"}
  },
  "redirect_uri": "https://budget.example.ge/auth/google/callback"
}
```

Failure examples (still 200, `ok: false`):

| Situation | client_id | client_secret |
|---|---|---|
| empty fields | `required` | `required` |
| wrong format | `must look like ….apps.googleusercontent.com` | `not verified: fix the client ID first` |
| Google: client not found | `Google does not know this OAuth client` | `not verified: fix the client ID first` |
| Google: `invalid_client` / `Unauthorized` | ok `valid` | `rejected by Google` |
| Google: other `invalid_client` | `rejected by Google (check the client ID and secret)` | same |
| Google: `redirect_uri_mismatch` | `Google rejected the redirect URI: add <redirect_uri> to the client's Authorized redirect URIs` | `not verified: fix the redirect URI first` |
| Google: `unauthorized_client` | `this OAuth client may not use the authorization-code flow; create a "Web application" client` | `not verified` |

Telling a bad id apart from a bad secret relies on Google's `error_description` text, so treat that split as a hint (likely, not guaranteed).
502 `upstream` when Google is unreachable or answers something unexpected. 409 `setup_complete` after an ADMIN exists.

### POST /api/setup/verify/ai — setup

```json
{"provider": "anthropic", "api_key": "sk-ant-…"}
```

`provider` is `anthropic` (default) or `fake`. An empty `api_key` falls back to the configured key. For `anthropic` the server calls `GET https://api.anthropic.com/v1/models` with the key.

200:

```json
{"ok": true, "provider": "anthropic", "fields": {"api_key": {"ok": true, "message": "valid"}}}
```

`ok: false` messages: `required`, `invalid API key` (401), `key is not permitted to use the API` (403), `contains whitespace or is too long`.
`fake` → always `{"ok": true, "fields": {"api_key": {"ok": true, "message": "not needed for the fake provider"}}}`.
422 for an unknown provider (`fields.provider`); 502 `upstream` for network errors or any other HTTP status from Anthropic.

### POST /api/setup/credentials — setup

Seals (AES-256-GCM) and stores credentials in one transaction; writes an audit row with key names only.

```json
{
  "google": {"client_id": "1043-abc.apps.googleusercontent.com", "client_secret": "GOCSPX-…"},
  "ai": {"provider": "anthropic", "api_key": "sk-ant-…", "model": "claude-opus-5-5"}
}
```

- Both objects are optional, but at least one is required.
- A field that the **environment already provides must be omitted** (sending it → `409 conflict`, message names the env variable, e.g. `GOOGLE_CLIENT_ID`). Fields not provided by env are required (`google.client_id`, `google.client_secret`; `ai.provider`; `ai.api_key` for `anthropic`).
- `ai.provider: "fake"` removes any stored AI key. `ai.model` is optional; `""` clears it.
- Validation errors are keyed `google.client_id`, `google.client_secret`, `ai.provider`, `ai.api_key`, `ai.model`.
- The server does not re-verify; call the verify endpoints first.

200 → the same body as `GET /api/setup/status` (now with `source: "db"`).

### GET /api/household — member

```json
{
  "primary_currency": "GEL",
  "default_locale": "ka",
  "opening_balance_minor": 250000,
  "opening_balance_at": "2026-12-01T00:00:00+04:00",
  "setup_completed_at": "2026-12-13T16:30:00+04:00",
  "configured": true,
  "updated_at": "2026-12-13T16:30:00+04:00"
}
```

`opening_balance_minor` is in minor units of `primary_currency` (tetri / cents). `configured` = `setup_completed_at != null`.

### PUT /api/household — admin

```json
{"primary_currency": "GEL", "default_locale": "ka", "opening_balance_minor": 250000, "opening_balance_at": "2026-12-01T00:00:00+04:00"}
```

- `primary_currency`: `GEL | USD | EUR` (case-insensitive, stored upper-case). `default_locale`: `ka | en` (used for new users).
- `opening_balance_minor`: integer (JSON number, never a string), may be negative, |value| ≤ 10^15.
- `opening_balance_at`: optional RFC 3339; default = now on first setup, unchanged afterwards.
- First successful PUT sets `setup_completed_at` (never changes later). Audited (`household.update`).
- 200 → same body as GET. 422 with `fields` per key; unknown keys → 422 `fields.body`. MEMBER → 403.

---

## Google sign-in (browser navigations, not XHR)

### GET /auth/google/login — public

Query: `next` (optional, relative path such as `/budgets?month=2026-12`; absolute or `//host` URLs, `/auth/*` and `/login` are ignored).
Redirects (302) to Google's consent screen. Sign-in asks for identity only: scopes `openid email profile`, `prompt=select_account`, no offline access, so Google shows no unverified-app warning. With `?calendar=1` ("Connect Google Calendar") it asks for `openid email profile https://www.googleapis.com/auth/calendar.events` with `access_type=offline`, `prompt=consent` and `include_granted_scopes=true`; the callback then redirects to `next` with `?calendar=connected` or `?calendar=denied` (also when the user declines). Both use PKCE S256 and a random `state`. State, PKCE verifier and `next` are kept sealed in the HttpOnly cookie `oauth_state` (path `/auth`, 10 minutes).
No credentials configured (and not fake mode) → `302 /login?error=not_configured`.

### GET /auth/google/callback — public (Google redirects here)

Verifies `state` against the cookie (cookie is cleared in every case), exchanges the code with the PKCE verifier, reads the OpenID userinfo (`sub`, `email`, `email_verified`, `name`, `picture`) and, in one transaction under an advisory lock:

1. user with this `google_sub` (or else this email — the new `sub` is then bound) exists → profile updated (name, picture, email; a MEMBER's whitelist row follows an email change); a MEMBER must still be on the whitelist;
2. else no ADMIN exists → user created as **ADMIN** (first sign-in);
3. else email on the whitelist → user created as **MEMBER** (the whitelist row stays);
4. else → `/login?error=not_invited`, nothing is created.

Only tokens that grant `calendar.events` are stored (sealed, with scopes and expiry); a plain sign-in never replaces a stored Calendar token, and the previous refresh token is kept if Google sends none. Then the session starts and the browser is redirected:
ADMIN while household setup is unfinished → `/setup?step=3`; otherwise `next` or `/`. Errors → `/login?error=<code>` (table above).

### Development only: fake Google (`GOOGLE_FAKE=1`)

Not registered unless `GOOGLE_FAKE=1` (refused with `APP_ENV=production`). `/auth/google/login` then redirects to
`GET /auth/fake/consent`, a local page titled "Development sign-in — fake Google provider (GOOGLE_FAKE=1)" with email + name fields; it POSTs to
`/auth/fake/consent`, which 303-redirects to the normal callback. The fake issues a fake refresh token; `TokenSource` returns a static fake access token.

### POST /auth/logout — member (session + `X-CSRF-Token`)

Ends the session and clears both cookies. 204. Without a session → 401; bad token → 403 `csrf`.

### GET /api/me — member

```json
{"id": "6f1c…", "email": "admin@example.com", "name": "Nino", "role": "ADMIN", "locale": "ka", "avatar_url": "https://lh3.googleusercontent.com/…"}
```

401 when signed out; 409 `setup_required` while no ADMIN exists.

---

## Members (household whitelist) — admin

A MEMBER can sign in only while their email is on the list. Emails are trimmed and lower-cased.

### GET /api/members

```json
{
  "items": [
    {"email": "admin@example.com", "status": "active", "role": "ADMIN", "name": "Nino", "avatar_url": "https://…", "user_id": "6f1c…", "joined_at": "2026-12-13T16:30:00+04:00"},
    {"email": "giorgi@example.com", "status": "active", "role": "MEMBER", "name": "Giorgi", "user_id": "a2b9…", "invited_at": "2026-12-13T16:35:00+04:00", "joined_at": "2026-12-14T09:10:00+04:00"},
    {"email": "ana@example.com", "status": "invited", "invited_at": "2026-12-13T16:36:00+04:00"}
  ]
}
```

Order: ADMIN, active members, pending invitations. Optional keys are omitted when empty (`role`, `name`, `avatar_url`, `user_id`, `invited_at`, `joined_at`).

### POST /api/members

```json
{"email": "ana@example.com"}
```

201 → one item (`status: "invited"`). Re-inviting a previously removed member whose account was kept returns `status: "active"` with their `user_id` (they can sign in again).
422 `fields.email` for an invalid address (display names like `Ana <a@x.ge>` are rejected); 409 `conflict` if the email is already invited or already a member/the admin. Audited (`member.invite`).

### DELETE /api/members/:email

204. Removes the invitation or the member:

- whitelist row, all sessions and the stored Google token are deleted at once (the member is signed out immediately and cannot sign in again);
- the user row is deleted too (with their preferences, pending agent actions and calendar links) **unless ledger rows still reference it** (transactions, income rules, goal contributions): then the row is kept so household history keeps its author, and the person no longer appears in the list.

Errors: 403 when removing yourself or an ADMIN; 404 when the email is neither invited nor an active member; 422 invalid email. Audited (`member.remove`, with `user_deleted: true|false`).

---

## Preferences — member

### GET /api/preferences

Creates the defaults on first read (locale from the user):

```json
{
  "theme": "obsidian",
  "chart": {"metric": "daily", "type": "area"},
  "widgets": {"hero": true, "budget": true, "recent": true, "upcoming": true},
  "locale": "ka",
  "display_currency": "GEL",
  "updated_at": "2026-12-13T16:30:00+04:00"
}
```

### PUT /api/preferences

Full document (every key required; `updated_at` must not be sent):

```json
{
  "theme": "dusk",
  "chart": {"metric": "pace", "type": "bars"},
  "widgets": {"hero": true, "budget": false, "recent": true, "upcoming": true},
  "locale": "en",
  "display_currency": "USD"
}
```

| Key | Values |
|---|---|
| `theme` | `obsidian` `dusk` `wine` `sea` `moss` |
| `chart.metric` | `daily` `pace` |
| `chart.type` | `area` `line` `bars` |
| `widgets.{hero,budget,recent,upcoming}` | boolean |
| `locale` | `ka` `en` (also updates the user's locale, i.e. `GET /api/me`) |
| `display_currency` | `GEL` `USD` `EUR` (exact, upper-case) |

200 → the saved document (same shape as GET). 422 with per-field errors using dotted paths, e.g.

```json
{"error": {"code": "validation", "message": "invalid input", "fields": {
  "theme": "must be one of obsidian, dusk, wine, sea, moss",
  "chart.x": "unknown field",
  "widgets.hero": "must be a boolean",
  "locale": "required"}}}
```
