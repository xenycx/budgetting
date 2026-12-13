-- A7 calendar: calendar_links (event ↔ expense, dashboard read model) and
-- calendar_sync (sync token + push channel). calendar_id is the user's Google
-- primary calendar id (their lower-cased email), so household members invited
-- to the same event never collide on (calendar_id, event_id).

-- name: CalUserEmail :one
SELECT email FROM users WHERE id = $1;

-- A transaction the user may see (household, or their own personal row).
-- Soft-deleted rows are returned too; callers decide.
-- name: CalVisibleTransaction :one
SELECT id, deleted_at FROM transactions
WHERE id = sqlc.arg(id) AND (scope = 'household' OR user_id = sqlc.arg(user_id)::uuid);

-- Upsert one event. transaction_id is kept only when it names a transaction
-- the user may see (stale or foreign ids from extendedProperties become NULL).
-- Returns no row when (calendar_id, event_id) belongs to another user.
-- name: CalUpsertLink :one
INSERT INTO calendar_links (
    user_id, calendar_id, event_id, transaction_id, etag, summary, starts_at, ends_at, location, status, updated_at
) VALUES (
    sqlc.arg(user_id), sqlc.arg(calendar_id), sqlc.arg(event_id),
    (SELECT t.id FROM transactions t
     WHERE t.id = sqlc.narg(transaction_id)::uuid
       AND (t.scope = 'household' OR t.user_id = sqlc.arg(user_id)::uuid)),
    sqlc.arg(etag), sqlc.arg(summary), sqlc.narg(starts_at), sqlc.narg(ends_at),
    sqlc.arg(location), sqlc.arg(status), now()
)
ON CONFLICT (calendar_id, event_id) DO UPDATE SET
    transaction_id = EXCLUDED.transaction_id,
    etag = EXCLUDED.etag,
    summary = EXCLUDED.summary,
    starts_at = EXCLUDED.starts_at,
    ends_at = EXCLUDED.ends_at,
    location = EXCLUDED.location,
    status = EXCLUDED.status,
    updated_at = now()
WHERE calendar_links.user_id = EXCLUDED.user_id
RETURNING *;

-- name: CalGetLink :one
SELECT * FROM calendar_links WHERE user_id = $1 AND calendar_id = $2 AND event_id = $3;

-- name: CalDeleteLink :execrows
DELETE FROM calendar_links WHERE user_id = $1 AND calendar_id = $2 AND event_id = $3;

-- name: CalLinksForTransaction :many
SELECT * FROM calendar_links
WHERE user_id = $1 AND transaction_id = $2
ORDER BY starts_at NULLS LAST, event_id;

-- Remove links of a window that Google no longer returns. Rows written after
-- the listing started (`before`, database clock) are kept: they may be events
-- created concurrently.
-- name: CalPruneLinks :execrows
DELETE FROM calendar_links
WHERE user_id = sqlc.arg(user_id) AND calendar_id = sqlc.arg(calendar_id)
  AND NOT (event_id = ANY(sqlc.arg(keep)::text[]))
  AND updated_at < sqlc.arg(before)
  AND ((starts_at >= sqlc.arg(from_at) AND starts_at < sqlc.arg(to_at))
    OR (starts_at IS NULL AND sqlc.arg(include_undated)::bool));

-- name: CalEnsureSync :one
INSERT INTO calendar_sync (user_id, calendar_id) VALUES ($1, $2)
ON CONFLICT (user_id, calendar_id) DO UPDATE SET calendar_id = EXCLUDED.calendar_id
RETURNING *;

-- name: CalGetSync :one
SELECT * FROM calendar_sync WHERE user_id = $1 AND calendar_id = $2;

-- name: CalSetSyncToken :exec
UPDATE calendar_sync SET sync_token = sqlc.arg(sync_token), last_synced_at = sqlc.arg(last_synced_at)
WHERE user_id = sqlc.arg(user_id) AND calendar_id = sqlc.arg(calendar_id);

-- channel_token holds sha256(token) hex, never the token itself.
-- name: CalSetChannel :exec
UPDATE calendar_sync SET
    channel_id = sqlc.arg(channel_id), channel_token = sqlc.arg(channel_token),
    resource_id = sqlc.arg(resource_id), channel_expiry = sqlc.narg(channel_expiry)
WHERE user_id = sqlc.arg(user_id) AND calendar_id = sqlc.arg(calendar_id);

-- name: CalSyncByChannel :one
SELECT * FROM calendar_sync WHERE channel_id = $1 AND channel_id <> '';

-- Users with a stored Google token (calendar connected).
-- name: CalConnectedUsers :many
SELECT u.id FROM users u JOIN oauth_tokens o ON o.user_id = u.id ORDER BY u.id;

-- Database clock, used as the prune cutoff (same clock as updated_at).
-- name: CalDBNow :one
SELECT clock_timestamp()::timestamptz AS now;
