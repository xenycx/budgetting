-- Income engine (A5). Visibility (docs/CONVENTIONS.md): household rows are
-- visible to every member; personal rows only to their owner. @scope is
-- all | personal | household.

-- name: IncomeCreateRule :one
INSERT INTO income_rules (user_id, scope, source, amount_minor, currency, cadence,
                          anchor_day, anchor_date, auto_confirm, starts_on, created_at)
VALUES (@user_id, @scope, @source, @amount_minor, @currency, @cadence,
        sqlc.narg(anchor_day), sqlc.narg(anchor_date), @auto_confirm, @starts_on, @created_at)
RETURNING *;

-- name: IncomeGetRule :one
SELECT * FROM income_rules WHERE id = $1;

-- name: IncomeGetRuleForUpdate :one
SELECT * FROM income_rules WHERE id = $1 FOR UPDATE;

-- name: IncomeListRules :many
SELECT * FROM income_rules r
WHERE (@include_inactive::bool OR r.active)
  AND ((r.scope = 'household' AND @scope::text IN ('all', 'household'))
    OR (r.scope = 'personal' AND r.user_id = @user_id::uuid AND @scope::text IN ('all', 'personal')))
ORDER BY r.active DESC, r.created_at, r.id;

-- name: IncomeListAllActiveRules :many
SELECT * FROM income_rules WHERE active ORDER BY created_at, id;

-- name: IncomeUpdateRule :one
UPDATE income_rules
SET scope = @scope, source = @source, amount_minor = @amount_minor, currency = @currency,
    cadence = @cadence, anchor_day = sqlc.narg(anchor_day), anchor_date = sqlc.narg(anchor_date),
    auto_confirm = @auto_confirm, starts_on = @starts_on
WHERE id = @id
RETURNING *;

-- name: IncomeDeactivateRule :one
UPDATE income_rules SET active = false WHERE id = $1 RETURNING *;

-- name: IncomeSetRuleActive :one
UPDATE income_rules SET active = true WHERE id = $1 RETURNING *;

-- name: IncomeDeleteFutureExpected :execrows
DELETE FROM income_occurrences
WHERE rule_id = @rule_id AND status = 'expected' AND due_date >= @from_date;

-- name: IncomeMaterialise :execrows
-- Idempotent: existing rows (any status) are never touched.
INSERT INTO income_occurrences (rule_id, due_date, amount_minor, currency)
SELECT @rule_id::uuid, d, @amount_minor::bigint, @currency::char(3)
FROM unnest(@due_dates::date[]) AS d
ON CONFLICT (rule_id, due_date) DO NOTHING;

-- name: IncomeListOccurrences :many
SELECT o.id, o.rule_id, o.due_date, o.amount_minor, o.currency, o.status, o.transaction_id,
       o.confirmed_at, o.unconfirmed_at,
       r.source, r.scope, r.user_id, r.auto_confirm, r.active AS rule_active
FROM income_occurrences o
JOIN income_rules r ON r.id = o.rule_id
WHERE o.due_date BETWEEN @from_date AND @to_date
  AND (@status::text = '' OR o.status = @status::text)
  AND ((r.scope = 'household' AND @scope::text IN ('all', 'household'))
    OR (r.scope = 'personal' AND r.user_id = @user_id::uuid AND @scope::text IN ('all', 'personal')))
ORDER BY o.due_date, r.source, o.id;

-- name: IncomeGetOccurrence :one
SELECT o.id, o.rule_id, o.due_date, o.amount_minor, o.currency, o.status, o.transaction_id,
       o.confirmed_at, o.unconfirmed_at,
       r.source, r.scope, r.user_id, r.auto_confirm, r.active AS rule_active
FROM income_occurrences o
JOIN income_rules r ON r.id = o.rule_id
WHERE o.id = $1;

-- name: IncomeLockOccurrence :one
SELECT o.id, o.rule_id, o.due_date, o.amount_minor, o.currency, o.status, o.transaction_id,
       o.confirmed_at, o.unconfirmed_at,
       r.source, r.scope, r.user_id, r.auto_confirm, r.active AS rule_active
FROM income_occurrences o
JOIN income_rules r ON r.id = o.rule_id
WHERE o.id = $1
FOR UPDATE OF o;

-- name: IncomeMarkConfirmed :one
UPDATE income_occurrences
SET status = 'confirmed', transaction_id = @transaction_id, confirmed_at = @confirmed_at,
    unconfirmed_at = NULL
WHERE id = @id AND status IN ('expected', 'skipped')
RETURNING *;

-- name: IncomeMarkSkipped :one
UPDATE income_occurrences SET status = 'skipped'
WHERE id = @id AND status = 'expected'
RETURNING *;

-- name: IncomeMarkExpected :one
UPDATE income_occurrences
SET status = 'expected', transaction_id = NULL, confirmed_at = NULL,
    unconfirmed_at = sqlc.narg(unconfirmed_at)
WHERE id = @id
RETURNING *;

-- name: IncomeAutoConfirmCandidates :many
SELECT o.id
FROM income_occurrences o
JOIN income_rules r ON r.id = o.rule_id
WHERE r.active AND r.auto_confirm
  AND o.status = 'expected' AND o.unconfirmed_at IS NULL
  AND o.due_date BETWEEN @from_date AND @to_date
ORDER BY o.due_date, o.id;

-- name: IncomeHandledDates :many
-- Occurrences already confirmed or skipped on/after a date (NextPayday skips them).
SELECT rule_id, due_date FROM income_occurrences
WHERE rule_id = ANY(@rule_ids::uuid[]) AND status <> 'expected' AND due_date > @after_date;

-- name: IncomeInsertTransaction :one
-- Ledger contract (schema owned by A4): kind income, no category.
INSERT INTO transactions (user_id, scope, kind, amount_minor, currency, fx_rate_micros,
                          amount_gel_minor, merchant, note, occurred_at, source,
                          created_at, updated_at)
VALUES (@user_id, @scope, 'income', @amount_minor, @currency, @fx_rate_micros,
        @amount_gel_minor, @merchant, @note, @occurred_at, @source, @created_at, @created_at)
RETURNING *;

-- name: IncomeGetTransaction :one
SELECT * FROM transactions WHERE id = $1;

-- name: IncomeSoftDeleteTransaction :execrows
UPDATE transactions SET deleted_at = @deleted_at, updated_at = @deleted_at
WHERE id = @id AND deleted_at IS NULL;

-- name: IncomeListTransactions :many
SELECT * FROM transactions t
WHERE t.kind = 'income' AND t.deleted_at IS NULL
  AND t.occurred_at >= @from_ts AND t.occurred_at < @to_ts
  AND ((t.scope = 'household' AND @scope::text IN ('all', 'household'))
    OR (t.scope = 'personal' AND t.user_id = @user_id::uuid AND @scope::text IN ('all', 'personal')))
ORDER BY t.occurred_at DESC, t.id
LIMIT @lim;

-- name: IncomeConfirmedBySource :many
SELECT t.merchant AS source, SUM(t.amount_gel_minor)::bigint AS gel_minor
FROM transactions t
WHERE t.kind = 'income' AND t.deleted_at IS NULL
  AND t.occurred_at >= @from_ts AND t.occurred_at < @to_ts
  AND ((t.scope = 'household' AND @scope::text IN ('all', 'household'))
    OR (t.scope = 'personal' AND t.user_id = @user_id::uuid AND @scope::text IN ('all', 'personal')))
GROUP BY t.merchant
ORDER BY t.merchant;

-- name: IncomeHealReverted :many
-- Self-healing: a confirmed occurrence whose transaction was soft-deleted (via
-- the ledger) or removed goes back to expected, like /unconfirm. transaction_id
-- is kept (when the row still exists) so a later restore can re-link it.
UPDATE income_occurrences o
SET status = 'expected', confirmed_at = NULL, unconfirmed_at = @at
WHERE o.status = 'confirmed'
  AND (o.transaction_id IS NULL
    OR EXISTS (SELECT 1 FROM transactions t WHERE t.id = o.transaction_id AND t.deleted_at IS NOT NULL))
RETURNING o.id, o.transaction_id;

-- name: IncomeRelinkRestored :many
-- Self-healing: an expected occurrence still pointing at a transaction that is
-- live again (restored in the ledger) becomes confirmed again.
UPDATE income_occurrences o
SET status = 'confirmed', confirmed_at = @at, unconfirmed_at = NULL
FROM transactions t
WHERE o.status = 'expected' AND t.id = o.transaction_id AND t.deleted_at IS NULL
RETURNING o.id, o.transaction_id;
