-- name: CountAdmins :one
SELECT count(*) FROM users WHERE role = 'ADMIN';

-- name: CountUsers :one
SELECT count(*) FROM users;

-- name: GetUser :one
SELECT * FROM users WHERE id = $1;

-- name: GetUserByEmail :one
SELECT * FROM users WHERE email = lower(sqlc.arg(email)::text);

-- name: GetUserByGoogleSub :one
SELECT * FROM users WHERE google_sub = $1;

-- name: ListUsers :many
SELECT * FROM users ORDER BY created_at;

-- name: CreateUser :one
INSERT INTO users (google_sub, email, name, avatar_url, role, locale)
VALUES ($1, lower(sqlc.arg(email)::text), $2, $3, $4, $5)
RETURNING *;

-- name: UpdateUserProfile :one
UPDATE users SET name = $2, avatar_url = $3, email = lower(sqlc.arg(email)::text)
WHERE id = $1 RETURNING *;

-- name: UpdateUserLocale :exec
UPDATE users SET locale = $2 WHERE id = $1;

-- name: DeleteUser :exec
DELETE FROM users WHERE id = $1 AND role <> 'ADMIN';

-- name: ListWhitelist :many
SELECT * FROM member_whitelist ORDER BY created_at;

-- name: IsWhitelisted :one
SELECT EXISTS (SELECT 1 FROM member_whitelist WHERE email = lower(sqlc.arg(email)::text));

-- name: AddWhitelist :one
INSERT INTO member_whitelist (email, invited_by)
VALUES (lower(sqlc.arg(email)::text), sqlc.narg(invited_by))
ON CONFLICT (email) DO UPDATE SET email = EXCLUDED.email
RETURNING *;

-- name: RemoveWhitelist :exec
DELETE FROM member_whitelist WHERE email = lower(sqlc.arg(email)::text);
