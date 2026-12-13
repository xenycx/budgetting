package smsimport

// Routes (docs/api/sms.md):
//   POST   /api/sms/import    phone → server; "Authorization: Bearer <key>" (no session, no CSRF)
//   GET    /api/sms           member: key status, scope, last messages
//   POST   /api/sms/key       member: create or replace the key {"scope"?}; the key is shown once
//   DELETE /api/sms/key       member: turn the import off
//   PUT    /api/sms/settings  member: {"scope": "household"|"personal"}
//   POST   /api/sms/preview   member: {"text"} → what the message would become (saves nothing)
//
// Privacy: the SMS text is never stored or logged; only its SHA-256 (for
// de-duplication) and a short summary of what was understood.

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"budgetting/internal/auth"
	"budgetting/internal/core"
	"budgetting/internal/httpapi"
	"budgetting/internal/ledger"
	"budgetting/internal/money"
)

// Limits.
const (
	MaxBody        = 16 << 10 // one SMS (with JSON overhead)
	MaxPerHour     = 300      // messages per user per hour
	keyPrefix      = "qisa_"
	recentMessages = 10
)

// Service imports forwarded SMS.
type Service struct {
	pool   *pgxpool.Pool
	ledger *ledger.Service
	clock  core.Clock
	loc    *time.Location
	log    *slog.Logger
}

// NewService builds the service.
func NewService(pool *pgxpool.Pool, lg *ledger.Service, clock core.Clock, loc *time.Location, log *slog.Logger) *Service {
	if clock == nil {
		clock = core.SystemClock{}
	}
	if loc == nil {
		loc = ledger.DefaultLocation()
	}
	if log == nil {
		log = slog.Default()
	}
	return &Service{pool: pool, ledger: lg, clock: clock, loc: loc, log: log}
}

// Register implements httpapi.Module.
func (s *Service) Register(r *httpapi.Routes) {
	r.Webhook.POST("/sms/import", s.importSMS)
	r.Member.GET("/sms", s.status)
	r.Member.POST("/sms/key", s.createKey)
	r.Member.DELETE("/sms/key", s.deleteKey)
	r.Member.PUT("/sms/settings", s.putSettings)
	r.Member.POST("/sms/preview", s.preview)
}

func hashKey(k string) []byte {
	h := sha256.Sum256([]byte(k))
	return h[:]
}

// bodyHash identifies a message per user (whitespace-insensitive).
func bodyHash(user uuid.UUID, text string) []byte {
	norm := strings.Join(strings.Fields(text), " ")
	h := sha256.Sum256([]byte(user.String() + "\x00" + norm))
	return h[:]
}

// ── status / key ───────────────────────────────────────────────────────────

// Message is one received SMS as listed to its owner.
type Message struct {
	ReceivedAt    time.Time  `json:"received_at"`
	Status        string     `json:"status"` // imported | ignored | test | failed
	Reason        string     `json:"reason,omitempty"`
	Summary       string     `json:"summary"`
	TransactionID *uuid.UUID `json:"transaction_id"`
}

// Status is GET /api/sms.
type Status struct {
	Enabled    bool       `json:"enabled"`
	Scope      string     `json:"scope"`
	CreatedAt  *time.Time `json:"created_at"`
	LastUsedAt *time.Time `json:"last_used_at"`
	Messages   []Message  `json:"messages"`
	// Key is set only in the answer to POST /api/sms/key.
	Key string `json:"key,omitempty"`
}

func (s *Service) loadStatus(ctx context.Context, user uuid.UUID) (Status, error) {
	st := Status{Scope: "household", Messages: []Message{}}
	var created time.Time
	err := s.pool.QueryRow(ctx, "SELECT scope, created_at, last_used_at FROM sms_tokens WHERE user_id = $1", user).Scan(&st.Scope, &created, &st.LastUsedAt)
	switch {
	case err == nil:
		st.Enabled, st.CreatedAt = true, &created
	case !errors.Is(err, pgx.ErrNoRows):
		return st, err
	}
	rows, err := s.pool.Query(ctx, `SELECT received_at, status, reason, summary, transaction_id FROM sms_messages
		WHERE user_id = $1 ORDER BY received_at DESC LIMIT $2`, user, recentMessages)
	if err != nil {
		return st, err
	}
	defer rows.Close()
	for rows.Next() {
		var m Message
		if err := rows.Scan(&m.ReceivedAt, &m.Status, &m.Reason, &m.Summary, &m.TransactionID); err != nil {
			return st, err
		}
		st.Messages = append(st.Messages, m)
	}
	return st, rows.Err()
}

func (s *Service) status(c *gin.Context) {
	st, err := s.loadStatus(c.Request.Context(), auth.MustUser(c).ID)
	if err != nil {
		httpapi.Fail(c, err)
		return
	}
	c.Header("Cache-Control", "no-store")
	httpapi.OK(c, st)
}

func decodeJSON(c *gin.Context, dst any, limit int64) bool {
	body, err := io.ReadAll(http.MaxBytesReader(c.Writer, c.Request.Body, limit))
	if err != nil {
		httpapi.Fail(c, httpapi.Validation(map[string]string{"body": "too large"}))
		return false
	}
	if len(strings.TrimSpace(string(body))) == 0 {
		return true
	}
	dec := json.NewDecoder(strings.NewReader(string(body)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		httpapi.Fail(c, httpapi.Validation(map[string]string{"body": "invalid JSON"}))
		return false
	}
	return true
}

func validScope(v string) bool { return v == "household" || v == "personal" }

// createKey makes a new key (replacing an old one, which stops working).
func (s *Service) createKey(c *gin.Context) {
	var in struct {
		Scope string `json:"scope"`
	}
	if !decodeJSON(c, &in, 1<<10) {
		return
	}
	if in.Scope == "" {
		in.Scope = "household"
	}
	if !validScope(in.Scope) {
		httpapi.Fail(c, httpapi.Validation(map[string]string{"scope": "must be household or personal"}))
		return
	}
	raw := make([]byte, 24)
	if _, err := rand.Read(raw); err != nil {
		httpapi.Fail(c, err)
		return
	}
	key := keyPrefix + base64.RawURLEncoding.EncodeToString(raw)
	ctx := c.Request.Context()
	user := auth.MustUser(c).ID
	_, err := s.pool.Exec(ctx, `INSERT INTO sms_tokens (user_id, token_hash, scope) VALUES ($1, $2, $3)
		ON CONFLICT (user_id) DO UPDATE SET token_hash = EXCLUDED.token_hash, scope = EXCLUDED.scope, created_at = now(), last_used_at = NULL`,
		user, hashKey(key), in.Scope)
	if err != nil {
		httpapi.Fail(c, err)
		return
	}
	st, err := s.loadStatus(ctx, user)
	if err != nil {
		httpapi.Fail(c, err)
		return
	}
	st.Key = key
	c.Header("Cache-Control", "no-store")
	httpapi.Created(c, st)
}

func (s *Service) deleteKey(c *gin.Context) {
	if _, err := s.pool.Exec(c.Request.Context(), "DELETE FROM sms_tokens WHERE user_id = $1", auth.MustUser(c).ID); err != nil {
		httpapi.Fail(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

func (s *Service) putSettings(c *gin.Context) {
	var in struct {
		Scope string `json:"scope"`
	}
	if !decodeJSON(c, &in, 1<<10) {
		return
	}
	if !validScope(in.Scope) {
		httpapi.Fail(c, httpapi.Validation(map[string]string{"scope": "must be household or personal"}))
		return
	}
	ctx := c.Request.Context()
	user := auth.MustUser(c).ID
	tag, err := s.pool.Exec(ctx, "UPDATE sms_tokens SET scope = $2 WHERE user_id = $1", user, in.Scope)
	if err != nil {
		httpapi.Fail(c, err)
		return
	}
	if tag.RowsAffected() == 0 {
		httpapi.Fail(c, httpapi.NewError(http.StatusConflict, httpapi.CodeConflict, "create an import key first"))
		return
	}
	s.status(c)
}

// ── preview (dry run) ──────────────────────────────────────────────────────

// Preview is what a message would become.
type Preview struct {
	OK          bool   `json:"ok"`
	Reason      string `json:"reason,omitempty"`
	Kind        string `json:"kind,omitempty"`
	AmountMinor int64  `json:"amount_minor,omitempty"`
	Currency    string `json:"currency,omitempty"`
	Merchant    string `json:"merchant,omitempty"`
	Category    string `json:"category,omitempty"`
	// CategoryGuessed: nothing is known about this merchant, so the most used
	// category was picked. Changing it once teaches the next import.
	CategoryGuessed bool       `json:"category_guessed,omitempty"`
	OccurredAt      *time.Time `json:"occurred_at"`
}

func (s *Service) preview(c *gin.Context) {
	var in struct {
		Text string `json:"text"`
	}
	if !decodeJSON(c, &in, MaxBody) {
		return
	}
	ctx := c.Request.Context()
	user := auth.MustUser(c).ID
	now := s.clock.Now().In(s.loc)
	p, reason, ok := Parse(in.Text, s.loc, now)
	out := Preview{OK: ok, Reason: reason}
	if ok {
		cat, guessed, err := s.categoryFor(ctx, user, p)
		if err != nil {
			httpapi.Fail(c, err)
			return
		}
		at := now
		if p.OccurredAt != nil {
			at = *p.OccurredAt
		}
		out.Kind, out.AmountMinor, out.Currency, out.Merchant, out.OccurredAt = p.Kind, p.AmountMinor, string(p.Currency), p.Merchant, &at
		if p.Kind == "expense" {
			out.Category, out.CategoryGuessed = cat, guessed
		}
	}
	httpapi.OK(c, out)
}

// categoryFor: the category last used for the same merchant, else the
// merchant's known type, else the most used category of the last 90 days,
// else the first category. guessed is true for the last two (an expense
// needs a category, but nothing about this merchant is known).
func (s *Service) categoryFor(ctx context.Context, user uuid.UUID, p Parsed) (slug string, guessed bool, err error) {
	if p.Merchant != "" {
		err = s.pool.QueryRow(ctx, `SELECT c.slug FROM transactions t JOIN categories c ON c.id = t.category_id
			WHERE lower(t.merchant) = lower($2) AND t.kind = 'expense' AND t.deleted_at IS NULL
			  AND (t.scope = 'household' OR t.user_id = $1)
			ORDER BY t.updated_at DESC LIMIT 1`, user, p.Merchant).Scan(&slug)
		if err == nil {
			return slug, false, nil
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return "", false, err
		}
	}
	if p.Category != "" {
		return p.Category, false, nil
	}
	err = s.pool.QueryRow(ctx, `SELECT c.slug FROM transactions t JOIN categories c ON c.id = t.category_id
		WHERE t.kind = 'expense' AND t.deleted_at IS NULL AND t.occurred_at > now() - interval '90 days'
		  AND (t.scope = 'household' OR t.user_id = $1)
		GROUP BY c.slug ORDER BY count(*) DESC LIMIT 1`, user).Scan(&slug)
	if err == nil {
		return slug, true, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return "", false, err
	}
	cats, err := s.ledger.ListCategories(ctx)
	if err != nil || len(cats) == 0 {
		return "", false, err
	}
	return cats[0].Slug, true, nil
}

// ── import (from the phone) ────────────────────────────────────────────────

// ImportResult answers the phone.
type ImportResult struct {
	Status        string     `json:"status"` // imported | ignored | test | duplicate
	Reason        string     `json:"reason,omitempty"`
	Summary       string     `json:"summary,omitempty"`
	TransactionID *uuid.UUID `json:"transaction_id,omitempty"`
}

func bearer(c *gin.Context) string {
	if h := c.GetHeader("Authorization"); len(h) > 7 && strings.EqualFold(h[:7], "bearer ") {
		return strings.TrimSpace(h[7:])
	}
	return strings.TrimSpace(c.GetHeader("X-Qisa-Key"))
}

// readText accepts {"text": "..."} (extra fields ignored: phones send their
// own) or the raw SMS as the body.
func readText(c *gin.Context) (string, bool) {
	body, err := io.ReadAll(http.MaxBytesReader(c.Writer, c.Request.Body, MaxBody))
	if err != nil {
		return "", false
	}
	t := strings.TrimSpace(string(body))
	if strings.HasPrefix(t, "{") {
		var in struct {
			Text    string `json:"text"`
			Message string `json:"message"`
			Body    string `json:"body"`
		}
		if json.Unmarshal(body, &in) != nil {
			return "", false
		}
		for _, v := range []string{in.Text, in.Message, in.Body} {
			if strings.TrimSpace(v) != "" {
				return v, true
			}
		}
		return "", true
	}
	return t, true
}

func (s *Service) importSMS(c *gin.Context) {
	ctx := c.Request.Context()
	key := bearer(c)
	if !strings.HasPrefix(key, keyPrefix) || len(key) > 100 {
		httpapi.Fail(c, httpapi.NewError(http.StatusUnauthorized, httpapi.CodeUnauthorized, "missing or invalid import key"))
		return
	}
	var user uuid.UUID
	var scope string
	err := s.pool.QueryRow(ctx, `UPDATE sms_tokens SET last_used_at = now() WHERE token_hash = $1 RETURNING user_id, scope`, hashKey(key)).Scan(&user, &scope)
	if errors.Is(err, pgx.ErrNoRows) {
		httpapi.Fail(c, httpapi.NewError(http.StatusUnauthorized, httpapi.CodeUnauthorized, "missing or invalid import key"))
		return
	}
	if err != nil {
		httpapi.Fail(c, err)
		return
	}
	text, ok := readText(c)
	if !ok {
		httpapi.Fail(c, httpapi.Validation(map[string]string{"text": "expected the SMS text (JSON {\"text\"} or plain text, at most 16 KiB)"}))
		return
	}
	var recent int
	if err := s.pool.QueryRow(ctx, "SELECT count(*) FROM sms_messages WHERE user_id = $1 AND received_at > now() - interval '1 hour'", user).Scan(&recent); err != nil {
		httpapi.Fail(c, err)
		return
	}
	if recent >= MaxPerHour {
		httpapi.Fail(c, httpapi.NewError(http.StatusTooManyRequests, "rate_limited", "too many messages; try again later"))
		return
	}
	res, err := s.Import(ctx, user, scope, text)
	if err != nil {
		s.log.Warn("sms import failed", "user", user, "err", err) // never the text
		httpapi.Fail(c, err)
		return
	}
	httpapi.OK(c, res)
}

// Import records one message and, when it is a payment, adds the entry.
func (s *Service) Import(ctx context.Context, user uuid.UUID, scope, text string) (ImportResult, error) {
	now := s.clock.Now().In(s.loc)
	h := bodyHash(user, text)
	p, reason, ok := Parse(text, s.loc, now)
	if !ok {
		status := "ignored"
		if reason == ReasonTest {
			status = "test"
		}
		// A test is recorded every time (so the setup screen sees it); other
		// non-payments only once.
		if status == "test" {
			h = bodyHash(user, text+"\x00"+now.Format(time.RFC3339Nano))
		}
		tag, err := s.pool.Exec(ctx, `INSERT INTO sms_messages (user_id, body_hash, status, reason) VALUES ($1, $2, $3, $4)
			ON CONFLICT (user_id, body_hash) DO NOTHING`, user, h, status, reason)
		if err != nil {
			return ImportResult{}, err
		}
		if tag.RowsAffected() == 0 {
			return ImportResult{Status: "duplicate"}, nil
		}
		return ImportResult{Status: status, Reason: reason}, nil
	}

	summary := money.Format(money.Minor(p.AmountMinor), p.Currency, "en")
	if p.Merchant != "" {
		summary += " · " + p.Merchant
	}
	if p.Kind == "income" {
		summary = "+" + summary
	}
	// Claim the message (a failed earlier attempt may be retried).
	var msgID uuid.UUID
	err := s.pool.QueryRow(ctx, `INSERT INTO sms_messages (user_id, body_hash, status, summary) VALUES ($1, $2, 'failed', $3)
		ON CONFLICT (user_id, body_hash) DO UPDATE SET received_at = now() WHERE sms_messages.status = 'failed'
		RETURNING id`, user, h, summary).Scan(&msgID)
	if errors.Is(err, pgx.ErrNoRows) {
		return ImportResult{Status: "duplicate", Summary: summary}, nil
	}
	if err != nil {
		return ImportResult{}, err
	}
	at := now
	if p.OccurredAt != nil {
		at = *p.OccurredAt
	}
	in := ledger.TransactionInput{
		Kind: p.Kind, AmountMinor: money.Minor(p.AmountMinor), Currency: p.Currency, Merchant: p.Merchant,
		OccurredAt: at, Scope: scope, Source: ledger.SourceSMS,
	}
	if p.Kind == "expense" {
		cat, _, err := s.categoryFor(ctx, user, p)
		if err != nil {
			return ImportResult{}, err
		}
		in.CategorySlug = cat
	}
	tx, err := s.ledger.CreateTransaction(ctx, ledger.UserActor(user), in)
	if err != nil {
		_, _ = s.pool.Exec(ctx, "UPDATE sms_messages SET reason = 'save_failed' WHERE id = $1", msgID)
		return ImportResult{}, err
	}
	if _, err := s.pool.Exec(ctx, "UPDATE sms_messages SET status = 'imported', reason = '', transaction_id = $2 WHERE id = $1", msgID, tx.ID); err != nil {
		return ImportResult{}, err
	}
	id := tx.ID
	return ImportResult{Status: "imported", Summary: summary, TransactionID: &id}, nil
}
