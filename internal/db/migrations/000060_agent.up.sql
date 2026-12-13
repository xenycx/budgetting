-- A8 agent: explicit order of actions staged in the same group (created_at
-- ties when several tool calls are staged in one round).
ALTER TABLE pending_actions ADD COLUMN seq SMALLINT NOT NULL DEFAULT 0;
CREATE INDEX pending_actions_status_idx ON pending_actions (user_id, status, created_at DESC);
