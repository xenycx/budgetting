-- NBG exchange rates (internal/fx). rate_micros = GEL per 1 unit × 1 000 000,
-- keyed by the NBG validity date (Asia/Tbilisi calendar day).

-- name: FXUpsertRates :exec
INSERT INTO fx_rates (date, code, rate_micros)
SELECT @date::date, unnest(@codes::text[]), unnest(@rates::bigint[])
ON CONFLICT (date, code) DO UPDATE
SET rate_micros = EXCLUDED.rate_micros, fetched_at = now();

-- name: FXLatestRate :one
SELECT date, rate_micros FROM fx_rates
WHERE code = @code AND date <= @on_date::date
ORDER BY date DESC
LIMIT 1;

-- name: FXLatestDate :one
SELECT COALESCE(MAX(date), '0001-01-01'::date)::date AS date
FROM fx_rates WHERE date <= @on_date::date;

-- name: FXMaxDate :one
SELECT COALESCE(MAX(date), '0001-01-01'::date)::date AS date FROM fx_rates;

-- name: FXRatesOn :many
SELECT date, code, rate_micros FROM fx_rates
WHERE date = @date::date
ORDER BY code;
