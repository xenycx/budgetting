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

-- name: ReportCategoryNames :many
-- Every category (archived included) with its names, for labelling report rows.
SELECT c.id, c.slug, c.color_slot, c.sort, c.archived,
       COALESCE(ka.name, c.slug)::text AS name_ka,
       COALESCE(en.name, c.slug)::text AS name_en
FROM categories c
LEFT JOIN category_i18n ka ON ka.category_id = c.id AND ka.locale = 'ka'
LEFT JOIN category_i18n en ON en.category_id = c.id AND en.locale = 'en'
ORDER BY c.sort, c.slug;

-- name: ReportCategoryMonthlySpend :many
-- Expense spending per (month, category) in [from_at, to_at). category_id is
-- NULL for uncategorised rows (not possible today: expense_has_category).
SELECT to_char(t.occurred_at AT TIME ZONE @tz::text, 'YYYY-MM')::text AS period,
       t.category_id,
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
GROUP BY 1, 2
ORDER BY 1;

-- name: ReportCategorySpend :many
-- Expense spending per category in [from_at, to_at).
SELECT t.category_id,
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
GROUP BY 1;

-- name: ReportMerchantSpend :many
-- Expenses with a non-empty merchant in [from_at, to_at), grouped by the
-- trimmed, lower-cased merchant and category. last_merchant is the trimmed
-- spelling of the latest row of the group.
SELECT lower(btrim(t.merchant))::text AS merchant_key,
       (array_agg(btrim(t.merchant) ORDER BY t.occurred_at DESC, t.id DESC))[1]::text AS last_merchant,
       MAX(t.occurred_at)::timestamptz AS last_at,
       t.category_id,
       count(*)::bigint AS tx_count,
       SUM(t.amount_gel_minor)::bigint AS spent_minor
FROM transactions t
WHERE t.deleted_at IS NULL
  AND t.kind = 'expense'
  AND btrim(t.merchant) <> ''
  AND t.occurred_at >= @from_at AND t.occurred_at < @to_at
  AND (
        (@scope::text = 'all' AND (t.scope = 'household' OR (t.scope = 'personal' AND t.user_id = @user_id::uuid)))
     OR (@scope::text = 'personal' AND t.scope = 'personal' AND t.user_id = @user_id::uuid)
     OR (@scope::text = 'household' AND t.scope = 'household')
  )
GROUP BY 1, t.category_id;

-- name: ReportGoals :many
-- Non-archived goals (household-wide, no scope).
SELECT id, name, color_slot, target_minor, saved_minor, currency, created_at
FROM goals
WHERE NOT archived
ORDER BY created_at, id;

-- name: ReportGoalContributionsByMonth :many
-- Net contributions per (goal, month) in [from_at, to_at) for non-archived goals.
SELECT gc.goal_id,
       to_char(gc.created_at AT TIME ZONE @tz::text, 'YYYY-MM')::text AS period,
       SUM(gc.amount_minor)::bigint AS amount_minor
FROM goal_contributions gc
JOIN goals g ON g.id = gc.goal_id
WHERE NOT g.archived
  AND gc.created_at >= @from_at AND gc.created_at < @to_at
GROUP BY 1, 2;

-- name: ReportMemberSpend :many
-- Household expense spending per user in [from_at, to_at). Personal rows are
-- never counted. Lists every current member (ADMIN, or MEMBER on the
-- whitelist) even with zero spending, plus any other user who has household
-- spending in the window (so the items add up to the total).
WITH s AS (
    SELECT t.user_id, SUM(t.amount_gel_minor)::bigint AS spent_minor, count(*)::bigint AS tx_count
    FROM transactions t
    WHERE t.deleted_at IS NULL
      AND t.kind = 'expense'
      AND t.scope = 'household'
      AND t.occurred_at >= @from_at AND t.occurred_at < @to_at
    GROUP BY t.user_id
)
SELECT u.id AS user_id, u.name, u.email, u.avatar_url,
       COALESCE(s.spent_minor, 0)::bigint AS spent_minor,
       COALESCE(s.tx_count, 0)::bigint AS tx_count
FROM users u
LEFT JOIN s ON s.user_id = u.id
WHERE s.user_id IS NOT NULL
   OR u.role = 'ADMIN'
   OR EXISTS (SELECT 1 FROM member_whitelist w WHERE w.email = u.email)
ORDER BY spent_minor DESC, u.name, u.email;
