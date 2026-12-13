package smsimport_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"budgetting/internal/auth"
	"budgetting/internal/config"
	"budgetting/internal/core"
	"budgetting/internal/db/dbq"
	"budgetting/internal/httpapi"
	"budgetting/internal/ledger"
	"budgetting/internal/money"
	"budgetting/internal/smsimport"
	"budgetting/internal/testdb"
)

type clk struct{ t time.Time }

func (c clk) Now() time.Time { return c.t }

var tbilisi = time.FixedZone("Asia/Tbilisi", 4*3600)

type client struct {
	e           *gin.Engine
	token, csrf string
}

func (c client) do(method, path, body string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	r.AddCookie(&http.Cookie{Name: auth.CookieSession, Value: c.token})
	r.Header.Set(auth.HeaderCSRF, c.csrf)
	w := httptest.NewRecorder()
	c.e.ServeHTTP(w, r)
	return w
}

func phone(e *gin.Engine, key, body string) *httptest.ResponseRecorder {
	r := httptest.NewRequest("POST", "/api/sms/import", bytes.NewBufferString(body))
	if key != "" {
		r.Header.Set("Authorization", "Bearer "+key)
	}
	w := httptest.NewRecorder()
	e.ServeHTTP(w, r)
	return w
}

func TestSMSImportFlow(t *testing.T) {
	pool, _ := testdb.New(t)
	ctx := context.Background()
	cfg := &config.Config{Env: "test", BaseURL: "http://localhost:8080"}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	c := clk{time.Date(2026, 12, 13, 18, 0, 0, 0, tbilisi)}
	lg := ledger.NewService(ledger.Config{DB: pool, FX: core.FixedFX{money.USD: 2_700_000, money.EUR: 2_900_000}, Clock: c, Location: tbilisi, Log: log})
	sms := smsimport.NewService(pool, lg, c, tbilisi, log)
	a := auth.New(cfg, pool, log)
	e := httpapi.New(httpapi.Deps{Cfg: cfg, Pool: pool, Log: log}, a.Guards(), nil, a.Module(), lg.Module(), sms)
	q := dbq.New(pool)
	u, err := q.CreateUser(ctx, dbq.CreateUserParams{GoogleSub: "s1", Email: "nino@example.com", Name: "Nino", Role: "ADMIN", Locale: "ka"})
	if err != nil {
		t.Fatal(err)
	}
	tok, csrf, _ := a.Sessions().Create(ctx, u.ID, "test")
	me := client{e: e, token: tok, csrf: csrf}

	// Without a key nothing is accepted.
	if w := phone(e, "", `{"text":"Payment 5.00 GEL BOLT"}`); w.Code != http.StatusUnauthorized {
		t.Fatalf("no key: %d", w.Code)
	}
	if w := phone(e, "qisa_nope", `{"text":"Payment 5.00 GEL BOLT"}`); w.Code != http.StatusUnauthorized {
		t.Fatalf("bad key: %d", w.Code)
	}

	// Preview saves nothing.
	w := me.do("POST", "/api/sms/preview", `{"text":"Payment: 12.50 GEL\nWOLT TBILISI\nBalance: 500.00 GEL"}`)
	var pv smsimport.Preview
	_ = json.Unmarshal(w.Body.Bytes(), &pv)
	if w.Code != 200 || !pv.OK || pv.AmountMinor != 1250 || pv.Merchant != "WOLT TBILISI" || pv.Category != "dining" {
		t.Fatalf("preview: %d %s", w.Code, w.Body.String())
	}

	w = me.do("POST", "/api/sms/key", `{"scope":"personal"}`)
	var st smsimport.Status
	_ = json.Unmarshal(w.Body.Bytes(), &st)
	if w.Code != http.StatusCreated || !strings.HasPrefix(st.Key, "qisa_") || !st.Enabled || st.Scope != "personal" {
		t.Fatalf("key: %d %s", w.Code, w.Body.String())
	}
	key := st.Key

	// A test message is recorded, nothing is added.
	if w := phone(e, key, "QISA TEST"); w.Code != 200 || !strings.Contains(w.Body.String(), `"status":"test"`) {
		t.Fatalf("test: %d %s", w.Code, w.Body.String())
	}
	// A one-time code is ignored.
	if w := phone(e, key, `{"text":"Your code 123456 for 12.00 GEL"}`); !strings.Contains(w.Body.String(), `"reason":"one_time_code"`) {
		t.Fatalf("otp: %s", w.Body.String())
	}
	// A payment becomes a personal expense; the same SMS again is a duplicate.
	body := `{"text":"Purchase USD 20.00 at CLAUDE.AI card *4321","from":"TBC"}`
	w = phone(e, key, body)
	var res smsimport.ImportResult
	_ = json.Unmarshal(w.Body.Bytes(), &res)
	if w.Code != 200 || res.Status != "imported" || res.TransactionID == nil {
		t.Fatalf("import: %d %s", w.Code, w.Body.String())
	}
	tx, err := lg.GetTransaction(ctx, u.ID, *res.TransactionID)
	if err != nil || tx.Source != "sms" || tx.Scope != "personal" || tx.AmountMinor != 2000 || tx.Currency != money.USD || tx.Merchant != "CLAUDE.AI" || tx.Category == nil {
		t.Fatalf("tx: %+v %v", tx, err)
	}
	if w := phone(e, key, body); !strings.Contains(w.Body.String(), `"status":"duplicate"`) {
		t.Fatalf("dup: %s", w.Body.String())
	}

	// An unknown merchant's category is marked as a guess; once the user
	// changes it, the next message from that merchant follows the change.
	claude := `{"text":"Purchase USD 5.00 at CLAUDE.AI"}`
	w = me.do("POST", "/api/sms/preview", claude)
	pv = smsimport.Preview{}
	_ = json.Unmarshal(w.Body.Bytes(), &pv)
	if pv.Category == "" || pv.Category != tx.Category.Slug {
		t.Fatalf("known merchant preview: %s", w.Body.String())
	}
	w = me.do("POST", "/api/sms/preview", `{"text":"Purchase USD 5.00 at ZXQ HOLDINGS"}`)
	pv = smsimport.Preview{}
	_ = json.Unmarshal(w.Body.Bytes(), &pv)
	if !pv.CategoryGuessed || pv.Category == "" {
		t.Fatalf("unknown merchant not marked as a guess: %s", w.Body.String())
	}
	var ticketsID string
	if err := pool.QueryRow(ctx, "SELECT id FROM categories WHERE slug = 'tickets'").Scan(&ticketsID); err != nil {
		t.Fatal(err)
	}
	if w := me.do("PATCH", "/api/transactions/"+res.TransactionID.String(), `{"category_id":"`+ticketsID+`"}`); w.Code != 200 {
		t.Fatalf("edit: %d %s", w.Code, w.Body.String())
	}
	w = me.do("POST", "/api/sms/preview", claude)
	pv = smsimport.Preview{}
	_ = json.Unmarshal(w.Body.Bytes(), &pv)
	if pv.Category != "tickets" || pv.CategoryGuessed {
		t.Fatalf("edit not learned: %s", w.Body.String())
	}

	// Status lists the messages (no SMS text stored).
	w = me.do("GET", "/api/sms", "")
	st = smsimport.Status{}
	_ = json.Unmarshal(w.Body.Bytes(), &st)
	if len(st.Messages) != 3 || st.LastUsedAt == nil || st.Key != "" {
		t.Fatalf("status: %s", w.Body.String())
	}
	if strings.Contains(w.Body.String(), "card *4321") {
		t.Fatal("raw SMS text leaked into status")
	}

	// Replacing the key stops the old one; deleting turns the import off.
	w = me.do("POST", "/api/sms/key", "")
	_ = json.Unmarshal(w.Body.Bytes(), &st)
	if w := phone(e, key, "QISA TEST"); w.Code != http.StatusUnauthorized {
		t.Fatalf("old key still works: %d", w.Code)
	}
	if w := me.do("DELETE", "/api/sms/key", ""); w.Code != http.StatusNoContent {
		t.Fatalf("delete: %d", w.Code)
	}
	if w := phone(e, st.Key, "QISA TEST"); w.Code != http.StatusUnauthorized {
		t.Fatalf("deleted key still works: %d", w.Code)
	}
}
