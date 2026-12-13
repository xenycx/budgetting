package members

// Join requests (migration 000063). Off by default: an uninvited Google
// sign-in is turned away. When an admin allows requests, googleauth keeps such
// a sign-in in join_requests; it grants nothing until an admin approves it
// (which whitelists the email, exactly like an invitation) or declines it.

import (
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5"

	"budgetting/internal/auth"
	"budgetting/internal/db/dbq"
	"budgetting/internal/httpapi"
)

// JoinRequest is one pending request.
type JoinRequest struct {
	Email       string    `json:"email"`
	Name        string    `json:"name"`
	AvatarURL   string    `json:"avatar_url"`
	RequestedAt time.Time `json:"requested_at"`
}

// JoinRequests is GET /api/join-requests.
type JoinRequests struct {
	Allow bool          `json:"allow_join_requests"`
	Items []JoinRequest `json:"items"`
}

func (s *Service) loadRequests(c *gin.Context) (JoinRequests, error) {
	ctx := c.Request.Context()
	out := JoinRequests{Items: []JoinRequest{}}
	err := s.pool.QueryRow(ctx, "SELECT allow_join_requests FROM household_settings LIMIT 1").Scan(&out.Allow)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return out, err
	}
	rows, err := s.pool.Query(ctx, "SELECT email, name, avatar_url, requested_at FROM join_requests ORDER BY requested_at DESC LIMIT 200")
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var r JoinRequest
		if err := rows.Scan(&r.Email, &r.Name, &r.AvatarURL, &r.RequestedAt); err != nil {
			return out, err
		}
		out.Items = append(out.Items, r)
	}
	return out, rows.Err()
}

func (s *Service) listRequests(c *gin.Context) {
	out, err := s.loadRequests(c)
	if err != nil {
		httpapi.Fail(c, err)
		return
	}
	httpapi.OK(c, out)
}

// putRequestSettings is PUT /api/join-requests/settings {"allow_join_requests": bool}.
// Turning requests off also drops the pending ones.
func (s *Service) putRequestSettings(c *gin.Context) {
	var in struct {
		Allow *bool `json:"allow_join_requests"`
	}
	dec := json.NewDecoder(http.MaxBytesReader(c.Writer, c.Request.Body, 1<<10))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&in); err != nil || in.Allow == nil {
		httpapi.Fail(c, httpapi.Validation(map[string]string{"allow_join_requests": "required boolean"}))
		return
	}
	ctx := c.Request.Context()
	p := auth.MustUser(c)
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, "UPDATE household_settings SET allow_join_requests = $1", *in.Allow)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return httpapi.NewError(http.StatusConflict, httpapi.CodeConflict, "the household is not set up yet")
		}
		if !*in.Allow {
			if _, err := tx.Exec(ctx, "DELETE FROM join_requests"); err != nil {
				return err
			}
		}
		after, _ := json.Marshal(map[string]bool{"allow_join_requests": *in.Allow})
		uid := p.ID
		return dbq.New(tx).InsertAudit(ctx, dbq.InsertAuditParams{
			UserID: &uid, Actor: "user", Action: "household.join_requests", Entity: "household", EntityID: "settings", After: after,
		})
	})
	if err != nil {
		httpapi.Fail(c, err)
		return
	}
	s.listRequests(c)
}

// approveRequest is POST /api/join-requests/:email/approve: the email is
// whitelisted (as by an invitation) and the request removed.
func (s *Service) approveRequest(c *gin.Context) {
	email, ok := normalizeEmail(c.Param("email"))
	if !ok {
		httpapi.Fail(c, httpapi.Validation(map[string]string{"email": "must be a valid email address"}))
		return
	}
	ctx := c.Request.Context()
	p := auth.MustUser(c)
	var out Member
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, "DELETE FROM join_requests WHERE email = $1", email)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return httpapi.ErrNotFound
		}
		out, err = invite(ctx, tx, p.ID, email, "member.approve_request")
		return err
	})
	if err != nil {
		httpapi.Fail(c, err)
		return
	}
	httpapi.OK(c, out)
}

// declineRequest is DELETE /api/join-requests/:email.
func (s *Service) declineRequest(c *gin.Context) {
	email, ok := normalizeEmail(c.Param("email"))
	if !ok {
		httpapi.Fail(c, httpapi.Validation(map[string]string{"email": "must be a valid email address"}))
		return
	}
	ctx := c.Request.Context()
	p := auth.MustUser(c)
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, "DELETE FROM join_requests WHERE email = $1", email)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return httpapi.ErrNotFound
		}
		uid := p.ID
		return dbq.New(tx).InsertAudit(ctx, dbq.InsertAuditParams{
			UserID: &uid, Actor: "user", Action: "member.decline_request", Entity: "member", EntityID: email,
		})
	})
	if err != nil {
		httpapi.Fail(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}
