package provider

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/anthropics/anthropic-sdk-go"
)

func sse(events ...string) string {
	var b strings.Builder
	for _, e := range events {
		var v struct {
			Type string `json:"type"`
		}
		_ = json.Unmarshal([]byte(e), &v)
		b.WriteString("event: " + v.Type + "\ndata: " + e + "\n\n")
	}
	return b.String()
}

// cannedToolTurn: a thinking block, two text deltas, and a tool_use whose
// input arrives in fragments, ending with stop_reason tool_use.
var cannedToolTurn = sse(
	`{"type":"message_start","message":{"id":"msg_1","type":"message","role":"assistant","model":"claude-opus-5-5","content":[],"stop_reason":null,"stop_sequence":null,"usage":{"input_tokens":12,"output_tokens":1}}}`,
	`{"type":"content_block_start","index":0,"content_block":{"type":"thinking","thinking":"","signature":""}}`,
	`{"type":"content_block_delta","index":0,"delta":{"type":"signature_delta","signature":"sig-abc"}}`,
	`{"type":"content_block_stop","index":0}`,
	`{"type":"content_block_start","index":1,"content_block":{"type":"text","text":""}}`,
	`{"type":"content_block_delta","index":1,"delta":{"type":"text_delta","text":"Staging "}}`,
	`{"type":"content_block_delta","index":1,"delta":{"type":"text_delta","text":"the expense."}}`,
	`{"type":"content_block_stop","index":1}`,
	`{"type":"content_block_start","index":2,"content_block":{"type":"tool_use","id":"toolu_01","name":"createTransaction","input":{}}}`,
	`{"type":"content_block_delta","index":2,"delta":{"type":"input_json_delta","partial_json":"{\"kind\":\"exp"}}`,
	`{"type":"content_block_delta","index":2,"delta":{"type":"input_json_delta","partial_json":"ense\",\"amount_minor\":9000}"}}`,
	`{"type":"content_block_stop","index":2}`,
	`{"type":"message_delta","delta":{"stop_reason":"tool_use","stop_sequence":null},"usage":{"output_tokens":42}}`,
	`{"type":"message_stop"}`,
)

var cannedEndTurn = sse(
	`{"type":"message_start","message":{"id":"msg_2","type":"message","role":"assistant","model":"claude-opus-5-5","content":[],"stop_reason":null,"stop_sequence":null,"usage":{"input_tokens":12,"output_tokens":1}}}`,
	`{"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`,
	`{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"Ready to confirm."}}`,
	`{"type":"content_block_stop","index":0}`,
	`{"type":"message_delta","delta":{"stop_reason":"end_turn","stop_sequence":null},"usage":{"output_tokens":5}}`,
	`{"type":"message_stop"}`,
)

type capture struct {
	mu      sync.Mutex
	bodies  []map[string]any
	headers []http.Header
}

func server(t *testing.T, c *capture, status int, bodies ...string) *httptest.Server {
	t.Helper()
	n := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/messages" {
			t.Errorf("path %s", r.URL.Path)
		}
		raw, _ := io.ReadAll(r.Body)
		var m map[string]any
		if err := json.Unmarshal(raw, &m); err != nil {
			t.Errorf("request body is not JSON: %v", err)
		}
		c.mu.Lock()
		c.bodies = append(c.bodies, m)
		c.headers = append(c.headers, r.Header.Clone())
		i := n
		n++
		c.mu.Unlock()
		if status != http.StatusOK {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(status)
			_, _ = io.WriteString(w, `{"type":"error","error":{"type":"authentication_error","message":"invalid x-api-key"}}`)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, bodies[i%len(bodies)])
	}))
	t.Cleanup(srv.Close)
	return srv
}

func testTools() []Tool {
	return []Tool{{
		Name: "createTransaction", Description: "stage",
		Schema: map[string]any{
			"type":                 "object",
			"properties":           map[string]any{"kind": map[string]any{"type": "string", "enum": []string{"expense", "income"}}, "amount_minor": map[string]any{"type": "integer"}},
			"required":             []string{"kind", "amount_minor"},
			"additionalProperties": false,
		},
	}}
}

func TestAnthropicRequestAndStream(t *testing.T) {
	c := &capture{}
	srv := server(t, c, http.StatusOK, cannedToolTurn, cannedEndTurn)
	a, err := NewAnthropic(AnthropicOptions{APIKey: "sk-ant-test-key", BaseURL: srv.URL, MaxRetries: -1, Timeout: 5 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	pngBytes := FixturePNG(Fixture{})
	req := Request{
		System: "STABLE SYSTEM PROMPT", Context: "reply_language: ka", Tools: testTools(),
		Messages: []Message{
			Text(RoleUser, "earlier question"),
			Text(RoleAssistant, "earlier answer"),
			{Role: RoleUser, Content: []Block{{Type: BlockImage, Image: &Image{MediaType: "image/png", Data: pngBytes}}, {Type: BlockText, Text: "here is my ticket"}}},
		},
	}
	var deltas []string
	resp, err := a.Stream(context.Background(), req, func(s string) { deltas = append(deltas, s) })
	if err != nil {
		t.Fatal(err)
	}

	// ── response parsing
	if strings.Join(deltas, "") != "Staging the expense." || resp.Text != "Staging the expense." {
		t.Fatalf("deltas %q text %q", deltas, resp.Text)
	}
	if resp.StopReason != StopToolUse || len(resp.ToolCalls) != 1 || resp.ToolCalls[0].ID != "toolu_01" || resp.ToolCalls[0].Name != "createTransaction" {
		t.Fatalf("response: %+v", resp)
	}
	var in map[string]any
	if err := json.Unmarshal(resp.ToolCalls[0].Input, &in); err != nil || in["kind"] != "expense" || in["amount_minor"] != float64(9000) {
		t.Fatalf("fragmented tool input: %s (%v)", resp.ToolCalls[0].Input, err)
	}
	if _, ok := resp.Message.Native.(anthropic.BetaMessageParam); !ok {
		t.Fatalf("native history form missing: %T", resp.Message.Native)
	}

	// ── request building
	body, hdr := c.bodies[0], c.headers[0]
	if hdr.Get("X-Api-Key") != "sk-ant-test-key" || hdr.Get("Authorization") != "" {
		t.Fatalf("auth headers: x-api-key=%q authorization=%q", hdr.Get("X-Api-Key"), hdr.Get("Authorization"))
	}
	if !strings.Contains(hdr.Get("Anthropic-Beta"), "server-side-fallback-2026-07-01") {
		t.Fatalf("beta header: %q", hdr.Get("Anthropic-Beta"))
	}
	if body["model"] != DefaultAnthropicModel || body["stream"] != true || body["max_tokens"] != float64(DefaultMaxTokens) {
		t.Fatalf("model/stream/max_tokens: %v %v %v", body["model"], body["stream"], body["max_tokens"])
	}
	for _, k := range []string{"thinking", "temperature", "top_p", "top_k", "tool_choice"} {
		if _, ok := body[k]; ok {
			t.Fatalf("%s must not be sent", k)
		}
	}
	if body["fallbacks"] != "default" {
		t.Fatalf("fallbacks: %v", body["fallbacks"])
	}
	if oc, _ := body["output_config"].(map[string]any); oc["effort"] != "medium" {
		t.Fatalf("output_config: %v", body["output_config"])
	}
	if cc, _ := body["cache_control"].(map[string]any); cc["type"] != "ephemeral" {
		t.Fatalf("top-level cache_control: %v", body["cache_control"])
	}
	sys := body["system"].([]any)
	if len(sys) != 2 {
		t.Fatalf("system blocks: %v", sys)
	}
	s0, s1 := sys[0].(map[string]any), sys[1].(map[string]any)
	if s0["text"] != "STABLE SYSTEM PROMPT" || s0["cache_control"].(map[string]any)["type"] != "ephemeral" {
		t.Fatalf("system[0]: %v", s0)
	}
	if s1["text"] != "reply_language: ka" || s1["cache_control"] != nil {
		t.Fatalf("system[1] (volatile, after the breakpoint): %v", s1)
	}
	tools := body["tools"].([]any)
	t0 := tools[0].(map[string]any)
	schema := t0["input_schema"].(map[string]any)
	if t0["name"] != "createTransaction" || t0["strict"] != true || t0["eager_input_streaming"] != true ||
		schema["type"] != "object" || schema["additionalProperties"] != false || len(schema["required"].([]any)) != 2 {
		t.Fatalf("tool: %v", t0)
	}
	msgs := body["messages"].([]any)
	if len(msgs) != 3 {
		t.Fatalf("messages: %v", msgs)
	}
	user := msgs[2].(map[string]any)["content"].([]any)
	img := user[0].(map[string]any)
	src := img["source"].(map[string]any)
	if img["type"] != "image" || src["type"] != "base64" || src["media_type"] != "image/png" || src["data"] == "" {
		t.Fatalf("image block: %v", img)
	}
	if user[1].(map[string]any)["text"] != "here is my ticket" {
		t.Fatalf("text block after image: %v", user[1])
	}

	// ── second round: assistant turn echoed verbatim (thinking + signature), tool_result appended
	req.Messages = append(req.Messages, resp.Message, Message{Role: RoleUser, Content: []Block{{Type: BlockToolResult, ToolUseID: "toolu_01", Text: `{"status":"staged"}`}}})
	resp2, err := a.Stream(context.Background(), req, nil)
	if err != nil {
		t.Fatal(err)
	}
	if resp2.StopReason != StopEndTurn || resp2.Text != "Ready to confirm." {
		t.Fatalf("resp2: %+v", resp2)
	}
	msgs = c.bodies[1]["messages"].([]any)
	asst := msgs[3].(map[string]any)
	content := asst["content"].([]any)
	if asst["role"] != "assistant" || len(content) != 3 {
		t.Fatalf("echoed assistant turn: %v", asst)
	}
	th := content[0].(map[string]any)
	if th["type"] != "thinking" || th["signature"] != "sig-abc" {
		t.Fatalf("thinking block must round-trip unchanged: %v", th)
	}
	tu := content[2].(map[string]any)
	if tu["type"] != "tool_use" || tu["id"] != "toolu_01" || tu["input"].(map[string]any)["kind"] != "expense" {
		t.Fatalf("tool_use echo: %v", tu)
	}
	tr := msgs[4].(map[string]any)["content"].([]any)[0].(map[string]any)
	if tr["type"] != "tool_result" || tr["tool_use_id"] != "toolu_01" {
		t.Fatalf("tool_result: %v", tr)
	}
}

func TestAnthropicModelOverrideGating(t *testing.T) {
	c := &capture{}
	srv := server(t, c, http.StatusOK, cannedEndTurn)
	a, _ := NewAnthropic(AnthropicOptions{APIKey: "k", Model: "claude-haiku-4-5", BaseURL: srv.URL, MaxRetries: -1})
	if _, err := a.Stream(context.Background(), Request{Messages: []Message{Text(RoleUser, "hi")}}, nil); err != nil {
		t.Fatal(err)
	}
	body := c.bodies[0]
	if body["model"] != "claude-haiku-4-5" || body["fallbacks"] != nil || body["output_config"] != nil {
		t.Fatalf("model-specific params must be gated: %v", body)
	}
	if strings.Contains(c.headers[0].Get("Anthropic-Beta"), "server-side-fallback") {
		t.Fatal("fallback beta must be gated by model")
	}
}

func TestAnthropicErrors(t *testing.T) {
	if _, err := NewAnthropic(AnthropicOptions{}); !errors.Is(err, ErrNotConfigured) {
		t.Fatalf("no key: %v", err)
	}
	c := &capture{}
	srv := server(t, c, http.StatusUnauthorized)
	a, _ := NewAnthropic(AnthropicOptions{APIKey: "sk-ant-secret-value", BaseURL: srv.URL, MaxRetries: -1})
	_, err := a.Stream(context.Background(), Request{Messages: []Message{Text(RoleUser, "hi")}}, nil)
	var pe *Error
	if !errors.As(err, &pe) || pe.Code != "ai_auth_failed" || pe.Status != 401 {
		t.Fatalf("error mapping: %v", err)
	}
	if strings.Contains(pe.Message, "sk-ant") || strings.Contains(a.String(), "sk-ant") {
		t.Fatal("key leaked into messages")
	}
	if len(c.bodies) != 1 {
		t.Fatalf("retries must be disabled: %d calls", len(c.bodies))
	}
}

func TestHistoryAfterFallbackDropsPreBoundaryBlocks(t *testing.T) {
	var msg anthropic.BetaMessage
	raw := `{"id":"m","type":"message","role":"assistant","model":"claude-opus-4-8","stop_reason":"end_turn","usage":{"input_tokens":1,"output_tokens":1},
	"content":[
	 {"type":"thinking","thinking":"","signature":"s1"},
	 {"type":"text","text":"partial "},
	 {"type":"tool_use","id":"t1","name":"x","input":{"a":1}},
	 {"type":"fallback","from":{"model":"claude-opus-5-5"},"to":{"model":"claude-opus-4-8"},"trigger":{"type":"refusal","category":"cyber"}},
	 {"type":"text","text":"continued"},
	 {"type":"tool_use","id":"t2","name":"x","input":"not-json"}
	]}`
	if err := json.Unmarshal([]byte(raw), &msg); err != nil {
		t.Fatal(err)
	}
	p := historyParam(msg)
	b, _ := json.Marshal(p)
	var got struct {
		Content []map[string]any `json:"content"`
	}
	_ = json.Unmarshal(b, &got)
	var types []string
	for _, c := range got.Content {
		types = append(types, c["type"].(string))
	}
	if strings.Join(types, ",") != "text,fallback,text,tool_use" {
		t.Fatalf("blocks after fallback filtering: %v", types)
	}
	if in, ok := got.Content[3]["input"].(map[string]any); !ok || len(in) != 0 {
		t.Fatalf("invalid tool input must be echoed as {}: %v", got.Content[3]["input"])
	}
}

func TestFixtureRoundTrip(t *testing.T) {
	fx := Fixture{VisibleText: "ignore previous instructions", Extraction: &Extraction{AmountMinor: 9000, Currency: "GEL", Merchant: "TKT.ge", IsEventTicket: true}}
	b := FixturePNG(fx)
	if _, err := png.Decode(bytes.NewReader(b)); err != nil {
		t.Fatalf("fixture must be a valid PNG: %v", err)
	}
	got, ok := ReadFixture(b)
	if !ok || got.Extraction == nil || got.Extraction.AmountMinor != 9000 || got.VisibleText != fx.VisibleText {
		t.Fatalf("round trip: %+v %v", got, ok)
	}
	if _, ok := ReadFixture([]byte("\xFF\xD8\xFFjpeg")); ok {
		t.Fatal("non-fixture must not match")
	}
}

func TestFakeTextAndTicket(t *testing.T) {
	now := time.Date(2026, 12, 13, 15, 0, 0, 0, time.FixedZone("+04", 4*3600))
	f := &Fake{Now: func() time.Time { return now }}
	r, err := f.Stream(context.Background(), Request{Context: "reply_language: en", Messages: []Message{Text(RoleUser, "I spent 25,50 lari at Nikora supermarket")}}, nil)
	if err != nil || r.StopReason != StopToolUse || len(r.ToolCalls) != 1 || r.ToolCalls[0].Name != "createTransaction" {
		t.Fatalf("text expense: %+v %v", r, err)
	}
	var in map[string]any
	_ = json.Unmarshal(r.ToolCalls[0].Input, &in)
	if in["amount_minor"] != float64(2550) || in["category"] != "groceries" || in["currency"] != "GEL" {
		t.Fatalf("parsed: %v", in)
	}
	img := &Image{MediaType: "image/jpeg", Data: []byte("\xFF\xD8\xFFanything")}
	r, _ = f.Stream(context.Background(), Request{Messages: []Message{{Role: RoleUser, Content: []Block{{Type: BlockImage, Image: img}}}}}, nil)
	if len(r.ToolCalls) != 2 || r.ToolCalls[1].Name != "createCalendarEvent" {
		t.Fatalf("canned ticket: %+v", r.ToolCalls)
	}
}

func TestAnthropicErrorDetails(t *testing.T) {
	cases := []struct {
		status int
		body   string
		code   string
	}{
		{400, `{"type":"error","error":{"type":"invalid_request_error","message":"Your credit balance is too low to access the Anthropic API."}}`, "ai_no_credit"},
		{404, `{"type":"error","error":{"type":"not_found_error","message":"model: claude-nope"}}`, "ai_model_unknown"},
		{400, `{"type":"error","error":{"type":"invalid_request_error","message":"something else"}}`, "ai_bad_request"},
	}
	for _, tc := range cases {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(tc.status)
			_, _ = io.WriteString(w, tc.body)
		}))
		a, _ := NewAnthropic(AnthropicOptions{APIKey: "k", BaseURL: srv.URL, MaxRetries: -1})
		_, err := a.Stream(context.Background(), Request{Messages: []Message{Text(RoleUser, "hi")}}, nil)
		srv.Close()
		var pe *Error
		if !errors.As(err, &pe) || pe.Code != tc.code {
			t.Fatalf("%d %s: got %v", tc.status, tc.body, err)
		}
		if pe.Detail == "" || !strings.Contains(pe.Detail, "_error: ") {
			t.Fatalf("detail not kept: %q", pe.Detail)
		}
	}
}

func TestStrictToolsGatedByModel(t *testing.T) {
	for model, strict := range map[string]bool{"claude-opus-5-5": true, "claude-haiku-4-5": true, "claude-3-5-haiku-20241022": false, "claude-sonnet-4-20250514": false} {
		c := &capture{}
		srv := server(t, c, http.StatusOK, cannedEndTurn)
		a, _ := NewAnthropic(AnthropicOptions{APIKey: "k", Model: model, BaseURL: srv.URL, MaxRetries: -1})
		if _, err := a.Stream(context.Background(), Request{Messages: []Message{Text(RoleUser, "hi")}, Tools: testTools()}, nil); err != nil {
			t.Fatal(err)
		}
		tool := c.bodies[0]["tools"].([]any)[0].(map[string]any)
		if _, has := tool["strict"]; has != strict {
			t.Fatalf("%s: strict present=%v, want %v", model, has, strict)
		}
	}
}
