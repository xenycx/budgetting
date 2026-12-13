-- Savings goals (A5). Goals are household-wide (no owner/scope column).

-- name: GoalCreate :one
INSERT INTO goals (name, target_minor, currency, target_date, color_slot, created_at)
VALUES (@name, @target_minor, @currency, sqlc.narg(target_date), @color_slot, @created_at)
RETURNING *;

-- name: GoalGet :one
SELECT * FROM goals WHERE id = $1;

-- name: GoalList :many
SELECT * FROM goals
WHERE (@include_archived::bool OR NOT archived)
ORDER BY archived, created_at, id;

-- name: GoalUpdate :one
UPDATE goals
SET name = @name, target_minor = @target_minor, target_date = sqlc.narg(target_date),
    color_slot = @color_slot, archived = @archived
WHERE id = @id
RETURNING *;

-- name: GoalAddToSaved :one
-- Atomic: never lets saved_minor go below zero (also enforced by CHECK).
UPDATE goals SET saved_minor = saved_minor + @amount_minor::bigint
WHERE id = @id AND NOT archived AND saved_minor + @amount_minor::bigint >= 0
RETURNING *;

-- name: GoalInsertContribution :one
INSERT INTO goal_contributions (goal_id, user_id, amount_minor, note, created_at)
VALUES (@goal_id, @user_id, @amount_minor, @note, @created_at)
RETURNING *;

-- name: GoalListContributions :many
SELECT * FROM goal_contributions WHERE goal_id = @goal_id
ORDER BY created_at DESC, id DESC
LIMIT @lim;
