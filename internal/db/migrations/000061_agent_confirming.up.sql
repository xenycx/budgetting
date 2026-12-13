-- A8 agent: 'confirming' = ledger part committed, Google Calendar calls in
-- flight (a linked event needs the expense committed first). Guards against a
-- second confirm while the calendar calls run.
ALTER TABLE pending_actions DROP CONSTRAINT pending_actions_status_check;
ALTER TABLE pending_actions ADD CONSTRAINT pending_actions_status_check
    CHECK (status IN ('staged', 'confirming', 'confirmed', 'rejected', 'undone', 'expired', 'failed'));
