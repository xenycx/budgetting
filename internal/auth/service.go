package auth

import (
	"context"
	"log/slog"
	"net/url"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5/pgxpool"

	"budgetting/internal/config"
	"budgetting/internal/crypto"
	"budgetting/internal/db/dbq"
	"budgetting/internal/httpapi"
)

// Service bundles the session store, cookies, guards and setup state.
type Service struct {
	cfg        *config.Config
	log        *slog.Logger
	store      *Store
	setup      *SetupState
	prod       bool
	baseOrigin string // scheme://host[:port] of cfg.BaseURL, lower-case
}

// New builds the auth service. log may be nil.
func New(cfg *config.Config, pool *pgxpool.Pool, log *slog.Logger) *Service {
	if log == nil {
		log = slog.Default()
	}
	s := &Service{
		cfg:   cfg,
		log:   log,
		store: NewStore(pool),
		setup: NewSetupState(pool),
		prod:  cfg.IsProduction(),
	}
	if u, err := url.Parse(cfg.BaseURL); err == nil && u.Host != "" {
		s.baseOrigin = normalizeOrigin(u)
	}
	return s
}

// Sessions exposes the session store (e.g. DeleteUser when a member is removed).
func (s *Service) Sessions() *Store { return s.store }

// Setup exposes the shared setup state (NeedsSetup / MarkAdminCreated).
func (s *Service) Setup() *SetupState { return s.setup }

// Guards returns the middlewares for httpapi.New.
func (s *Service) Guards() httpapi.Guards {
	return httpapi.Guards{
		Session: s.sessionMW,
		Member:  s.memberMW,
		Admin:   s.adminMW,
		CSRF:    s.csrfMW,
		Setup:   s.setupMW,
		Gate:    s.gateMW,
	}
}

// StartSession signs user in on this response: it ends any session named by
// the request's cookie (rotation), creates a new one, sets both cookies and
// puts the principal in the context. Used by the OAuth callback.
func (s *Service) StartSession(c *gin.Context, user dbq.User) (*Principal, error) {
	ctx := c.Request.Context()
	if old, err := c.Cookie(s.sessionCookieName()); err == nil && old != "" {
		if err := s.store.Delete(ctx, old); err != nil {
			return nil, err
		}
	}
	token, csrf, err := s.store.Create(ctx, user.ID, c.Request.UserAgent())
	if err != nil {
		return nil, err
	}
	s.setCookies(c, token, csrf)
	p := newPrincipal(user, dbq.Session{ID: crypto.HashToken(token), Csrf: csrf})
	c.Set(ctxPrincipal, p)
	return p, nil
}

// EndSession deletes the current session (if any) and clears both cookies.
func (s *Service) EndSession(c *gin.Context) error {
	ctx := c.Request.Context()
	var err error
	if p, ok := CurrentUser(c); ok {
		err = s.store.deleteID(ctx, p.sessionID)
	} else if tok, cerr := c.Cookie(s.sessionCookieName()); cerr == nil && tok != "" {
		err = s.store.Delete(ctx, tok)
	}
	s.clearCookies(c)
	c.Set(ctxPrincipal, (*Principal)(nil))
	return err
}

// CleanupExpired deletes expired sessions once.
func (s *Service) CleanupExpired(ctx context.Context) (int64, error) {
	return s.store.DeleteExpired(ctx)
}

// RunCleanup deletes expired sessions now and then every interval until ctx
// is done. Run it in its own goroutine.
func (s *Service) RunCleanup(ctx context.Context, every time.Duration) {
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		if n, err := s.CleanupExpired(ctx); err != nil {
			if ctx.Err() == nil {
				s.log.Warn("session cleanup failed", "err", err)
			}
		} else if n > 0 {
			s.log.Info("expired sessions removed", "count", n)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}
