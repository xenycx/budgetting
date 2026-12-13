// Package members is the admin-managed household whitelist (PLAN.md §1, §5):
// GET/POST/DELETE /api/members.
//
// Membership model: a MEMBER may sign in only while their email is on
// member_whitelist (the row is kept after they join; googleauth re-checks it
// on every sign-in). Removing a member therefore always revokes access at
// once — whitelist row, sessions and Google token are deleted — and the user
// row itself is deleted only when nothing references it. If ledger rows
// (transactions, income rules, goal contributions…) point at the user, the row
// is kept so household history stays intact; the user simply cannot sign in
// and no longer appears in the list until re-invited.
package members

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/mail"
	"sort"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"budgetting/internal/auth"
	"budgetting/internal/db/dbq"
	"budgetting/internal/httpapi"
)

// Status values of a list item.
const (
	StatusActive  = "active"
	StatusInvited = "invited"
)

// Service is the members module. It implements httpapi.Module.
type Service struct {
	pool *pgxpool.Pool
	log  *slog.Logger
}

// New builds the service. log may be nil.
func New(pool *pgxpool.Pool, log *slog.Logger) *Service {
	if log == nil {
		log = slog.Default()
	}
	return &Service{pool: pool, log: log}
}

// Register mounts the admin-only routes.
func (s *Service) Register(r *httpapi.Routes) {
	r.Admin.GET("/members", s.list)
	r.Admin.POST("/members", s.add)
	r.Admin.DELETE("/members/:email", s.remove)
}

// Member is one list item.
type Member struct {
	Email     string     `json:"email"`
	Status    string     `json:"status"`
	Role      string     `json:"role,omitempty"`
	Name      string     `json:"name,omitempty"`
	AvatarURL string     `json:"avatar_url,omitempty"`
	UserID    *uuid.UUID `json:"user_id,omitempty"`
	InvitedAt *time.Time `json:"invited_at,omitempty"`
	JoinedAt  *time.Time `json:"joined_at,omitempty"`
}

func fromUser(u dbq.User) Member {
	id, joined := u.ID, u.CreatedAt
	return Member{Email: u.Email, Status: StatusActive, Role: u.Role, Name: u.Name, AvatarURL: u.AvatarUrl, UserID: &id, JoinedAt: &joined}
}

// normalizeEmail lower-cases and validates a bare address (no display name).
func normalizeEmail(raw string) (string, bool) {
	e := strings.ToLower(strings.TrimSpace(raw))
	if e == "" || len(e) > 254 || strings.Count(e, "@") != 1 {
		return e, false
	}
	a, err := mail.ParseAddress(e)
	if err != nil || a.Address != e || a.Name != "" {
		return e, false
	}
	domain := e[strings.Index(e, "@")+1:]
	return e, strings.Contains(domain, ".") && !strings.HasPrefix(domain, ".") && !strings.HasSuffix(domain, ".")
}

func (s *Service) list(c *gin.Context) {
	ctx := c.Request.Context()
	q := dbq.New(s.pool)
	users, err := q.ListUsers(ctx)
	if err != nil {
		httpapi.Fail(c, err)
		return
	}
	wl, err := q.ListWhitelist(ctx)
	if err != nil {
		httpapi.Fail(c, err)
		return
	}
	invited := make(map[string]time.Time, len(wl))
	for _, w := range wl {
		invited[w.Email] = w.CreatedAt
	}
	items := make([]Member, 0, len(users)+len(wl))
	for _, u := range users {
		at, onList := invited[u.Email]
		if u.Role != auth.RoleAdmin && !onList {
			continue // removed member kept only for history
		}
		m := fromUser(u)
		if onList {
			m.InvitedAt = &at
		}
		delete(invited, u.Email)
		items = append(items, m)
	}
	for _, w := range wl {
		if _, pending := invited[w.Email]; !pending {
			continue
		}
		at := w.CreatedAt
		items = append(items, Member{Email: w.Email, Status: StatusInvited, InvitedAt: &at})
	}
	sort.SliceStable(items, func(i, j int) bool { return rank(items[i]) < rank(items[j]) })
	httpapi.OK(c, gin.H{"items": items})
}

// rank orders ADMIN first, then active members, then pending invitations.
func rank(m Member) int {
	switch {
	case m.Role == auth.RoleAdmin:
		return 0
	case m.Status == StatusActive:
		return 1
	default:
		return 2
	}
}

type addReq struct {
	Email string `json:"email"`
}

func (s *Service) add(c *gin.Context) {
	var in addReq
	dec := json.NewDecoder(http.MaxBytesReader(c.Writer, c.Request.Body, 4<<10))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&in); err != nil {
		httpapi.Fail(c, httpapi.Validation(map[string]string{"body": "expected {\"email\": \"…\"}"}))
		return
	}
	email, ok := normalizeEmail(in.Email)
	if !ok {
		httpapi.Fail(c, httpapi.Validation(map[string]string{"email": "must be a valid email address"}))
		return
	}
	ctx := c.Request.Context()
	p := auth.MustUser(c)
	var out Member
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := dbq.New(tx)
		onList, err := q.IsWhitelisted(ctx, email)
		if err != nil {
			return err
		}
		u, err := q.GetUserByEmail(ctx, email)
		hasUser := err == nil
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		switch {
		case hasUser && (u.Role == auth.RoleAdmin || onList):
			return httpapi.NewError(http.StatusConflict, httpapi.CodeConflict, "this email already belongs to a household member")
		case onList:
			return httpapi.NewError(http.StatusConflict, httpapi.CodeConflict, "this email is already invited")
		}
		inviter := p.ID
		w, err := q.AddWhitelist(ctx, dbq.AddWhitelistParams{Email: email, InvitedBy: &inviter})
		if err != nil {
			return err
		}
		at := w.CreatedAt
		if hasUser { // previously removed member whose row was kept: access restored
			out = fromUser(u)
		} else {
			out = Member{Email: w.Email, Status: StatusInvited}
		}
		out.InvitedAt = &at
		after, _ := json.Marshal(map[string]any{"email": email, "restored_user": hasUser})
		return q.InsertAudit(ctx, dbq.InsertAuditParams{
			UserID: &inviter, Actor: "user", Action: "member.invite", Entity: "member", EntityID: email, After: after,
		})
	})
	if err != nil {
		httpapi.Fail(c, err)
		return
	}
	httpapi.Created(c, out)
}

func (s *Service) remove(c *gin.Context) {
	email, ok := normalizeEmail(c.Param("email"))
	if !ok {
		httpapi.Fail(c, httpapi.Validation(map[string]string{"email": "must be a valid email address"}))
		return
	}
	p := auth.MustUser(c)
	if email == strings.ToLower(p.Email) {
		httpapi.Fail(c, httpapi.NewError(http.StatusForbidden, httpapi.CodeForbidden, "you cannot remove yourself"))
		return
	}
	ctx := c.Request.Context()
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := dbq.New(tx)
		onList, err := q.IsWhitelisted(ctx, email)
		if err != nil {
			return err
		}
		u, err := q.GetUserByEmail(ctx, email)
		hasUser := err == nil
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		if hasUser && u.Role == auth.RoleAdmin {
			return httpapi.NewError(http.StatusForbidden, httpapi.CodeForbidden, "the admin cannot be removed")
		}
		if !onList {
			return httpapi.ErrNotFound // not invited, not an active member
		}
		if err := q.RemoveWhitelist(ctx, email); err != nil {
			return err
		}
		audit := map[string]any{"email": email, "user_deleted": false}
		if hasUser {
			if err := q.DeleteUserSessions(ctx, u.ID); err != nil {
				return err
			}
			if err := q.DeleteOAuthToken(ctx, u.ID); err != nil {
				return err
			}
			deleted, err := deleteIfUnreferenced(ctx, tx, u.ID)
			if err != nil {
				return err
			}
			audit["user_id"], audit["user_deleted"] = u.ID.String(), deleted
		}
		after, _ := json.Marshal(audit)
		actor := p.ID
		return q.InsertAudit(ctx, dbq.InsertAuditParams{
			UserID: &actor, Actor: "user", Action: "member.remove", Entity: "member", EntityID: email, After: after,
		})
	})
	if err != nil {
		httpapi.Fail(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

// deleteIfUnreferenced deletes the MEMBER row inside a savepoint; a foreign-key
// violation (ledger rows still point at the user) keeps the row.
func deleteIfUnreferenced(ctx context.Context, tx pgx.Tx, id uuid.UUID) (bool, error) {
	sp, err := tx.Begin(ctx)
	if err != nil {
		return false, err
	}
	if err := dbq.New(sp).DeleteUser(ctx, id); err != nil {
		_ = sp.Rollback(ctx)
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23503" {
			return false, nil
		}
		return false, err
	}
	if err := sp.Commit(ctx); err != nil {
		return false, err
	}
	return true, nil
}
