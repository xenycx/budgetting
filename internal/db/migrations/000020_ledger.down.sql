DROP INDEX IF EXISTS envelopes_open_idx;
ALTER TABLE bills DROP CONSTRAINT IF EXISTS bills_personal_has_owner;
ALTER TABLE bills DROP COLUMN IF EXISTS user_id;
DROP INDEX IF EXISTS transactions_keyset_idx;
DROP INDEX IF EXISTS transactions_bill_idx;
ALTER TABLE transactions DROP COLUMN IF EXISTS bill_id;
