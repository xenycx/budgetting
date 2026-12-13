-- A4 ledger: transactions, bills, envelopes, Safe-to-Spend sums.
-- Visibility (docs/CONVENTIONS.md): scope 'all' = household rows + caller's
-- personal rows; 'personal' = caller's personal rows; 'household' = household rows.

-- ── transactions ───────────────────────────────────────────────────────

-- name: LedgerInsertTransaction :one
INSERT INTO transactions (
    user_id, scope, kind, amount_minor, currency, fx_rate_micros, amount_gel_minor,
    category_id, merchant, note, occurred_at, source, bill_id
) VALUES (
    sqlc.arg(user_id), sqlc.arg(scope), sqlc.arg(kind), sqlc.arg(amount_minor), sqlc.arg(currency),
    sqlc.arg(fx_rate_micros), sqlc.arg(amount_gel_minor), sqlc.narg(category_id), sqlc.arg(merchant),
    sqlc.arg(note), sqlc.arg(occurred_at), sqlc.arg(source), sqlc.narg(bill_id)
) RETURNING *;

-- name: LedgerGetTransaction :one
SELECT * FROM transactions WHERE id = $1;

-- name: LedgerGetTransactionForUpdate :one
SELECT * FROM transactions WHERE id = $1 FOR UPDATE;

-- name: LedgerUpdateTransaction :one
UPDATE transactions SET
    scope = sqlc.arg(scope), kind = sqlc.arg(kind), amount_minor = sqlc.arg(amount_minor),
    currency = sqlc.arg(currency), fx_rate_micros = sqlc.arg(fx_rate_micros),
    amount_gel_minor = sqlc.arg(amount_gel_minor), category_id = sqlc.narg(category_id),
    merchant = sqlc.arg(merchant), note = sqlc.arg(note), occurred_at = sqlc.arg(occurred_at),
    bill_id = sqlc.narg(bill_id), updated_at = now()
WHERE id = sqlc.arg(id) RETURNING *;

-- name: LedgerSoftDeleteTransaction :one
UPDATE transactions SET deleted_at = now(), updated_at = now()
WHERE id = $1 AND deleted_at IS NULL RETURNING *;

-- name: LedgerRestoreTransaction :one
UPDATE transactions SET deleted_at = NULL, updated_at = now()
WHERE id = $1 AND deleted_at IS NOT NULL RETURNING *;

-- name: LedgerListTransactions :many
SELECT * FROM transactions t
WHERE t.deleted_at IS NULL
  AND ((sqlc.arg(scope)::text = 'all' AND (t.scope = 'household' OR t.user_id = sqlc.arg(user_id)::uuid))
    OR (sqlc.arg(scope)::text = 'personal' AND t.scope = 'personal' AND t.user_id = sqlc.arg(user_id)::uuid)
    OR (sqlc.arg(scope)::text = 'household' AND t.scope = 'household'))
  AND (sqlc.narg(from_at)::timestamptz IS NULL OR t.occurred_at >= sqlc.narg(from_at)::timestamptz)
  AND (sqlc.narg(to_at)::timestamptz IS NULL OR t.occurred_at < sqlc.narg(to_at)::timestamptz)
  AND (sqlc.narg(category_id)::uuid IS NULL OR t.category_id = sqlc.narg(category_id)::uuid)
  AND (sqlc.narg(kind)::text IS NULL OR t.kind = sqlc.narg(kind)::text)
  AND (sqlc.narg(q)::text IS NULL
       OR t.merchant ILIKE '%' || sqlc.narg(q)::text || '%'
       OR t.note ILIKE '%' || sqlc.narg(q)::text || '%')
  AND (sqlc.narg(cursor_at)::timestamptz IS NULL
       OR (t.occurred_at, t.id) < (sqlc.narg(cursor_at)::timestamptz, sqlc.narg(cursor_id)::uuid))
ORDER BY t.occurred_at DESC, t.id DESC
LIMIT sqlc.arg(lim);

-- name: LedgerCountTransactions :one
SELECT count(*) FROM transactions;

-- Σ income − Σ expense (GEL minor) in [from_at, to_at] for the visible scope.
-- name: LedgerSumNet :one
SELECT COALESCE(SUM(CASE WHEN t.kind = 'income' THEN t.amount_gel_minor ELSE -t.amount_gel_minor END), 0)::bigint AS net
FROM transactions t
WHERE t.deleted_at IS NULL
  AND t.occurred_at >= sqlc.arg(from_at) AND t.occurred_at <= sqlc.arg(to_at)
  AND ((sqlc.arg(scope)::text = 'all' AND (t.scope = 'household' OR t.user_id = sqlc.arg(user_id)::uuid))
    OR (sqlc.arg(scope)::text = 'personal' AND t.scope = 'personal' AND t.user_id = sqlc.arg(user_id)::uuid)
    OR (sqlc.arg(scope)::text = 'household' AND t.scope = 'household'));

-- Totals per kind (GEL minor) in [from_at, to_at) for the visible scope.
-- name: LedgerSumByKind :one
SELECT COALESCE(SUM(t.amount_gel_minor) FILTER (WHERE t.kind = 'income'), 0)::bigint AS income,
       COALESCE(SUM(t.amount_gel_minor) FILTER (WHERE t.kind = 'expense'), 0)::bigint AS expense
FROM transactions t
WHERE t.deleted_at IS NULL
  AND t.occurred_at >= sqlc.arg(from_at) AND t.occurred_at < sqlc.arg(to_at)
  AND ((sqlc.arg(scope)::text = 'all' AND (t.scope = 'household' OR t.user_id = sqlc.arg(user_id)::uuid))
    OR (sqlc.arg(scope)::text = 'personal' AND t.scope = 'personal' AND t.user_id = sqlc.arg(user_id)::uuid)
    OR (sqlc.arg(scope)::text = 'household' AND t.scope = 'household'));

-- Expense totals per category (GEL minor) in [from_at, to_at) for the visible scope.
-- name: LedgerSpentByCategory :many
SELECT t.category_id, SUM(t.amount_gel_minor)::bigint AS spent
FROM transactions t
WHERE t.deleted_at IS NULL AND t.kind = 'expense' AND t.category_id IS NOT NULL
  AND t.occurred_at >= sqlc.arg(from_at) AND t.occurred_at < sqlc.arg(to_at)
  AND ((sqlc.arg(scope)::text = 'all' AND (t.scope = 'household' OR t.user_id = sqlc.arg(user_id)::uuid))
    OR (sqlc.arg(scope)::text = 'personal' AND t.scope = 'personal' AND t.user_id = sqlc.arg(user_id)::uuid)
    OR (sqlc.arg(scope)::text = 'household' AND t.scope = 'household'))
GROUP BY t.category_id;

-- Household-scope expense totals per category; the canonical figure for month close.
-- name: LedgerHouseholdSpentByCategory :many
SELECT t.category_id, SUM(t.amount_gel_minor)::bigint AS spent
FROM transactions t
WHERE t.deleted_at IS NULL AND t.kind = 'expense' AND t.scope = 'household' AND t.category_id IS NOT NULL
  AND t.occurred_at >= sqlc.arg(from_at) AND t.occurred_at < sqlc.arg(to_at)
GROUP BY t.category_id;

-- Expenses linked to bills in [from_at, to_at) (any scope; callers hide ids they may not see).
-- name: LedgerBillPayments :many
SELECT t.id, t.bill_id, t.occurred_at, t.scope, t.user_id
FROM transactions t
WHERE t.deleted_at IS NULL AND t.kind = 'expense' AND t.bill_id IS NOT NULL
  AND t.occurred_at >= sqlc.arg(from_at) AND t.occurred_at < sqlc.arg(to_at)
ORDER BY t.occurred_at;

-- ── bills ──────────────────────────────────────────────────────────────

-- name: LedgerListBills :many
SELECT * FROM bills b
WHERE ((sqlc.arg(scope)::text = 'all' AND (b.scope = 'household' OR b.user_id = sqlc.arg(user_id)::uuid))
    OR (sqlc.arg(scope)::text = 'personal' AND b.scope = 'personal' AND b.user_id = sqlc.arg(user_id)::uuid)
    OR (sqlc.arg(scope)::text = 'household' AND b.scope = 'household'))
  AND (NOT sqlc.arg(active_only)::bool OR b.active)
ORDER BY b.due_day, b.name, b.id;

-- name: LedgerGetBill :one
SELECT * FROM bills WHERE id = $1;

-- name: LedgerInsertBill :one
INSERT INTO bills (name, amount_minor, currency, due_day, autopay, category_id, scope, active, user_id)
VALUES (sqlc.arg(name), sqlc.arg(amount_minor), sqlc.arg(currency), sqlc.arg(due_day), sqlc.arg(autopay),
        sqlc.narg(category_id), sqlc.arg(scope), sqlc.arg(active), sqlc.narg(user_id))
RETURNING *;

-- name: LedgerUpdateBill :one
UPDATE bills SET
    name = sqlc.arg(name), amount_minor = sqlc.arg(amount_minor), currency = sqlc.arg(currency),
    due_day = sqlc.arg(due_day), autopay = sqlc.arg(autopay), category_id = sqlc.narg(category_id),
    scope = sqlc.arg(scope), active = sqlc.arg(active)
WHERE id = sqlc.arg(id) RETURNING *;

-- name: LedgerDeleteBill :exec
DELETE FROM bills WHERE id = $1;

-- ── envelopes ──────────────────────────────────────────────────────────

-- name: LedgerListEnvelopes :many
SELECT * FROM envelopes WHERE period = $1;

-- name: LedgerLatestEnvelopePeriodBefore :one
SELECT COALESCE(MAX(period), '')::text FROM envelopes WHERE period < $1;

-- name: LedgerUpsertEnvelope :one
INSERT INTO envelopes (period, category_id, limit_minor, rollover)
VALUES (sqlc.arg(period), sqlc.arg(category_id), sqlc.arg(limit_minor), sqlc.arg(rollover))
ON CONFLICT (period, category_id) DO UPDATE SET
    limit_minor = EXCLUDED.limit_minor, rollover = EXCLUDED.rollover
RETURNING *;

-- name: LedgerInsertEnvelopeIfMissing :exec
INSERT INTO envelopes (period, category_id, limit_minor, rollover, carried_minor)
VALUES (sqlc.arg(period), sqlc.arg(category_id), sqlc.arg(limit_minor), sqlc.arg(rollover), sqlc.arg(carried_minor))
ON CONFLICT (period, category_id) DO NOTHING;

-- name: LedgerCarryEnvelope :exec
INSERT INTO envelopes (period, category_id, limit_minor, rollover, carried_minor)
VALUES (sqlc.arg(period), sqlc.arg(category_id), sqlc.arg(limit_minor), sqlc.arg(rollover), sqlc.arg(carried_minor))
ON CONFLICT (period, category_id) DO UPDATE SET carried_minor = EXCLUDED.carried_minor;

-- name: LedgerOpenEnvelopes :many
SELECT * FROM envelopes WHERE period = $1 AND closed_at IS NULL FOR UPDATE;

-- name: LedgerMarkEnvelopesClosed :execrows
UPDATE envelopes SET closed_at = now() WHERE period = $1 AND closed_at IS NULL;

-- name: LedgerOpenPeriodsBefore :many
SELECT DISTINCT period::text FROM envelopes WHERE closed_at IS NULL AND period < $1 ORDER BY 1;

-- name: LedgerLockPeriod :exec
SELECT pg_advisory_xact_lock(hashtext('envelopes:' || sqlc.arg(period)::text));
