// Package members is the admin-managed household whitelist (PLAN.md §1, §5):
// GET /api/members (any member), POST/PATCH/DELETE /api/members (admin).
//
// Membership model: a MEMBER may sign in only while their email is on
// member_whitelist (the row is kept after they join; googleauth re-checks it
// on every sign-in). Removing a member therefore always revokes access at
// once — whitelist row, sessions and Google token are deleted — and the user
// row itself is deleted only when nothing references it. If ledger rows
// (transactions, income rules, goal contributions…) point at the user, the row
// is kept so household history stays intact; the user simply cannot sign in
// and no longer appears in the list until re-invited.
//
// Roles: ADMINs sign in without a whitelist row; a MEMBER needs one. The
// household always keeps at least one ADMIN: role changes and removals lock
// every ADMIN row (SELECT … FOR UPDATE) before counting, so two admins
// demoting or removing each other at once cannot leave zero.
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

// Register mounts the routes: the list is readable by every member (Family
// page), changes are admin-only.
func (s *Service) Register(r *httpapi.Routes) {
	r.Member.GET("/members", s.list)
	r.Admin.POST("/members", s.add)
	r.Admin.PATCH("/members/:email", s.setRole)
	r.Admin.DELETE("/members/:email", s.remove)
	r.Admin.GET("/join-requests", s.listRequests)
	r.Admin.PUT("/join-requests/settings", s.putRequestSettings)
	r.Admin.POST("/join-requests/:email/approve", s.approveRequest)
	r.Admin.DELETE("/join-requests/:email", s.declineRequest)
}

// lastAdminMsg is the 409 message when a change would leave no ADMIN.
const lastAdminMsg = "the household needs at least one admin"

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
	You       bool       `json:"you,omitempty"`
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
	me := auth.MustUser(c).ID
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
		m.You = u.ID == me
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
		var err error
		out, err = invite(ctx, tx, p.ID, email, "member.invite")
		return err
	})
	if err != nil {
		httpapi.Fail(c, err)
		return
	}
	httpapi.Created(c, out)
}

// invite puts email on the whitelist inside tx and audits it under action.
func invite(ctx context.Context, tx pgx.Tx, inviter uuid.UUID, email, action string) (Member, error) {
	var out Member
	q := dbq.New(tx)
	onList, err := q.IsWhitelisted(ctx, email)
	if err != nil {
		return out, err
	}
	u, err := q.GetUserByEmail(ctx, email)
	hasUser := err == nil
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return out, err
	}
	switch {
	case hasUser && (u.Role == auth.RoleAdmin || onList):
		return out, httpapi.NewError(http.StatusConflict, httpapi.CodeConflict, "this email already belongs to a household member")
	case onList:
		return out, httpapi.NewError(http.StatusConflict, httpapi.CodeConflict, "this email is already invited")
	}
	w, err := q.AddWhitelist(ctx, dbq.AddWhitelistParams{Email: email, InvitedBy: &inviter})
	if err != nil {
		return out, err
	}
	at := w.CreatedAt
	if hasUser { // previously removed member whose row was kept: access restored
		out = fromUser(u)
	} else {
		out = Member{Email: w.Email, Status: StatusInvited}
	}
	out.InvitedAt = &at
	after, _ := json.Marshal(map[string]any{"email": email, "restored_user": hasUser})
	return out, q.InsertAudit(ctx, dbq.InsertAuditParams{
		UserID: &inviter, Actor: "user", Action: action, Entity: "member", EntityID: email, After: after,
	})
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
		admins, err := lockAdmins(ctx, tx, p.ID)
		if err != nil {
			return err
		}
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
		isAdmin := hasUser && u.Role == auth.RoleAdmin
		if !onList && !isAdmin {
			return httpapi.ErrNotFound // not invited, not an active member
		}
		audit := map[string]any{"email": email, "user_deleted": false}
		if isAdmin {
			if len(admins) <= 1 { // only reachable through a concurrent change
				return httpapi.NewError(http.StatusConflict, httpapi.CodeConflict, lastAdminMsg)
			}
			// DeleteUser never deletes an ADMIN row: demote first, then remove
			// like any member (a kept row stays a MEMBER without whitelist row,
			// so it cannot sign in).
			if err := setUserRole(ctx, tx, u.ID, auth.RoleMember); err != nil {
				return err
			}
			audit["role"] = auth.RoleAdmin
		}
		if onList {
			if err := q.RemoveWhitelist(ctx, email); err != nil {
				return err
			}
		}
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

type roleReq struct {
	Role *string `json:"role"`
}

// setRole is PATCH /api/members/:email {"role": "ADMIN"|"MEMBER"}.
//
// Only active members (a user row that is ADMIN or on the whitelist) can
// change role. A demoted user gets a whitelist row so they can still sign in;
// a promoted user keeps theirs (ADMINs do not need it). The role is loaded
// from users on every request, so the change is live at once; the target's
// other sessions are still ended (not the caller's own when self-demoting).
func (s *Service) setRole(c *gin.Context) {
	email, ok := normalizeEmail(c.Param("email"))
	if !ok {
		httpapi.Fail(c, httpapi.Validation(map[string]string{"email": "must be a valid email address"}))
		return
	}
	var in roleReq
	dec := json.NewDecoder(http.MaxBytesReader(c.Writer, c.Request.Body, 4<<10))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&in); err != nil || dec.More() {
		httpapi.Fail(c, httpapi.Validation(map[string]string{"body": "expected {\"role\": \"ADMIN\"|\"MEMBER\"}"}))
		return
	}
	if in.Role == nil || (*in.Role != auth.RoleAdmin && *in.Role != auth.RoleMember) {
		httpapi.Fail(c, httpapi.Validation(map[string]string{"role": "must be ADMIN or MEMBER"}))
		return
	}
	role := *in.Role
	ctx := c.Request.Context()
	p := auth.MustUser(c)
	var out Member
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		admins, err := lockAdmins(ctx, tx, p.ID)
		if err != nil {
			return err
		}
		q := dbq.New(tx)
		onList, err := q.IsWhitelisted(ctx, email)
		if err != nil {
			return err
		}
		u, err := q.GetUserByEmail(ctx, email)
		switch {
		case errors.Is(err, pgx.ErrNoRows) && onList:
			return httpapi.NewError(http.StatusConflict, httpapi.CodeConflict,
				"only active members can change role: this person is invited but has not signed in yet")
		case errors.Is(err, pgx.ErrNoRows):
			return httpapi.ErrNotFound
		case err != nil:
			return err
		case u.Role != auth.RoleAdmin && !onList:
			return httpapi.ErrNotFound // removed member kept only for history
		}
		before := u.Role
		if role != before {
			if role == auth.RoleMember {
				if len(admins) <= 1 {
					return httpapi.NewError(http.StatusConflict, httpapi.CodeConflict, lastAdminMsg)
				}
				if !onList {
					inviter := p.ID
					if _, err := q.AddWhitelist(ctx, dbq.AddWhitelistParams{Email: u.Email, InvitedBy: &inviter}); err != nil {
						return err
					}
				}
			}
			if err := setUserRole(ctx, tx, u.ID, role); err != nil {
				return err
			}
			if u.ID != p.ID {
				if err := q.DeleteUserSessions(ctx, u.ID); err != nil {
					return err
				}
			}
			b, _ := json.Marshal(map[string]string{"email": u.Email, "role": before})
			a, _ := json.Marshal(map[string]string{"email": u.Email, "role": role})
			actor := p.ID
			if err := q.InsertAudit(ctx, dbq.InsertAuditParams{
				UserID: &actor, Actor: "user", Action: "member.role", Entity: "member", EntityID: u.Email, Before: b, After: a,
			}); err != nil {
				return err
			}
			u.Role = role
		}
		out = fromUser(u)
		out.You = u.ID == p.ID
		wl, err := q.ListWhitelist(ctx)
		if err != nil {
			return err
		}
		for _, w := range wl {
			if w.Email == u.Email {
				at := w.CreatedAt
				out.InvitedAt = &at
			}
		}
		return nil
	})
	if err != nil {
		httpapi.Fail(c, err)
		return
	}
	httpapi.OK(c, out)
}

// lockAdmins locks every ADMIN row for the rest of the transaction and
// returns their ids. A concurrent role change or removal waits here, and rows
// demoted meanwhile drop out of the result. If the caller is no longer an
// ADMIN (demoted by another admin a moment ago) the change is refused.
func lockAdmins(ctx context.Context, tx pgx.Tx, caller uuid.UUID) ([]uuid.UUID, error) {
	rows, err := tx.Query(ctx, "SELECT id FROM users WHERE role = 'ADMIN' ORDER BY id FOR UPDATE")
	if err != nil {
		return nil, err
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
	if err != nil {
		return nil, err
	}
	for _, id := range ids {
		if id == caller {
			return ids, nil
		}
	}
	return nil, httpapi.NewError(http.StatusForbidden, httpapi.CodeForbidden, "admin role required")
}

func setUserRole(ctx context.Context, tx pgx.Tx, id uuid.UUID, role string) error {
	_, err := tx.Exec(ctx, "UPDATE users SET role = $2 WHERE id = $1", id, role)
	return err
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
