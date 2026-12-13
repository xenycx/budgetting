-- A8 agent: pending (staged) AI actions. Lookups are scoped to the owner.

-- Inserts a staged action.
-- name: AgentInsertAction :one
INSERT INTO pending_actions (user_id, tool, params, status, group_id, seq, created_at)
VALUES (sqlc.arg(user_id), sqlc.arg(tool), sqlc.arg(params), 'staged', sqlc.arg(group_id), sqlc.arg(seq), sqlc.arg(created_at))
RETURNING *;

-- name: AgentGetAction :one
SELECT * FROM pending_actions WHERE id = sqlc.arg(id) AND user_id = sqlc.arg(user_id);

-- name: AgentLockAction :one
SELECT * FROM pending_actions WHERE id = sqlc.arg(id) AND user_id = sqlc.arg(user_id) FOR UPDATE;

-- name: AgentLockGroup :many
SELECT * FROM pending_actions
WHERE group_id = sqlc.arg(group_id) AND user_id = sqlc.arg(user_id)
ORDER BY seq, created_at, id
FOR UPDATE;

-- name: AgentListActions :many
SELECT * FROM pending_actions
WHERE user_id = sqlc.arg(user_id)
  AND (sqlc.narg(status)::text IS NULL OR status = sqlc.narg(status)::text)
ORDER BY created_at DESC, seq DESC
LIMIT sqlc.arg(lim);

-- name: AgentExpireStale :exec
UPDATE pending_actions SET status = 'expired'
WHERE user_id = sqlc.arg(user_id) AND status = 'staged' AND created_at < sqlc.arg(before);

-- name: AgentMarkConfirmed :exec
UPDATE pending_actions
SET status = 'confirmed', result = sqlc.arg(result), inverse = sqlc.arg(inverse),
    confirmed_at = sqlc.arg(confirmed_at), error = ''
WHERE id = sqlc.arg(id);

-- name: AgentMarkConfirming :exec
UPDATE pending_actions
SET status = 'confirming', result = sqlc.arg(result), inverse = sqlc.arg(inverse), error = ''
WHERE id = sqlc.arg(id);

-- name: AgentMarkUndone :exec
UPDATE pending_actions SET status = 'undone', result = sqlc.arg(result) WHERE id = sqlc.arg(id);

-- name: AgentSetStatus :exec
UPDATE pending_actions SET status = sqlc.arg(status), error = sqlc.arg(error) WHERE id = sqlc.arg(id);
