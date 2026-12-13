DROP INDEX IF EXISTS income_occurrences_tx_idx;
DROP INDEX IF EXISTS income_rules_active_idx;
ALTER TABLE goal_contributions DROP COLUMN IF EXISTS note;
ALTER TABLE income_occurrences DROP COLUMN IF EXISTS unconfirmed_at;
ALTER TABLE income_rules DROP COLUMN IF EXISTS starts_on;
