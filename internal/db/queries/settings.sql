-- name: GetSetting :one
SELECT * FROM app_settings WHERE key = $1;

-- name: ListSettingKeys :many
SELECT key, updated_at FROM app_settings ORDER BY key;

-- name: PutSetting :exec
INSERT INTO app_settings (key, value_sealed, updated_at) VALUES ($1, $2, now())
ON CONFLICT (key) DO UPDATE SET value_sealed = EXCLUDED.value_sealed, updated_at = now();

-- name: DeleteSetting :exec
DELETE FROM app_settings WHERE key = $1;

-- name: GetOAuthToken :one
SELECT * FROM oauth_tokens WHERE user_id = $1;

-- name: PutOAuthToken :exec
INSERT INTO oauth_tokens (user_id, refresh_token_sealed, access_token_sealed, scopes, expiry, updated_at)
VALUES ($1, $2, $3, $4, $5, now())
ON CONFLICT (user_id) DO UPDATE SET
    refresh_token_sealed = EXCLUDED.refresh_token_sealed,
    access_token_sealed  = EXCLUDED.access_token_sealed,
    scopes = EXCLUDED.scopes, expiry = EXCLUDED.expiry, updated_at = now();

-- name: UpdateOAuthAccessToken :exec
UPDATE oauth_tokens SET access_token_sealed = $2, expiry = $3, updated_at = now() WHERE user_id = $1;

-- name: DeleteOAuthToken :exec
DELETE FROM oauth_tokens WHERE user_id = $1;

-- name: GetHousehold :one
SELECT * FROM household_settings WHERE id = true;

-- name: UpdateHousehold :one
UPDATE household_settings SET
    primary_currency = $1, default_locale = $2,
    opening_balance_minor = $3, opening_balance_at = $4,
    setup_completed_at = COALESCE(setup_completed_at, now()), updated_at = now()
WHERE id = true RETURNING *;

-- name: InsertAudit :exec
INSERT INTO audit_log (user_id, actor, action, entity, entity_id, before, after)
VALUES ($1, $2, $3, $4, $5, $6, $7);

-- name: ListAudit :many
SELECT * FROM audit_log WHERE entity = $1 AND entity_id = $2 ORDER BY at DESC LIMIT 50;
