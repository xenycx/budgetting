-- Join requests: when the admin allows it, a Google sign-in by someone who is
-- not invited is kept as a request instead of being turned away. Nobody joins
-- until an admin approves (which adds the email to member_whitelist).
ALTER TABLE household_settings ADD COLUMN allow_join_requests BOOLEAN NOT NULL DEFAULT false;

CREATE TABLE join_requests (
    email        TEXT PRIMARY KEY CHECK (email = lower(email)),
    name         TEXT NOT NULL DEFAULT '',
    avatar_url   TEXT NOT NULL DEFAULT '',
    requested_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
