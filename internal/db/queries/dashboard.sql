-- A4 dashboard read models.

-- Expenses (GEL minor) in [from_at, to_at) for the visible scope; bucketed by day in Go.
-- name: DashMonthExpenses :many
SELECT t.occurred_at, t.amount_gel_minor
FROM transactions t
WHERE t.deleted_at IS NULL AND t.kind = 'expense'
  AND t.occurred_at >= sqlc.arg(from_at) AND t.occurred_at < sqlc.arg(to_at)
  AND ((sqlc.arg(scope)::text = 'all' AND (t.scope = 'household' OR t.user_id = sqlc.arg(user_id)::uuid))
    OR (sqlc.arg(scope)::text = 'personal' AND t.scope = 'personal' AND t.user_id = sqlc.arg(user_id)::uuid)
    OR (sqlc.arg(scope)::text = 'household' AND t.scope = 'household'))
ORDER BY t.occurred_at;

-- The caller's linked/synced Google Calendar events starting in [from_at, to_at).
-- name: DashCalendarEvents :many
SELECT * FROM calendar_links
WHERE user_id = sqlc.arg(user_id) AND starts_at >= sqlc.arg(from_at) AND starts_at < sqlc.arg(to_at)
  AND status <> 'cancelled'
ORDER BY starts_at, event_id;
