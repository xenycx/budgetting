DROP TABLE IF EXISTS sms_messages;
DROP TABLE IF EXISTS sms_tokens;
UPDATE transactions SET source = 'manual' WHERE source = 'sms';
ALTER TABLE transactions DROP CONSTRAINT transactions_source_check;
ALTER TABLE transactions ADD CONSTRAINT transactions_source_check
    CHECK (source IN ('manual', 'agent', 'income_rule'));
