package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"budgetting/internal/agent/provider"
	"budgetting/internal/auth"
	"budgetting/internal/httpapi"
)

// HeartbeatInterval is how often an SSE comment is written while the model
// is thinking.
var HeartbeatInterval = 15 * time.Second

// maxBody bounds a message request: 4 images × 5 MiB + text/history/multipart overhead.
const maxBody = MaxImages*MaxImageBytes + 1<<20

// Module exposes the agent over HTTP (all routes r.Member).
type Module struct{ s *Service }

// Module returns the HTTP module for httpapi.New.
func (s *Service) Module() *Module { return &Module{s: s} }

// Register implements httpapi.Module.
func (m *Module) Register(r *httpapi.Routes) {
	g := r.Member
	g.POST("/agent/messages", m.messages)
	r.Admin.POST("/budgets/suggest", m.suggestBudgets)
	g.GET("/agent/actions", m.list)
	g.GET("/agent/actions/:id", m.get)
	g.POST("/agent/actions/:id/confirm", m.actionOp(m.s.ConfirmAction))
	g.POST("/agent/actions/:id/reject", m.actionOp(m.s.RejectAction))
	g.POST("/agent/actions/:id/undo", m.actionOp(m.s.UndoAction))
	g.POST("/agent/groups/:group_id/confirm", m.groupOp(m.s.ConfirmGroup))
	g.POST("/agent/groups/:group_id/reject", m.groupOp(m.s.RejectGroup))
	g.POST("/agent/groups/:group_id/undo", m.groupOp(m.s.UndoGroup))
}

type opFunc func(ctx context.Context, user, id uuid.UUID) (GroupResult, error)

func pathUUID(c *gin.Context, name string) (uuid.UUID, bool) {
	id, err := uuid.Parse(c.Param(name))
	if err != nil {
		httpapi.Fail(c, httpapi.ErrNotFound)
		return uuid.Nil, false
	}
	return id, true
}

func (m *Module) actionOp(fn opFunc) gin.HandlerFunc {
	return func(c *gin.Context) {
		p := auth.MustUser(c)
		id, ok := pathUUID(c, "id")
		if !ok {
			return
		}
		res, err := fn(c.Request.Context(), p.ID, id)
		if err != nil {
			httpapi.Fail(c, err)
			return
		}
		httpapi.OK(c, res)
	}
}

func (m *Module) groupOp(fn opFunc) gin.HandlerFunc {
	return func(c *gin.Context) {
		p := auth.MustUser(c)
		id, ok := pathUUID(c, "group_id")
		if !ok {
			return
		}
		res, err := fn(c.Request.Context(), p.ID, id)
		if err != nil {
			httpapi.Fail(c, err)
			return
		}
		httpapi.OK(c, res)
	}
}

func (m *Module) list(c *gin.Context) {
	p := auth.MustUser(c)
	items, err := m.s.ListActions(c.Request.Context(), p.ID, c.Query("status"))
	if err != nil {
		httpapi.Fail(c, err)
		return
	}
	httpapi.OK(c, gin.H{"items": items})
}

func (m *Module) get(c *gin.Context) {
	p := auth.MustUser(c)
	id, ok := pathUUID(c, "id")
	if !ok {
		return
	}
	a, err := m.s.GetAction(c.Request.Context(), p.ID, id)
	if err != nil {
		httpapi.Fail(c, err)
		return
	}
	httpapi.OK(c, a)
}

// ── POST /agent/messages ───────────────────────────────────────────────

type jsonMessage struct {
	Text    string        `json:"text"`
	History []HistoryTurn `json:"history"`
	Locale  string        `json:"locale"`
}

func (m *Module) messages(c *gin.Context) {
	p := auth.MustUser(c)
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxBody)
	in, err := parseMessage(c.Request)
	if err != nil {
		httpapi.Fail(c, err)
		return
	}
	pm, err := m.s.Prepare(c.Request.Context(), p.ID, p.Locale, in)
	if err != nil {
		httpapi.Fail(c, err)
		return
	}
	streamSSE(c, func(emit func(Event)) { m.s.Run(c.Request.Context(), pm, emit) })
}

func tooLarge(err error) bool {
	var mbe *http.MaxBytesError
	return errors.As(err, &mbe)
}

// parseMessage reads multipart/form-data (text, history, locale, image files)
// or JSON {text, history, locale}.
func parseMessage(r *http.Request) (MessageInput, error) {
	ct := r.Header.Get("Content-Type")
	if strings.HasPrefix(ct, "multipart/form-data") {
		return parseMultipart(r)
	}
	var jm jsonMessage
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(&jm); err != nil {
		if tooLarge(err) {
			return MessageInput{}, httpapi.NewError(http.StatusRequestEntityTooLarge, httpapi.CodeValidation, "request too large")
		}
		return MessageInput{}, httpapi.Validation(map[string]string{"body": "invalid JSON"})
	}
	return MessageInput{Text: jm.Text, History: jm.History, Locale: jm.Locale}, nil
}

func parseMultipart(r *http.Request) (MessageInput, error) {
	if err := r.ParseMultipartForm(8 << 20); err != nil {
		if tooLarge(err) {
			return MessageInput{}, httpapi.NewError(http.StatusRequestEntityTooLarge, httpapi.CodeValidation, "request too large (max 4 images of 5 MB)")
		}
		return MessageInput{}, httpapi.Validation(map[string]string{"body": "invalid multipart form"})
	}
	defer func() { _ = r.MultipartForm.RemoveAll() }()
	in := MessageInput{Text: r.FormValue("text"), Locale: r.FormValue("locale")}
	if h := strings.TrimSpace(r.FormValue("history")); h != "" {
		dec := json.NewDecoder(strings.NewReader(h))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&in.History); err != nil {
			return MessageInput{}, httpapi.Validation(map[string]string{"history": "must be a JSON array of {role, content}"})
		}
	}
	files := r.MultipartForm.File["image"]
	if len(files) > MaxImages {
		return MessageInput{}, httpapi.Validation(map[string]string{"image": fmt.Sprintf("at most %d images", MaxImages)})
	}
	for i, fh := range files {
		img, err := readImage(fh)
		if err != nil {
			return MessageInput{}, httpapi.Validation(map[string]string{fmt.Sprintf("image[%d]", i): err.Error()})
		}
		in.Images = append(in.Images, img)
	}
	return in, nil
}

func readImage(fh *multipart.FileHeader) (provider.Image, error) {
	if fh.Size > MaxImageBytes {
		return provider.Image{}, fmt.Errorf("larger than %d MB", MaxImageBytes>>20)
	}
	f, err := fh.Open()
	if err != nil {
		return provider.Image{}, errors.New("unreadable file")
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, MaxImageBytes+1))
	if err != nil {
		return provider.Image{}, errors.New("unreadable file")
	}
	if len(data) > MaxImageBytes {
		return provider.Image{}, fmt.Errorf("larger than %d MB", MaxImageBytes>>20)
	}
	mt, ok := SniffImage(data)
	if !ok {
		return provider.Image{}, errors.New("must be a JPEG, PNG, WebP or GIF image")
	}
	return provider.Image{MediaType: mt, Data: data}, nil
}

// SniffImage identifies JPEG/PNG/WebP/GIF by magic bytes (the client's
// Content-Type is ignored).
func SniffImage(b []byte) (string, bool) {
	switch {
	case len(b) >= 3 && b[0] == 0xFF && b[1] == 0xD8 && b[2] == 0xFF:
		return "image/jpeg", true
	case len(b) >= 8 && bytes.Equal(b[:8], []byte("\x89PNG\r\n\x1a\n")):
		return "image/png", true
	case len(b) >= 6 && (bytes.Equal(b[:6], []byte("GIF87a")) || bytes.Equal(b[:6], []byte("GIF89a"))):
		return "image/gif", true
	case len(b) >= 12 && bytes.Equal(b[:4], []byte("RIFF")) && bytes.Equal(b[8:12], []byte("WEBP")):
		return "image/webp", true
	}
	return "", false
}

// ── SSE ────────────────────────────────────────────────────────────────

// sseWriter serializes events and heartbeats onto one response.
type sseWriter struct {
	mu     sync.Mutex
	w      gin.ResponseWriter
	closed bool
}

func (s *sseWriter) write(chunk string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return
	}
	if _, err := io.WriteString(s.w, chunk); err != nil {
		s.closed = true
		return
	}
	s.w.Flush()
}

// formatEvent renders one SSE frame: "event: <name>\ndata: <json>\n\n".
func formatEvent(ev Event) string {
	b, err := json.Marshal(ev.Data)
	if err != nil {
		b = []byte(`{}`)
	}
	return "event: " + ev.Name + "\ndata: " + string(b) + "\n\n"
}

func streamSSE(c *gin.Context, run func(emit func(Event))) {
	h := c.Writer.Header()
	h.Set("Content-Type", "text/event-stream; charset=utf-8")
	h.Set("Cache-Control", "no-cache, no-transform")
	h.Set("Connection", "keep-alive")
	h.Set("X-Accel-Buffering", "no")
	c.Status(http.StatusOK)
	w := &sseWriter{w: c.Writer}
	w.write(": stream open\n\n")

	stop := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		t := time.NewTicker(HeartbeatInterval)
		defer t.Stop()
		for {
			select {
			case <-stop:
				return
			case <-c.Request.Context().Done():
				return
			case <-t.C:
				w.write(": ping\n\n")
			}
		}
	}()
	run(func(ev Event) { w.write(formatEvent(ev)) })
	close(stop)
	wg.Wait()
}
