package calendar

import (
	"context"
	"time"

	"github.com/google/uuid"
	"golang.org/x/oauth2"
	gcal "google.golang.org/api/calendar/v3"
	"google.golang.org/api/option"
)

// PrimaryCalendar is the calendarId used for every Google call.
const PrimaryCalendar = "primary"

// ListParams are the Events.list parameters the service uses. Zero values are
// not sent. SyncToken must not be combined with TimeMin/TimeMax/OrderBy/
// PrivateProperty (Google answers 400; the fake does too).
type ListParams struct {
	TimeMin         time.Time
	TimeMax         time.Time
	SingleEvents    bool
	OrderBy         string // "startTime" (requires SingleEvents) | ""
	ShowDeleted     bool
	SyncToken       string
	PageToken       string
	MaxResults      int64
	PrivateProperty string // "transactionId=<uuid>"
}

// Backend is the slice of Google Calendar v3 the service needs, bound to one
// user's primary calendar. Errors are *googleapi.Error for HTTP failures (the
// fake returns the same type), anything else for transport problems.
type Backend interface {
	List(ctx context.Context, p ListParams) (*gcal.Events, error)
	Get(ctx context.Context, eventID string) (*gcal.Event, error)
	Insert(ctx context.Context, ev *gcal.Event) (*gcal.Event, error)
	// Patch applies patch semantics. ifMatch (an etag) makes it conditional:
	// a mismatch fails with 412.
	Patch(ctx context.Context, eventID string, ev *gcal.Event, ifMatch string) (*gcal.Event, error)
	Delete(ctx context.Context, eventID string) error
	Watch(ctx context.Context, ch *gcal.Channel) (*gcal.Channel, error)
	Stop(ctx context.Context, channelID, resourceID string) error
}

// Connector builds a Backend for a user from their (refreshing) token source.
type Connector interface {
	Connect(ctx context.Context, userID uuid.UUID, ts oauth2.TokenSource) (Backend, error)
}

// GoogleConnector talks to the real Calendar API. Extra client options are
// for tests (option.WithEndpoint pointing at a loopback server).
type GoogleConnector struct {
	Options []option.ClientOption
}

// Connect implements Connector.
func (g GoogleConnector) Connect(ctx context.Context, _ uuid.UUID, ts oauth2.TokenSource) (Backend, error) {
	opts := append([]option.ClientOption{option.WithTokenSource(ts)}, g.Options...)
	svc, err := gcal.NewService(context.WithoutCancel(ctx), opts...)
	if err != nil {
		return nil, err
	}
	return &googleBackend{svc: svc, cal: PrimaryCalendar}, nil
}

type googleBackend struct {
	svc *gcal.Service
	cal string
}

func (g *googleBackend) List(ctx context.Context, p ListParams) (*gcal.Events, error) {
	call := g.svc.Events.List(g.cal).Context(ctx)
	if !p.TimeMin.IsZero() {
		call = call.TimeMin(p.TimeMin.Format(time.RFC3339))
	}
	if !p.TimeMax.IsZero() {
		call = call.TimeMax(p.TimeMax.Format(time.RFC3339))
	}
	if p.SingleEvents {
		call = call.SingleEvents(true)
	}
	if p.OrderBy != "" {
		call = call.OrderBy(p.OrderBy)
	}
	if p.ShowDeleted {
		call = call.ShowDeleted(true)
	}
	if p.SyncToken != "" {
		call = call.SyncToken(p.SyncToken)
	}
	if p.PageToken != "" {
		call = call.PageToken(p.PageToken)
	}
	if p.MaxResults > 0 {
		call = call.MaxResults(p.MaxResults)
	}
	if p.PrivateProperty != "" {
		call = call.PrivateExtendedProperty(p.PrivateProperty)
	}
	return call.Do()
}

func (g *googleBackend) Get(ctx context.Context, id string) (*gcal.Event, error) {
	return g.svc.Events.Get(g.cal, id).Context(ctx).Do()
}

func (g *googleBackend) Insert(ctx context.Context, ev *gcal.Event) (*gcal.Event, error) {
	return g.svc.Events.Insert(g.cal, ev).Context(ctx).Do()
}

func (g *googleBackend) Patch(ctx context.Context, id string, ev *gcal.Event, ifMatch string) (*gcal.Event, error) {
	call := g.svc.Events.Patch(g.cal, id, ev).Context(ctx)
	if ifMatch != "" {
		call.Header().Set("If-Match", ifMatch)
	}
	return call.Do()
}

func (g *googleBackend) Delete(ctx context.Context, id string) error {
	return g.svc.Events.Delete(g.cal, id).Context(ctx).Do()
}

func (g *googleBackend) Watch(ctx context.Context, ch *gcal.Channel) (*gcal.Channel, error) {
	return g.svc.Events.Watch(g.cal, ch).Context(ctx).Do()
}

func (g *googleBackend) Stop(ctx context.Context, channelID, resourceID string) error {
	return g.svc.Channels.Stop(&gcal.Channel{Id: channelID, ResourceId: resourceID}).Context(ctx).Do()
}
