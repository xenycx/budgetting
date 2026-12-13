-- SMS auto-import: a phone forwards bank SMS to POST /api/sms/import with a
-- personal import key. Expenses it creates are ordinary transactions with
-- source 'sms' (editable and deletable like any other).
ALTER TABLE transactions DROP CONSTRAINT transactions_source_check;
ALTER TABLE transactions ADD CONSTRAINT transactions_source_check
    CHECK (source IN ('manual', 'agent', 'income_rule', 'sms'));

-- One import key per user; only its SHA-256 is stored (shown once on creation).
CREATE TABLE sms_tokens (
    user_id      UUID PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    token_hash   BYTEA NOT NULL UNIQUE,
    scope        TEXT NOT NULL DEFAULT 'household' CHECK (scope IN ('personal', 'household')),
    created_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    last_used_at TIMESTAMPTZ
);

-- Every message received, for de-duplication and the "last messages" list.
-- The SMS text itself is never stored: only its hash and a short summary of
-- what was understood (amount · merchant), empty for ignored messages.
CREATE TABLE sms_messages (
    id             UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id        UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    body_hash      BYTEA NOT NULL,
    status         TEXT NOT NULL CHECK (status IN ('imported', 'ignored', 'test', 'failed')),
    reason         TEXT NOT NULL DEFAULT '',
    summary        TEXT NOT NULL DEFAULT '',
    transaction_id UUID REFERENCES transactions(id) ON DELETE SET NULL,
    received_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (user_id, body_hash)
);
CREATE INDEX sms_messages_user_idx ON sms_messages (user_id, received_at DESC);
