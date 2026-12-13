DROP INDEX IF EXISTS pending_actions_status_idx;
ALTER TABLE pending_actions DROP COLUMN IF EXISTS seq;
