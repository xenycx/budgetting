-- A4 ledger additions.
-- transactions.bill_id: an expense that pays a bill ("Paid · linked to expense").
-- bills.user_id: owner of the bill (personal bills are visible only to their owner).
ALTER TABLE transactions ADD COLUMN bill_id UUID REFERENCES bills(id) ON DELETE SET NULL;
CREATE INDEX transactions_bill_idx ON transactions (bill_id, occurred_at) WHERE bill_id IS NOT NULL AND deleted_at IS NULL;
-- keyset pagination: ORDER BY occurred_at DESC, id DESC
CREATE INDEX transactions_keyset_idx ON transactions (occurred_at DESC, id DESC) WHERE deleted_at IS NULL;

ALTER TABLE bills ADD COLUMN user_id UUID REFERENCES users(id);
ALTER TABLE bills ADD CONSTRAINT bills_personal_has_owner CHECK (scope = 'household' OR user_id IS NOT NULL);

CREATE INDEX envelopes_open_idx ON envelopes (period) WHERE closed_at IS NULL;
