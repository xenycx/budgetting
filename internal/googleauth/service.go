// Package googleauth implements Google OAuth sign-in (PLAN.md §1 Setup & admin
// gate, §2.1 Login, §5): /auth/google/login and /auth/google/callback, the
// first-sign-in-becomes-ADMIN rule, the household whitelist check, sealed
// refresh-token storage and a refreshing TokenSource for later phases.
//
// With GOOGLE_FAKE=1 (never in production) a fake provider and a development
// consent page at /auth/fake/consent replace Google entirely.
package googleauth

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/oauth2"

	"budgetting/internal/auth"
	"budgetting/internal/config"
	"budgetting/internal/core"
	"budgetting/internal/crypto"
	"budgetting/internal/db/dbq"
	"budgetting/internal/httpapi"
	"budgetting/internal/settings"
)

// Login error codes appended as /login?error=<code>.
const (
	ErrCodeNotInvited      = "not_invited"
	ErrCodeNotConfigured   = "not_configured"
	ErrCodeStateMismatch   = "state_mismatch"
	ErrCodeDenied          = "denied"
	ErrCodeOAuthFailed     = "oauth_failed"
	ErrCodeEmailUnverified = "email_unverified"
	// ErrCodeJoinRequested: not invited, but the household takes join
	// requests and this sign-in was recorded as one for an admin to approve.
	ErrCodeJoinRequested = "join_requested"
)

// ErrNoToken is returned by TokenSource when the user has no stored Google token.
var ErrNoToken = errors.New("googleauth: no stored Google token for user")

var errNotInvited = errors.New("googleauth: not invited")

// signInLockKey serialises sign-ins so two simultaneous first sign-ins cannot
// both become ADMIN.
const signInLockKey int64 = 0x62756467_00000001

// Service is the Google sign-in module. It implements httpapi.Module.
type Service struct {
	cfg      *config.Config
	pool     *pgxpool.Pool
	auth     *auth.Service
	settings *settings.Store
	sealer   *crypto.Sealer
	log      *slog.Logger
	provider Provider
	clock    core.Clock
}

// Option customises the Service (tests).
type Option func(*Service)

// WithProvider replaces the identity provider.
func WithProvider(p Provider) Option { return func(s *Service) { s.provider = p } }

// WithClock replaces the clock.
func WithClock(c core.Clock) Option { return func(s *Service) { s.clock = c } }

// New builds the service. The provider is the fake one when cfg.GoogleFake,
// otherwise Google. Credentials are resolved per request from settings
// (env wins over values saved by the setup wizard). log may be nil.
func New(cfg *config.Config, pool *pgxpool.Pool, authSvc *auth.Service, store *settings.Store, sealer *crypto.Sealer, log *slog.Logger, opts ...Option) *Service {
	if log == nil {
		log = slog.Default()
	}
	s := &Service{cfg: cfg, pool: pool, auth: authSvc, settings: store, sealer: sealer, log: log, clock: core.SystemClock{}}
	if cfg.GoogleFake {
		s.provider = FakeProvider{}
	} else {
		s.provider = NewGoogleProvider()
	}
	for _, o := range opts {
		o(s)
	}
	return s
}

// Register mounts the OAuth routes on /auth. The fake consent routes exist
// only when GOOGLE_FAKE=1 outside production.
func (s *Service) Register(r *httpapi.Routes) {
	r.Auth.GET("/google/login", s.login)
	r.Auth.GET("/google/callback", s.callback)
	if s.cfg.GoogleFake && !s.cfg.IsProduction() {
		r.Auth.GET("/fake/consent", s.fakeConsentPage)
		r.Auth.POST("/fake/consent", s.fakeConsentSubmit)
	}
}

// client resolves the OAuth client; ok is false when not configured.
func (s *Service) client(ctx context.Context) (Client, bool, error) {
	if s.cfg.GoogleFake {
		return Client{ID: "fake-client", RedirectURL: s.cfg.GoogleRedirectURL}, true, nil
	}
	eff, err := s.settings.Effective(ctx)
	if err != nil {
		return Client{}, false, err
	}
	if !eff.GoogleConfigured() {
		return Client{}, false, nil
	}
	return Client{
		ID:          eff.GoogleClientID.Value,
		Secret:      eff.GoogleClientSecret.Value.Reveal(),
		RedirectURL: s.cfg.GoogleRedirectURL,
	}, true, nil
}

func (s *Service) fail(c *gin.Context, code string, err error) {
	if err != nil {
		s.log.Warn("google sign-in failed", "reason", code, "err", describeErr(err))
	}
	c.Header("Cache-Control", "no-store")
	c.Redirect(http.StatusFound, "/login?error="+url.QueryEscape(code))
}

// describeErr keeps provider response bodies out of logs.
func orRoot(p string) string {
	if p == "" {
		return "/"
	}
	return p
}

// withQuery appends k=v to a same-site path that may already have a query.
func withQuery(p, k, v string) string {
	sep := "?"
	if strings.Contains(p, "?") {
		sep = "&"
	}
	return p + sep + url.QueryEscape(k) + "=" + url.QueryEscape(v)
}

func describeErr(err error) string {
	var re *oauth2.RetrieveError
	if errors.As(err, &re) {
		status := 0
		if re.Response != nil {
			status = re.Response.StatusCode
		}
		return fmt.Sprintf("token endpoint: status %d error %q", status, re.ErrorCode)
	}
	return err.Error()
}

func (s *Service) login(c *gin.Context) {
	cl, ok, err := s.client(c.Request.Context())
	if err != nil {
		s.fail(c, ErrCodeOAuthFailed, err)
		return
	}
	if !ok {
		s.fail(c, ErrCodeNotConfigured, nil)
		return
	}
	p := statePayload{
		State:    crypto.RandomToken(24),
		Verifier: oauth2.GenerateVerifier(),
		Next:     safeNext(c.Query("next")),
		Calendar: c.Query("calendar") == "1",
		Exp:      s.clock.Now().Add(stateTTL).Unix(),
	}
	if p.Calendar {
		cl.Scopes = CalendarScopes
	}
	if err := s.setState(c, p); err != nil {
		s.fail(c, ErrCodeOAuthFailed, err)
		return
	}
	c.Header("Cache-Control", "no-store")
	c.Redirect(http.StatusFound, s.provider.AuthCodeURL(cl, p.State, p.Verifier))
}

func (s *Service) callback(c *gin.Context) {
	ctx := c.Request.Context()
	st, haveState := s.readState(c)
	s.clearState(c)

	if e := c.Query("error"); e != "" {
		if e == "access_denied" && haveState && st.Calendar {
			// Declining Calendar keeps the user signed in; tell the page.
			c.Header("Cache-Control", "no-store")
			c.Redirect(http.StatusFound, withQuery(orRoot(st.Next), "calendar", "denied"))
			return
		}
		if e == "access_denied" {
			s.fail(c, ErrCodeDenied, nil)
		} else {
			s.fail(c, ErrCodeOAuthFailed, fmt.Errorf("provider returned error %q", e))
		}
		return
	}
	q := c.Query("state")
	if !haveState || q == "" || !crypto.Equal(q, st.State) {
		s.fail(c, ErrCodeStateMismatch, nil)
		return
	}
	code := c.Query("code")
	if code == "" {
		s.fail(c, ErrCodeOAuthFailed, errors.New("missing code"))
		return
	}
	cl, ok, err := s.client(ctx)
	if err != nil {
		s.fail(c, ErrCodeOAuthFailed, err)
		return
	}
	if !ok {
		s.fail(c, ErrCodeNotConfigured, nil)
		return
	}
	tok, err := s.provider.Exchange(ctx, cl, code, st.Verifier)
	if err != nil {
		s.fail(c, ErrCodeOAuthFailed, err)
		return
	}
	id, err := s.provider.UserInfo(ctx, cl, tok)
	if err != nil {
		s.fail(c, ErrCodeOAuthFailed, err)
		return
	}
	id.Email = strings.ToLower(strings.TrimSpace(id.Email))
	if id.Sub == "" || id.Email == "" {
		s.fail(c, ErrCodeOAuthFailed, errors.New("identity without sub or email"))
		return
	}
	if !id.EmailVerified {
		s.fail(c, ErrCodeEmailUnverified, nil)
		return
	}

	res, err := s.signIn(ctx, id, tok)
	if errors.Is(err, errNotInvited) {
		requested, rerr := s.recordJoinRequest(ctx, id)
		if rerr != nil {
			s.log.Warn("googleauth: join request not saved", "err", rerr)
		}
		if requested {
			s.fail(c, ErrCodeJoinRequested, nil)
			return
		}
		s.fail(c, ErrCodeNotInvited, nil)
		return
	}
	if err != nil {
		s.fail(c, ErrCodeOAuthFailed, err)
		return
	}
	// Only after commit: the cached flag never flips back.
	if res.createdAdmin {
		s.auth.Setup().MarkAdminCreated()
	}
	if _, err := s.auth.StartSession(c, res.user); err != nil {
		s.fail(c, ErrCodeOAuthFailed, err)
		return
	}
	dest := orRoot(st.Next)
	if st.Calendar {
		status := "connected"
		if !res.calendarGranted {
			status = "denied" // signed in, but the Calendar box was unticked
		}
		dest = withQuery(dest, "calendar", status)
	} else if res.user.Role == auth.RoleAdmin && !res.householdDone {
		dest = "/setup?step=3"
	}
	c.Header("Cache-Control", "no-store")
	c.Redirect(http.StatusFound, dest)
}

type signInResult struct {
	calendarGranted bool
	user            dbq.User
	created         bool
	createdAdmin    bool
	householdDone   bool
}

// signIn decides who the identity is in one transaction under an advisory lock:
// existing user (by google_sub, else by email → sub is bound) → profile update;
// no ADMIN yet → new ADMIN; whitelisted email → new MEMBER; else errNotInvited
// (nothing written). Existing MEMBERs must still be on the whitelist.
func (s *Service) signIn(ctx context.Context, id Identity, tok *oauth2.Token) (signInResult, error) {
	var res signInResult
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock($1)", signInLockKey); err != nil {
			return err
		}
		q := dbq.New(tx)
		locale := "ka"
		hh, err := q.GetHousehold(ctx)
		switch {
		case err == nil:
			locale = hh.DefaultLocale
			res.householdDone = hh.SetupCompletedAt != nil
		case !errors.Is(err, pgx.ErrNoRows):
			return err
		}

		user, found, err := s.findUser(ctx, tx, q, id)
		if err != nil {
			return err
		}
		switch {
		case found:
			if user.Role != auth.RoleAdmin {
				ok, err := stillInvited(ctx, q, user.Email, id.Email)
				if err != nil {
					return err
				}
				if !ok {
					return errNotInvited
				}
			}
			if user, err = s.updateProfile(ctx, q, user, id); err != nil {
				return err
			}
		default:
			admins, err := q.CountAdmins(ctx)
			if err != nil {
				return err
			}
			role := auth.RoleAdmin
			if admins > 0 {
				ok, err := q.IsWhitelisted(ctx, id.Email)
				if err != nil {
					return err
				}
				if !ok {
					return errNotInvited
				}
				role = auth.RoleMember
			}
			user, err = q.CreateUser(ctx, dbq.CreateUserParams{
				GoogleSub: id.Sub, Email: id.Email, Name: id.Name, AvatarUrl: id.Picture, Role: role, Locale: locale,
			})
			if err != nil {
				return err
			}
			res.created, res.createdAdmin = true, role == auth.RoleAdmin
			after, _ := json.Marshal(map[string]string{"email": user.Email, "role": user.Role})
			uid := user.ID
			if err := q.InsertAudit(ctx, dbq.InsertAuditParams{
				UserID: &uid, Actor: "system", Action: "user.create", Entity: "user", EntityID: user.ID.String(), After: after,
			}); err != nil {
				return err
			}
		}
		res.user = user
		granted, _ := tok.Extra("scope").(string)
		res.calendarGranted = HasCalendarScope(granted)
		return s.storeToken(ctx, s.settings.WithTx(tx), user.ID, tok)
	})
	return res, err
}

func (s *Service) findUser(ctx context.Context, tx pgx.Tx, q *dbq.Queries, id Identity) (dbq.User, bool, error) {
	u, err := q.GetUserByGoogleSub(ctx, id.Sub)
	if err == nil {
		return u, true, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return dbq.User{}, false, err
	}
	u, err = q.GetUserByEmail(ctx, id.Email)
	if errors.Is(err, pgx.ErrNoRows) {
		return dbq.User{}, false, nil
	}
	if err != nil {
		return dbq.User{}, false, err
	}
	// Same verified email, new Google account id: bind it.
	if _, err := tx.Exec(ctx, "UPDATE users SET google_sub = $2 WHERE id = $1", u.ID, id.Sub); err != nil {
		return dbq.User{}, false, err
	}
	u.GoogleSub = id.Sub
	return u, true, nil
}

func stillInvited(ctx context.Context, q *dbq.Queries, emails ...string) (bool, error) {
	for _, e := range emails {
		ok, err := q.IsWhitelisted(ctx, e)
		if err != nil || ok {
			return ok, err
		}
	}
	return false, nil
}

// moveInvite keeps a MEMBER's whitelist row in step with their Google email.
func moveInvite(ctx context.Context, q *dbq.Queries, from, to string) error {
	onNew, err := q.IsWhitelisted(ctx, to)
	if err != nil {
		return err
	}
	onOld, err := q.IsWhitelisted(ctx, from)
	if err != nil || !onOld {
		return err
	}
	var inviter *uuid.UUID
	rows, err := q.ListWhitelist(ctx)
	if err != nil {
		return err
	}
	for _, w := range rows {
		if w.Email == from {
			inviter = w.InvitedBy
		}
	}
	if err := q.RemoveWhitelist(ctx, from); err != nil {
		return err
	}
	if onNew {
		return nil
	}
	_, err = q.AddWhitelist(ctx, dbq.AddWhitelistParams{Email: to, InvitedBy: inviter})
	return err
}

func (s *Service) updateProfile(ctx context.Context, q *dbq.Queries, u dbq.User, id Identity) (dbq.User, error) {
	email := id.Email
	if email != u.Email {
		other, err := q.GetUserByEmail(ctx, email)
		switch {
		case err == nil && other.ID != u.ID:
			email = u.Email // taken by another account: keep the stored one
		case err != nil && !errors.Is(err, pgx.ErrNoRows):
			return u, err
		}
	}
	if email != u.Email && u.Role != auth.RoleAdmin {
		if err := moveInvite(ctx, q, u.Email, email); err != nil {
			return u, err
		}
	}
	name, avatar := id.Name, id.Picture
	if name == "" {
		name = u.Name
	}
	if avatar == "" {
		avatar = u.AvatarUrl
	}
	return q.UpdateUserProfile(ctx, dbq.UpdateUserProfileParams{ID: u.ID, Name: name, AvatarUrl: avatar, Email: email})
}

// storeToken seals the user's tokens. Only Calendar grants are stored: a plain
// sign-in (identity scopes) never replaces a stored Calendar token. When
// Google sends no new refresh token the stored one is kept; with neither,
// nothing is stored (sign-in proceeds).
func (s *Service) storeToken(ctx context.Context, st *settings.Store, userID uuid.UUID, tok *oauth2.Token) error {
	refresh := tok.RefreshToken
	scopes, _ := tok.Extra("scope").(string)
	if scopes != "" && !HasCalendarScope(scopes) {
		return nil
	}
	if refresh == "" || scopes == "" {
		old, ok, err := st.GetOAuthToken(ctx, userID)
		if err != nil {
			s.log.Warn("stored google token unreadable; replacing", "user", userID, "err", err)
		} else if ok {
			if refresh == "" {
				refresh = old.RefreshToken.Reveal()
			}
			if scopes == "" {
				scopes = old.Scopes
			}
		}
	}
	if refresh == "" {
		s.log.Warn("google sign-in without refresh token; calendar access unavailable until next consent", "user", userID)
		return nil
	}
	var exp *time.Time
	if !tok.Expiry.IsZero() {
		e := tok.Expiry
		exp = &e
	}
	return st.PutOAuthToken(ctx, userID, settings.OAuthToken{
		RefreshToken: settings.NewSecret(refresh),
		AccessToken:  settings.NewSecret(tok.AccessToken),
		Scopes:       scopes,
		Expiry:       exp,
	})
}

// TokenSource returns a refreshing Google token source for userID built from
// the sealed refresh token. Refreshed access tokens (and rotated refresh
// tokens) are persisted. The source outlives ctx's cancellation. In fake mode
// it yields a static fake token. Returns ErrNoToken when nothing is stored.
func (s *Service) TokenSource(ctx context.Context, userID uuid.UUID) (oauth2.TokenSource, error) {
	tok, ok, err := s.settings.GetOAuthToken(ctx, userID)
	if err != nil {
		return nil, err
	}
	if !ok {
		if s.cfg.GoogleFake {
			return s.provider.TokenSource(ctx, Client{}, nil), nil
		}
		return nil, ErrNoToken
	}
	cl, configured, err := s.client(ctx)
	if err != nil {
		return nil, err
	}
	if !configured {
		return nil, errors.New("googleauth: Google OAuth is not configured")
	}
	t := tok.OAuth2()
	if tok.Expiry == nil {
		t.AccessToken = "" // unknown expiry: force a refresh rather than trust it forever
	}
	src := s.provider.TokenSource(context.WithoutCancel(ctx), cl, t)
	return &persistingSource{
		src: src, store: s.settings, log: s.log, userID: userID, scopes: tok.Scopes,
		lastAccess: t.AccessToken, lastRefresh: t.RefreshToken,
	}, nil
}

type persistingSource struct {
	mu          sync.Mutex
	src         oauth2.TokenSource
	store       *settings.Store
	log         *slog.Logger
	userID      uuid.UUID
	scopes      string
	lastAccess  string
	lastRefresh string
}

func (p *persistingSource) Token() (*oauth2.Token, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	t, err := p.src.Token()
	if err != nil {
		return nil, err
	}
	if t.AccessToken == p.lastAccess {
		return t, nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var exp *time.Time
	if !t.Expiry.IsZero() {
		e := t.Expiry
		exp = &e
	}
	if t.RefreshToken != "" && t.RefreshToken != p.lastRefresh {
		err = p.store.PutOAuthToken(ctx, p.userID, settings.OAuthToken{
			RefreshToken: settings.NewSecret(t.RefreshToken), AccessToken: settings.NewSecret(t.AccessToken),
			Scopes: p.scopes, Expiry: exp,
		})
		if err == nil {
			p.lastRefresh = t.RefreshToken
		}
	} else {
		err = p.store.UpdateOAuthAccessToken(ctx, p.userID, settings.NewSecret(t.AccessToken), exp)
	}
	if err != nil {
		p.log.Warn("persisting refreshed google token failed", "user", p.userID, "err", err)
	} else {
		p.lastAccess = t.AccessToken
	}
	return t, nil
}

// recordJoinRequest keeps an uninvited sign-in as a join request when the
// household allows requests (household_settings.allow_join_requests). It
// grants nothing: an admin must approve it. Repeated sign-ins refresh it.
func (s *Service) recordJoinRequest(ctx context.Context, id Identity) (bool, error) {
	var allow bool
	err := s.pool.QueryRow(ctx, "SELECT allow_join_requests FROM household_settings LIMIT 1").Scan(&allow)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && !allow) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	name, avatar := id.Name, id.Picture
	if len(name) > 200 {
		name = name[:200]
	}
	if len(avatar) > 2000 {
		avatar = ""
	}
	_, err = s.pool.Exec(ctx, `INSERT INTO join_requests (email, name, avatar_url) VALUES ($1, $2, $3)
		ON CONFLICT (email) DO UPDATE SET name = EXCLUDED.name, avatar_url = EXCLUDED.avatar_url, requested_at = now()`,
		id.Email, name, avatar)
	return err == nil, err
}
