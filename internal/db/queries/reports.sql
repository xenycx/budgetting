-- Chart data (internal/reports). All sums are amount_gel_minor of non-deleted
-- rows. Visibility (docs/CONVENTIONS.md): scope 'all' = household rows + the
-- caller's personal rows; 'personal' = caller's personal rows; 'household' =
-- household rows. Day/month buckets use the @tz zone (Asia/Tbilisi).

-- name: ReportDailySpend :many
SELECT (t.occurred_at AT TIME ZONE @tz::text)::date AS day,
       SUM(t.amount_gel_minor)::bigint AS spent_minor
FROM transactions t
WHERE t.deleted_at IS NULL
  AND t.kind = 'expense'
  AND t.occurred_at >= @from_at AND t.occurred_at < @to_at
  AND (
        (@scope::text = 'all' AND (t.scope = 'household' OR (t.scope = 'personal' AND t.user_id = @user_id::uuid)))
     OR (@scope::text = 'personal' AND t.scope = 'personal' AND t.user_id = @user_id::uuid)
     OR (@scope::text = 'household' AND t.scope = 'household')
  )
GROUP BY day
ORDER BY day;

-- name: ReportBudgetTotal :one
SELECT COALESCE(SUM(limit_minor + carried_minor), 0)::bigint AS budget_minor
FROM envelopes WHERE period = @period::text;

-- name: ReportBudgetVsActual :many
WITH spent AS (
    SELECT t.category_id, SUM(t.amount_gel_minor)::bigint AS spent_minor
    FROM transactions t
    WHERE t.deleted_at IS NULL
      AND t.kind = 'expense'
      AND t.occurred_at >= @from_at AND t.occurred_at < @to_at
      AND (
            (@scope::text = 'all' AND (t.scope = 'household' OR (t.scope = 'personal' AND t.user_id = @user_id::uuid)))
         OR (@scope::text = 'personal' AND t.scope = 'personal' AND t.user_id = @user_id::uuid)
         OR (@scope::text = 'household' AND t.scope = 'household')
      )
    GROUP BY t.category_id
)
SELECT c.id AS category_id, c.slug, c.color_slot,
       COALESCE(ka.name, c.slug)::text AS name_ka,
       COALESCE(en.name, c.slug)::text AS name_en,
       COALESCE(e.limit_minor, 0)::bigint AS limit_minor,
       COALESCE(e.carried_minor, 0)::bigint AS carried_minor,
       COALESCE(s.spent_minor, 0)::bigint AS spent_minor
FROM categories c
LEFT JOIN envelopes e ON e.category_id = c.id AND e.period = @period::text
LEFT JOIN spent s ON s.category_id = c.id
LEFT JOIN category_i18n ka ON ka.category_id = c.id AND ka.locale = 'ka'
LEFT JOIN category_i18n en ON en.category_id = c.id AND en.locale = 'en'
WHERE NOT c.archived OR e.id IS NOT NULL OR s.spent_minor IS NOT NULL
ORDER BY c.sort, c.slug;

-- name: ReportMonthlyFlows :many
SELECT to_char(t.occurred_at AT TIME ZONE @tz::text, 'YYYY-MM')::text AS period,
       t.kind,
       SUM(t.amount_gel_minor)::bigint AS total_minor
FROM transactions t
WHERE t.deleted_at IS NULL
  AND t.occurred_at >= @from_at AND t.occurred_at < @to_at
  AND (
        (@scope::text = 'all' AND (t.scope = 'household' OR (t.scope = 'personal' AND t.user_id = @user_id::uuid)))
     OR (@scope::text = 'personal' AND t.scope = 'personal' AND t.user_id = @user_id::uuid)
     OR (@scope::text = 'household' AND t.scope = 'household')
  )
GROUP BY 1, 2
ORDER BY 1, 2;
