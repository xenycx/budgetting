package income

import (
	"context"

	"budgetting/internal/db/dbq"
)

// heal reconciles occurrences with ledger edits made outside this package:
//   - confirmed, but its transaction is soft-deleted or gone → back to expected
//     with unconfirmed_at set (as /unconfirm), so auto-confirm leaves it alone;
//     transaction_id is kept so a restore can be detected;
//   - expected, but still pointing at a transaction that is live again
//     (restored) → confirmed again.
//
// Runs lazily on read paths and in RunDaily; idempotent and cheap when there
// is nothing to fix. Changes are audited as actor system.
func (s *Service) heal(ctx context.Context) error {
	now := s.now()
	return s.inTx(ctx, func(q *dbq.Queries) error {
		relinked, err := q.IncomeRelinkRestored(ctx, &now)
		if err != nil {
			return err
		}
		for _, r := range relinked {
			if err := s.audit(ctx, q, systemActor, "income_occurrence.relink", "income_occurrence", r.ID.String(), nil,
				map[string]any{"status": StatusConfirmed, "transaction_id": r.TransactionID, "reason": "transaction restored"}); err != nil {
				return err
			}
		}
		reverted, err := q.IncomeHealReverted(ctx, &now)
		if err != nil {
			return err
		}
		for _, r := range reverted {
			if err := s.audit(ctx, q, systemActor, "income_occurrence.revert", "income_occurrence", r.ID.String(),
				map[string]any{"status": StatusConfirmed, "transaction_id": r.TransactionID},
				map[string]any{"status": StatusExpected, "reason": "transaction deleted"}); err != nil {
				return err
			}
		}
		if n := len(relinked) + len(reverted); n > 0 {
			s.log.Info("income: healed occurrences", "relinked", len(relinked), "reverted", len(reverted))
		}
		return nil
	})
}
