-- A5 (income engine + goals).

-- starts_on: first civil date (Asia/Tbilisi) the rule's schedule applies from.
-- Occurrences are never materialised before it, so creating or re-scheduling a
-- rule never invents past paydays (which auto-confirm would then book).
ALTER TABLE income_rules ADD COLUMN starts_on DATE;
UPDATE income_rules SET starts_on = (created_at AT TIME ZONE 'Asia/Tbilisi')::date;
ALTER TABLE income_rules ALTER COLUMN starts_on SET NOT NULL;
ALTER TABLE income_rules ALTER COLUMN starts_on SET DEFAULT CURRENT_DATE;

-- unconfirmed_at: set when a confirmed occurrence is undone, so the daily
-- auto-confirm job does not immediately re-confirm it.
ALTER TABLE income_occurrences ADD COLUMN unconfirmed_at TIMESTAMPTZ;

-- Free-text note on a goal contribution / withdrawal.
ALTER TABLE goal_contributions ADD COLUMN note TEXT NOT NULL DEFAULT '';

CREATE INDEX income_rules_active_idx ON income_rules (active, scope, user_id);
CREATE INDEX income_occurrences_tx_idx ON income_occurrences (transaction_id);
