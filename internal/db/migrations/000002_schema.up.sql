-- Full schema (PLAN.md §4). Money: BIGINT minor units + CHAR(3) currency.
-- FX: BIGINT micros (GEL per 1 unit × 1 000 000). Single household per install.

-- ── identity & security ────────────────────────────────────────────────
CREATE TABLE users (
    id          UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    google_sub  TEXT NOT NULL UNIQUE,
    email       TEXT NOT NULL UNIQUE,
    name        TEXT NOT NULL DEFAULT '',
    avatar_url  TEXT NOT NULL DEFAULT '',
    role        TEXT NOT NULL CHECK (role IN ('ADMIN', 'MEMBER')),
    locale      TEXT NOT NULL DEFAULT 'ka' CHECK (locale IN ('ka', 'en')),
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    CONSTRAINT users_email_lower CHECK (email = lower(email))
);

CREATE TABLE member_whitelist (
    email       TEXT PRIMARY KEY CHECK (email = lower(email)),
    invited_by  UUID REFERENCES users(id) ON DELETE SET NULL,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- Secrets entered in the setup wizard (Google client secret, AI key …),
-- sealed with AES-256-GCM using APP_ENCRYPTION_KEY. Non-secret values may be
-- stored sealed too; the key is the setting name.
CREATE TABLE app_settings (
    key          TEXT PRIMARY KEY,
    value_sealed BYTEA NOT NULL,
    updated_at   TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE oauth_tokens (
    user_id              UUID PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    refresh_token_sealed BYTEA NOT NULL,
    access_token_sealed  BYTEA,
    scopes               TEXT NOT NULL DEFAULT '',
    expiry               TIMESTAMPTZ,
    updated_at           TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- id = hex(sha256(session token)); the raw token only lives in the cookie.
CREATE TABLE sessions (
    id           TEXT PRIMARY KEY,
    user_id      UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    csrf         TEXT NOT NULL,
    user_agent   TEXT NOT NULL DEFAULT '',
    created_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    last_seen_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    expires_at   TIMESTAMPTZ NOT NULL
);
CREATE INDEX sessions_user_idx ON sessions (user_id);
CREATE INDEX sessions_expiry_idx ON sessions (expires_at);

-- ── reference data ─────────────────────────────────────────────────────
CREATE TABLE categories (
    id          UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    slug        TEXT NOT NULL UNIQUE,
    color_slot  SMALLINT NOT NULL CHECK (color_slot BETWEEN 1 AND 6),
    icon        TEXT NOT NULL DEFAULT '',
    sort        SMALLINT NOT NULL DEFAULT 0,
    archived    BOOLEAN NOT NULL DEFAULT false
);

CREATE TABLE category_i18n (
    category_id UUID NOT NULL REFERENCES categories(id) ON DELETE CASCADE,
    locale      TEXT NOT NULL CHECK (locale IN ('ka', 'en')),
    name        TEXT NOT NULL,
    PRIMARY KEY (category_id, locale)
);

-- Singleton row (id = true).
CREATE TABLE household_settings (
    id                     BOOLEAN PRIMARY KEY DEFAULT true CHECK (id),
    primary_currency       CHAR(3) NOT NULL DEFAULT 'GEL' CHECK (primary_currency IN ('GEL', 'USD', 'EUR')),
    default_locale         TEXT NOT NULL DEFAULT 'ka' CHECK (default_locale IN ('ka', 'en')),
    opening_balance_minor  BIGINT NOT NULL DEFAULT 0,
    opening_balance_at     TIMESTAMPTZ NOT NULL DEFAULT now(),
    setup_completed_at     TIMESTAMPTZ,
    updated_at             TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE fx_rates (
    date        DATE NOT NULL,
    code        CHAR(3) NOT NULL,
    rate_micros BIGINT NOT NULL CHECK (rate_micros > 0),
    fetched_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (date, code)
);

-- ── ledger ─────────────────────────────────────────────────────────────
-- amount_minor is always positive; kind gives the sign. amount_gel_minor is
-- amount converted at fx_rate_micros (1 000 000 for GEL), half-even.
CREATE TABLE transactions (
    id               UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id          UUID NOT NULL REFERENCES users(id),
    scope            TEXT NOT NULL DEFAULT 'household' CHECK (scope IN ('personal', 'household')),
    kind             TEXT NOT NULL CHECK (kind IN ('expense', 'income')),
    amount_minor     BIGINT NOT NULL CHECK (amount_minor > 0),
    currency         CHAR(3) NOT NULL CHECK (currency IN ('GEL', 'USD', 'EUR')),
    fx_rate_micros   BIGINT NOT NULL CHECK (fx_rate_micros > 0),
    amount_gel_minor BIGINT NOT NULL CHECK (amount_gel_minor >= 0),
    category_id      UUID REFERENCES categories(id),
    merchant         TEXT NOT NULL DEFAULT '',
    note             TEXT NOT NULL DEFAULT '',
    occurred_at      TIMESTAMPTZ NOT NULL,
    source           TEXT NOT NULL DEFAULT 'manual' CHECK (source IN ('manual', 'agent', 'income_rule')),
    deleted_at       TIMESTAMPTZ,
    created_at       TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at       TIMESTAMPTZ NOT NULL DEFAULT now(),
    CONSTRAINT expense_has_category CHECK (kind = 'income' OR category_id IS NOT NULL)
);
CREATE INDEX transactions_occurred_idx ON transactions (occurred_at DESC) WHERE deleted_at IS NULL;
CREATE INDEX transactions_category_idx ON transactions (category_id, occurred_at) WHERE deleted_at IS NULL;
CREATE INDEX transactions_user_idx ON transactions (user_id, occurred_at);

-- Fixed recurring bills; due_day = day of month (clamped to month length).
CREATE TABLE bills (
    id           UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    name         TEXT NOT NULL,
    amount_minor BIGINT NOT NULL CHECK (amount_minor > 0),
    currency     CHAR(3) NOT NULL DEFAULT 'GEL' CHECK (currency IN ('GEL', 'USD', 'EUR')),
    cadence      TEXT NOT NULL DEFAULT 'monthly' CHECK (cadence IN ('monthly')),
    due_day      SMALLINT NOT NULL CHECK (due_day BETWEEN 1 AND 31),
    autopay      BOOLEAN NOT NULL DEFAULT false,
    category_id  UUID REFERENCES categories(id),
    scope        TEXT NOT NULL DEFAULT 'household' CHECK (scope IN ('personal', 'household')),
    active       BOOLEAN NOT NULL DEFAULT true,
    created_at   TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- ── income engine ──────────────────────────────────────────────────────
-- monthly: anchor_day (1–31, clamped). biweekly: anchor_date + 14·n days.
CREATE TABLE income_rules (
    id           UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id      UUID NOT NULL REFERENCES users(id),
    scope        TEXT NOT NULL DEFAULT 'household' CHECK (scope IN ('personal', 'household')),
    source       TEXT NOT NULL,
    amount_minor BIGINT NOT NULL CHECK (amount_minor > 0),
    currency     CHAR(3) NOT NULL DEFAULT 'GEL' CHECK (currency IN ('GEL', 'USD', 'EUR')),
    cadence      TEXT NOT NULL CHECK (cadence IN ('monthly', 'biweekly')),
    anchor_day   SMALLINT CHECK (anchor_day BETWEEN 1 AND 31),
    anchor_date  DATE,
    auto_confirm BOOLEAN NOT NULL DEFAULT false,
    active       BOOLEAN NOT NULL DEFAULT true,
    created_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    CONSTRAINT income_anchor CHECK (
        (cadence = 'monthly' AND anchor_day IS NOT NULL) OR
        (cadence = 'biweekly' AND anchor_date IS NOT NULL))
);

CREATE TABLE income_occurrences (
    id             UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    rule_id        UUID NOT NULL REFERENCES income_rules(id) ON DELETE CASCADE,
    due_date       DATE NOT NULL,
    amount_minor   BIGINT NOT NULL CHECK (amount_minor > 0),
    currency       CHAR(3) NOT NULL CHECK (currency IN ('GEL', 'USD', 'EUR')),
    status         TEXT NOT NULL DEFAULT 'expected' CHECK (status IN ('expected', 'confirmed', 'skipped')),
    transaction_id UUID REFERENCES transactions(id) ON DELETE SET NULL,
    confirmed_at   TIMESTAMPTZ,
    UNIQUE (rule_id, due_date)
);
CREATE INDEX income_occurrences_due_idx ON income_occurrences (due_date, status);

-- ── budgets & goals ────────────────────────────────────────────────────
-- available = limit + carried − spent; at month close carried(next) = max(available, 0) if rollover.
CREATE TABLE envelopes (
    id            UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    period        CHAR(7) NOT NULL CHECK (period ~ '^[0-9]{4}-(0[1-9]|1[0-2])$'),
    category_id   UUID NOT NULL REFERENCES categories(id),
    limit_minor   BIGINT NOT NULL DEFAULT 0 CHECK (limit_minor >= 0),
    rollover      BOOLEAN NOT NULL DEFAULT false,
    carried_minor BIGINT NOT NULL DEFAULT 0 CHECK (carried_minor >= 0),
    closed_at     TIMESTAMPTZ,
    UNIQUE (period, category_id)
);

CREATE TABLE goals (
    id           UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    name         TEXT NOT NULL,
    target_minor BIGINT NOT NULL CHECK (target_minor > 0),
    saved_minor  BIGINT NOT NULL DEFAULT 0 CHECK (saved_minor >= 0),
    currency     CHAR(3) NOT NULL DEFAULT 'GEL' CHECK (currency IN ('GEL', 'USD', 'EUR')),
    target_date  DATE,
    color_slot   SMALLINT NOT NULL DEFAULT 1 CHECK (color_slot BETWEEN 1 AND 6),
    archived     BOOLEAN NOT NULL DEFAULT false,
    created_at   TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- amount_minor may be negative (withdrawal from the fund).
CREATE TABLE goal_contributions (
    id             UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    goal_id        UUID NOT NULL REFERENCES goals(id) ON DELETE CASCADE,
    user_id        UUID REFERENCES users(id),
    amount_minor   BIGINT NOT NULL CHECK (amount_minor <> 0),
    transaction_id UUID REFERENCES transactions(id) ON DELETE SET NULL,
    created_at     TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX goal_contributions_goal_idx ON goal_contributions (goal_id, created_at);

-- ── Google Calendar ────────────────────────────────────────────────────
CREATE TABLE calendar_links (
    user_id        UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    calendar_id    TEXT NOT NULL,
    event_id       TEXT NOT NULL,
    transaction_id UUID REFERENCES transactions(id) ON DELETE SET NULL,
    etag           TEXT NOT NULL DEFAULT '',
    summary        TEXT NOT NULL DEFAULT '',
    starts_at      TIMESTAMPTZ,
    ends_at        TIMESTAMPTZ,
    location       TEXT NOT NULL DEFAULT '',
    status         TEXT NOT NULL DEFAULT 'confirmed',
    updated_at     TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (calendar_id, event_id)
);
CREATE INDEX calendar_links_tx_idx ON calendar_links (transaction_id);
CREATE INDEX calendar_links_start_idx ON calendar_links (user_id, starts_at);

CREATE TABLE calendar_sync (
    user_id        UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    calendar_id    TEXT NOT NULL,
    sync_token     TEXT NOT NULL DEFAULT '',
    channel_id     TEXT NOT NULL DEFAULT '',
    channel_token  TEXT NOT NULL DEFAULT '',
    resource_id    TEXT NOT NULL DEFAULT '',
    channel_expiry TIMESTAMPTZ,
    last_synced_at TIMESTAMPTZ,
    PRIMARY KEY (user_id, calendar_id)
);
CREATE UNIQUE INDEX calendar_sync_channel_idx ON calendar_sync (channel_id) WHERE channel_id <> '';

-- ── AI agent ───────────────────────────────────────────────────────────
CREATE TABLE pending_actions (
    id           UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id      UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    tool         TEXT NOT NULL,
    params       JSONB NOT NULL,
    status       TEXT NOT NULL DEFAULT 'staged'
                 CHECK (status IN ('staged', 'confirmed', 'rejected', 'undone', 'expired', 'failed')),
    group_id     UUID,               -- actions staged together (expense + linked event)
    result       JSONB,              -- e.g. created ids
    inverse      JSONB,              -- how to undo, filled at confirm
    error        TEXT NOT NULL DEFAULT '',
    created_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    confirmed_at TIMESTAMPTZ
);
CREATE INDEX pending_actions_user_idx ON pending_actions (user_id, created_at DESC);
CREATE INDEX pending_actions_group_idx ON pending_actions (group_id);

CREATE TABLE audit_log (
    id        BIGSERIAL PRIMARY KEY,
    user_id   UUID REFERENCES users(id) ON DELETE SET NULL,
    actor     TEXT NOT NULL CHECK (actor IN ('user', 'agent', 'system')),
    action    TEXT NOT NULL,
    entity    TEXT NOT NULL,
    entity_id TEXT NOT NULL DEFAULT '',
    before    JSONB,
    after     JSONB,
    at        TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX audit_log_entity_idx ON audit_log (entity, entity_id);
CREATE INDEX audit_log_at_idx ON audit_log (at DESC);

-- ── preferences ────────────────────────────────────────────────────────
CREATE TABLE user_preferences (
    user_id          UUID PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    theme            TEXT NOT NULL DEFAULT 'obsidian' CHECK (theme IN ('obsidian', 'dusk', 'wine', 'sea', 'moss')),
    chart            JSONB NOT NULL DEFAULT '{"metric":"daily","type":"area"}',
    widgets          JSONB NOT NULL DEFAULT '{"hero":true,"budget":true,"recent":true,"upcoming":true}',
    locale           TEXT NOT NULL DEFAULT 'ka' CHECK (locale IN ('ka', 'en')),
    display_currency CHAR(3) NOT NULL DEFAULT 'GEL' CHECK (display_currency IN ('GEL', 'USD', 'EUR')),
    updated_at       TIMESTAMPTZ NOT NULL DEFAULT now()
);
