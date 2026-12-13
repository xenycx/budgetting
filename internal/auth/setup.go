package auth

import (
	"context"
	"fmt"
	"sync/atomic"

	"budgetting/internal/db/dbq"
)

// SetupState answers "does the install still need its first ADMIN?". Once an
// admin is seen the answer is cached and never flips back.
type SetupState struct {
	q    *dbq.Queries
	done atomic.Bool
}

// NewSetupState builds the state over db.
func NewSetupState(db dbq.DBTX) *SetupState { return &SetupState{q: dbq.New(db)} }

// NeedsSetup reports whether no ADMIN exists yet.
func (s *SetupState) NeedsSetup(ctx context.Context) (bool, error) {
	if s.done.Load() {
		return false, nil
	}
	n, err := s.q.CountAdmins(ctx)
	if err != nil {
		return false, fmt.Errorf("auth: count admins: %w", err)
	}
	if n > 0 {
		s.done.Store(true)
		return false, nil
	}
	return true, nil
}

// MarkAdminCreated records that the first ADMIN now exists (called by the
// OAuth callback right after creating it).
func (s *SetupState) MarkAdminCreated() { s.done.Store(true) }
