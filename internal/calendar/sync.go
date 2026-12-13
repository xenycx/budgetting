package calendar

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	gcal "google.golang.org/api/calendar/v3"

	"budgetting/internal/core"
	"budgetting/internal/crypto"
	"budgetting/internal/db/dbq"
)

const (
	syncPast      = 30 * 24 * time.Hour
	syncFuture    = 180 * 24 * time.Hour
	maxSyncPages  = 200
	channelTTL    = "604800" // seconds; Google's maximum for events (7 days)
	renewBefore   = 24 * time.Hour
	asyncSyncTime = 2 * time.Minute
	// WebhookPath is where Google delivers push notifications.
	WebhookPath = "/api/calendar/webhook"
)

// SyncResult reports what one SyncUser run did.
type SyncResult struct {
	Full     bool `json:"full"`
	Upserted int  `json:"upserted"`
	Removed  int  `json:"removed"`
}

func (s *Service) lockUser(uid uuid.UUID) func() {
	m, _ := s.locks.LoadOrStore(uid, &sync.Mutex{})
	mu := m.(*sync.Mutex)
	mu.Lock()
	return mu.Unlock
}

// SyncUser brings calendar_links up to date for the user: incremental with
// the stored sync token; a full sync of now−30d … now+180d (recurring events
// expanded) when there is no token or Google answers 410 Gone. Idempotent;
// one run per user at a time.
func (s *Service) SyncUser(ctx context.Context, userID uuid.UUID) (SyncResult, error) {
	unlock := s.lockUser(userID)
	defer unlock()
	calID, err := s.calendarID(ctx, userID)
	if err != nil {
		return SyncResult{}, err
	}
	b, err := s.connect(ctx, userID)
	if err != nil {
		return SyncResult{}, err
	}
	row, err := s.q.CalEnsureSync(ctx, dbq.CalEnsureSyncParams{UserID: userID, CalendarID: calID})
	if err != nil {
		return SyncResult{}, err
	}
	if row.SyncToken != "" {
		res, err := s.syncIncremental(ctx, b, userID, calID, row.SyncToken)
		if err == nil {
			return res, nil
		}
		if googleCode(err) != http.StatusGone {
			return res, s.mapErr("sync", err)
		}
		s.log.Info("calendar: sync token expired; running a full sync", "user", userID)
	}
	res, err := s.syncFull(ctx, b, userID, calID)
	return res, s.mapErr("sync", err)
}

func (s *Service) syncIncremental(ctx context.Context, b Backend, uid uuid.UUID, calID, token string) (SyncResult, error) {
	res := SyncResult{}
	page, next := "", ""
	for i := 0; ; i++ {
		if i >= maxSyncPages {
			return res, errors.New("calendar: incremental sync exceeded the page limit")
		}
		ev, err := b.List(ctx, ListParams{SyncToken: token, SingleEvents: true, PageToken: page, MaxResults: pageSize})
		if err != nil {
			return res, err
		}
		if err := s.applyPage(ctx, uid, calID, ev.Items, &res, nil); err != nil {
			return res, err
		}
		if page = ev.NextPageToken; page == "" {
			next = ev.NextSyncToken
			break
		}
	}
	now := s.clock.Now()
	return res, s.q.CalSetSyncToken(ctx, dbq.CalSetSyncTokenParams{SyncToken: next, LastSyncedAt: &now, UserID: uid, CalendarID: calID})
}

func (s *Service) syncFull(ctx context.Context, b Backend, uid uuid.UUID, calID string) (SyncResult, error) {
	res := SyncResult{Full: true}
	started, err := s.q.CalDBNow(ctx)
	if err != nil {
		return res, err
	}
	now := s.clock.Now()
	from, to := now.Add(-syncPast), now.Add(syncFuture)
	keep := []string{}
	page, next := "", ""
	for i := 0; ; i++ {
		if i >= maxSyncPages {
			return res, errors.New("calendar: full sync exceeded the page limit")
		}
		ev, err := b.List(ctx, ListParams{TimeMin: from, TimeMax: to, SingleEvents: true, PageToken: page, MaxResults: pageSize})
		if err != nil {
			return res, err
		}
		if err := s.applyPage(ctx, uid, calID, ev.Items, &res, &keep); err != nil {
			return res, err
		}
		if page = ev.NextPageToken; page == "" {
			next = ev.NextSyncToken // when Google sends none, the next run is a full sync again
			if next == "" {
				s.log.Info("calendar: full sync returned no sync token; next sync is full again", "user", uid)
			}
			break
		}
	}
	err = s.inTx(ctx, func(q *dbq.Queries) error {
		n, err := q.CalPruneLinks(ctx, dbq.CalPruneLinksParams{
			UserID: uid, CalendarID: calID, Keep: keep, FromAt: &from, ToAt: &to, IncludeUndated: true, Before: started,
		})
		res.Removed += int(n)
		if err != nil {
			return err
		}
		return q.CalSetSyncToken(ctx, dbq.CalSetSyncTokenParams{SyncToken: next, LastSyncedAt: &now, UserID: uid, CalendarID: calID})
	})
	return res, err
}

// applyPage stores one page: cancelled entries remove their link, others are
// upserted (keeping transaction_id from extendedProperties).
func (s *Service) applyPage(ctx context.Context, uid uuid.UUID, calID string, items []*gcal.Event, res *SyncResult, keep *[]string) error {
	return s.inTx(ctx, func(q *dbq.Queries) error {
		for _, ev := range items {
			if ev == nil || ev.Id == "" {
				continue
			}
			if ev.Status == "cancelled" {
				n, err := q.CalDeleteLink(ctx, dbq.CalDeleteLinkParams{UserID: uid, CalendarID: calID, EventID: ev.Id})
				if err != nil {
					return err
				}
				res.Removed += int(n)
				continue
			}
			if _, err := s.store(ctx, q, uid, calID, ev); err != nil {
				return err
			}
			res.Upserted++
			if keep != nil {
				*keep = append(*keep, ev.Id)
			}
		}
		return nil
	})
}

// ── push channels ────────────────────────────────────────────────────────

// PushAvailable reports whether push channels can be used (Google only
// delivers to HTTPS addresses). Otherwise the 15-minute job polls.
func (s *Service) PushAvailable() bool { return strings.HasPrefix(s.baseURL, "https://") }

// Watch opens a push channel for the user's primary calendar (address
// BaseURL + /api/calendar/webhook, random id and secret token; only the
// token's SHA-256 is stored) and stops the previous channel. Returns
// ErrPushUnavailable unless BaseURL is https.
func (s *Service) Watch(ctx context.Context, userID uuid.UUID) error {
	if !s.PushAvailable() {
		return ErrPushUnavailable
	}
	calID, err := s.calendarID(ctx, userID)
	if err != nil {
		return err
	}
	b, err := s.connect(ctx, userID)
	if err != nil {
		return err
	}
	row, err := s.q.CalEnsureSync(ctx, dbq.CalEnsureSyncParams{UserID: userID, CalendarID: calID})
	if err != nil {
		return err
	}
	token := crypto.RandomToken(32)
	ch, err := b.Watch(ctx, &gcal.Channel{
		Id: uuid.NewString(), Type: "web_hook", Address: s.baseURL + WebhookPath, Token: token,
		Params: map[string]string{"ttl": channelTTL},
	})
	if err != nil {
		return s.mapErr("watch", err)
	}
	var exp *time.Time
	if ch.Expiration > 0 {
		t := time.UnixMilli(ch.Expiration)
		exp = &t
	}
	if err := s.q.CalSetChannel(ctx, dbq.CalSetChannelParams{
		ChannelID: ch.Id, ChannelToken: crypto.HashToken(token), ResourceID: ch.ResourceId, ChannelExpiry: exp,
		UserID: userID, CalendarID: calID,
	}); err != nil {
		_ = b.Stop(ctx, ch.Id, ch.ResourceId)
		return err
	}
	if row.ChannelID != "" {
		if err := b.Stop(ctx, row.ChannelID, row.ResourceID); err != nil && googleCode(err) != http.StatusNotFound {
			s.log.Warn("calendar: stopping old channel failed", "user", userID, "err", describe(err))
		}
	}
	return nil
}

// scheduleSync runs SyncUser for the user after the debounce interval;
// notifications arriving meanwhile are coalesced into that run.
func (s *Service) scheduleSync(uid uuid.UUID) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.bg.Err() != nil {
		return
	}
	if _, ok := s.pending[uid]; ok {
		return
	}
	s.wg.Add(1)
	s.pending[uid] = time.AfterFunc(s.debounce, func() {
		defer s.wg.Done()
		s.mu.Lock()
		delete(s.pending, uid)
		s.mu.Unlock()
		ctx, cancel := context.WithTimeout(s.bg, asyncSyncTime)
		defer cancel()
		res, err := s.SyncUser(ctx, uid)
		if err != nil && !errors.Is(err, ErrNotConnected) {
			s.log.Warn("calendar: push-triggered sync failed", "user", uid, "err", err)
		}
		if s.afterSync != nil {
			s.afterSync(uid, res, err)
		}
	})
}

// ── jobs ─────────────────────────────────────────────────────────────────

// Jobs: fallback incremental sync every 15 minutes, and hourly channel upkeep
// (new channels for connected users without one, renewal of channels
// expiring within 24h) when push is available. Both are idempotent.
func (s *Service) Jobs() []core.Job {
	return []core.Job{
		{Name: "calendar.sync", Spec: "*/15 * * * *", Run: s.SyncAll},
		{Name: "calendar.channels", Spec: "5 * * * *", Run: s.RenewChannels},
	}
}

// SyncAll runs SyncUser for every user with a stored Google token. A failing
// user does not stop the others; not-connected users are skipped.
func (s *Service) SyncAll(ctx context.Context) error {
	users, err := s.q.CalConnectedUsers(ctx)
	if err != nil {
		return err
	}
	var errs []error
	for _, uid := range users {
		if _, err := s.SyncUser(ctx, uid); err != nil && !errors.Is(err, ErrNotConnected) {
			s.log.Warn("calendar: scheduled sync failed", "user", uid, "err", err)
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// RenewChannels opens a channel for connected users without a live one and
// renews channels expiring within 24h. No-op without an https BaseURL.
func (s *Service) RenewChannels(ctx context.Context) error {
	if !s.PushAvailable() {
		return nil
	}
	users, err := s.q.CalConnectedUsers(ctx)
	if err != nil {
		return err
	}
	threshold := s.clock.Now().Add(renewBefore)
	var errs []error
	for _, uid := range users {
		calID, err := s.calendarID(ctx, uid)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		row, err := s.q.CalGetSync(ctx, dbq.CalGetSyncParams{UserID: uid, CalendarID: calID})
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			errs = append(errs, err)
			continue
		}
		if row.ChannelID != "" && row.ChannelExpiry != nil && row.ChannelExpiry.After(threshold) {
			continue
		}
		if err := s.Watch(ctx, uid); err != nil && !errors.Is(err, ErrNotConnected) {
			s.log.Warn("calendar: channel renewal failed", "user", uid, "err", err)
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// ── status ───────────────────────────────────────────────────────────────

// Status is GET /api/calendar/status.
type Status struct {
	Connected     bool       `json:"connected"`
	Watching      bool       `json:"watching"`
	PushAvailable bool       `json:"push_available"`
	LastSyncedAt  *time.Time `json:"last_synced_at"`
	Fake          bool       `json:"fake"`
}

// Status reports the user's calendar connection without calling Google.
func (s *Service) Status(ctx context.Context, userID uuid.UUID) (Status, error) {
	st := Status{PushAvailable: s.PushAvailable(), Fake: s.fake != nil}
	if _, err := s.tokens.TokenSource(ctx, userID); err == nil {
		st.Connected = true
	}
	calID, err := s.calendarID(ctx, userID)
	if err != nil {
		return st, err
	}
	row, err := s.q.CalGetSync(ctx, dbq.CalGetSyncParams{UserID: userID, CalendarID: calID})
	if errors.Is(err, pgx.ErrNoRows) {
		return st, nil
	}
	if err != nil {
		return st, err
	}
	if row.LastSyncedAt != nil {
		t := row.LastSyncedAt.In(s.loc)
		st.LastSyncedAt = &t
	}
	st.Watching = row.ChannelID != "" && row.ChannelExpiry != nil && row.ChannelExpiry.After(s.clock.Now())
	return st, nil
}
