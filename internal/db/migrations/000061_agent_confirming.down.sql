UPDATE pending_actions SET status = 'failed', error = 'interrupted while confirming' WHERE status = 'confirming';
ALTER TABLE pending_actions DROP CONSTRAINT pending_actions_status_check;
ALTER TABLE pending_actions ADD CONSTRAINT pending_actions_status_check
    CHECK (status IN ('staged', 'confirmed', 'rejected', 'undone', 'expired', 'failed'));
