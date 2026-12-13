-- name: GetPreferences :one
SELECT * FROM user_preferences WHERE user_id = $1;

-- name: EnsurePreferences :one
INSERT INTO user_preferences (user_id, locale) VALUES ($1, $2)
ON CONFLICT (user_id) DO UPDATE SET user_id = EXCLUDED.user_id
RETURNING *;

-- name: UpdatePreferences :one
UPDATE user_preferences SET
    theme = $2, chart = $3, widgets = $4, locale = $5, display_currency = $6, updated_at = now()
WHERE user_id = $1 RETURNING *;

-- name: SetOnboarded :one
UPDATE user_preferences SET onboarded_at = sqlc.narg(onboarded_at), updated_at = now()
WHERE user_id = $1 RETURNING *;
