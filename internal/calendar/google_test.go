package calendar

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"golang.org/x/oauth2"
	gcal "google.golang.org/api/calendar/v3"
	"google.golang.org/api/option"
)

type seenReq struct {
	method, path, query, auth, ifMatch string
	body                               map[string]any
}

// TestGoogleBackendWire checks the real client's requests against a loopback
// server: auth header, list parameters, patch body (forced empty strings,
// nulls when switching to all-day, "" to unlink), If-Match, watch/stop, and
// that HTTP errors surface as *googleapi.Error codes the service maps.
func TestGoogleBackendWire(t *testing.T) {
	var mu sync.Mutex
	var seen []seenReq
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var body map[string]any
		_ = json.Unmarshal(raw, &body)
		mu.Lock()
		seen = append(seen, seenReq{r.Method, r.URL.Path, r.URL.RawQuery, r.Header.Get("Authorization"), r.Header.Get("If-Match"), body})
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == "GET" && r.URL.Path == "/calendar/v3/calendars/primary/events":
			_, _ = io.WriteString(w, `{"items":[{"id":"ev1","status":"confirmed","summary":"S","start":{"dateTime":"2026-12-20T19:00:00+04:00"},"end":{"dateTime":"2026-12-20T20:00:00+04:00"},"extendedProperties":{"private":{"transactionId":"x"}}}],"nextSyncToken":"tok2"}`)
		case r.URL.Path == "/calendar/v3/calendars/primary/events/missing":
			w.WriteHeader(http.StatusNotFound)
			_, _ = io.WriteString(w, `{"error":{"code":404,"message":"Not Found","errors":[{"reason":"notFound"}]}}`)
		case r.Method == "PATCH":
			if r.Header.Get("If-Match") != `"etag-1"` {
				w.WriteHeader(http.StatusPreconditionFailed)
				_, _ = io.WriteString(w, `{"error":{"code":412,"message":"Precondition Failed"}}`)
				return
			}
			_, _ = io.WriteString(w, `{"id":"ev1","etag":"\"etag-2\"","status":"confirmed"}`)
		case r.Method == "POST" && strings.HasSuffix(r.URL.Path, "/events/watch"):
			_, _ = io.WriteString(w, `{"kind":"api#channel","id":"ch1","resourceId":"res1","expiration":"1797000000000"}`)
		case r.Method == "POST" && r.URL.Path == "/calendar/v3/channels/stop":
			w.WriteHeader(http.StatusNoContent)
		case r.Method == "DELETE":
			w.WriteHeader(http.StatusNoContent)
		default:
			w.WriteHeader(http.StatusTeapot)
		}
	}))
	defer srv.Close()

	ctx := context.Background()
	ts := oauth2.StaticTokenSource(&oauth2.Token{AccessToken: "test-access", TokenType: "Bearer"})
	b, err := GoogleConnector{Options: []option.ClientOption{option.WithEndpoint(srv.URL + "/calendar/v3/")}}.Connect(ctx, uuid.New(), ts)
	if err != nil {
		t.Fatal(err)
	}
	from := time.Date(2026, 12, 1, 0, 0, 0, 0, tbilisi())
	res, err := b.List(ctx, ListParams{TimeMin: from, TimeMax: from.AddDate(0, 0, 14), SingleEvents: true, OrderBy: "startTime", MaxResults: 250})
	if err != nil || len(res.Items) != 1 || res.NextSyncToken != "tok2" {
		t.Fatalf("list: %+v %v", res, err)
	}
	if _, err := b.List(ctx, ListParams{SyncToken: "tok2", SingleEvents: true, PageToken: "p2"}); err != nil {
		t.Fatal(err)
	}
	_, err = b.Get(ctx, "missing")
	if googleCode(err) != http.StatusNotFound {
		t.Fatalf("get missing: %v", err)
	}

	loc := tbilisi()
	day := time.Date(2026, 12, 24, 0, 0, 0, 0, loc)
	patch := &gcal.Event{
		Summary: "S2", Location: "", ForceSendFields: []string{"Summary", "Location"},
		Start:              edt(day, true, loc, true),
		End:                edt(day.AddDate(0, 0, 1), true, loc, true),
		ExtendedProperties: unlinkOrLink(nil),
	}
	if _, err := b.Patch(ctx, "ev1", patch, `"etag-1"`); err != nil {
		t.Fatal(err)
	}
	if _, err := b.Patch(ctx, "ev1", patch, `"stale"`); googleCode(err) != http.StatusPreconditionFailed {
		t.Fatalf("stale etag: %v", err)
	}
	ch, err := b.Watch(ctx, &gcal.Channel{Id: "ch1", Type: "web_hook", Address: "https://x.example/api/calendar/webhook", Token: "secret"})
	if err != nil || ch.ResourceId != "res1" || ch.Expiration != 1797000000000 {
		t.Fatalf("watch: %+v %v", ch, err)
	}
	if err := b.Stop(ctx, "ch1", "res1"); err != nil {
		t.Fatal(err)
	}
	if err := b.Delete(ctx, "ev1"); err != nil {
		t.Fatal(err)
	}

	mu.Lock()
	defer mu.Unlock()
	for _, r := range seen {
		if r.auth != "Bearer test-access" {
			t.Fatalf("%s %s: auth %q", r.method, r.path, r.auth)
		}
	}
	list := seen[0].query
	for _, p := range []string{"timeMin=2026-12-01T00%3A00%3A00%2B04%3A00", "singleEvents=true", "orderBy=startTime", "maxResults=250"} {
		if !strings.Contains(list, p) {
			t.Fatalf("list query %q lacks %q", list, p)
		}
	}
	inc := seen[1].query
	if !strings.Contains(inc, "syncToken=tok2") || !strings.Contains(inc, "pageToken=p2") || strings.Contains(inc, "timeMin") {
		t.Fatalf("incremental query %q", inc)
	}
	p := seen[3]
	if p.method != "PATCH" || p.path != "/calendar/v3/calendars/primary/events/ev1" || p.ifMatch != `"etag-1"` {
		t.Fatalf("patch request: %+v", p)
	}
	if v, ok := p.body["location"]; !ok || v != "" {
		t.Fatalf("location not forced: %v", p.body)
	}
	start := p.body["start"].(map[string]any)
	if start["date"] != "2026-12-24" {
		t.Fatalf("start: %v", start)
	}
	if v, ok := start["dateTime"]; !ok || v != nil {
		t.Fatalf("dateTime not nulled: %v", start)
	}
	priv := p.body["extendedProperties"].(map[string]any)["private"].(map[string]any)
	if v, ok := priv["transactionId"]; !ok || v != nil {
		t.Fatalf("unlink must send transactionId: null: %v", priv)
	}
	w := seen[5]
	if w.path != "/calendar/v3/calendars/primary/events/watch" || w.body["type"] != "web_hook" || w.body["token"] != "secret" || w.body["address"] != "https://x.example/api/calendar/webhook" {
		t.Fatalf("watch request: %+v", w)
	}
	if st := seen[6]; st.body["id"] != "ch1" || st.body["resourceId"] != "res1" {
		t.Fatalf("stop request: %+v", st)
	}
}
