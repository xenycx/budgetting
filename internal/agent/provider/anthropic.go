package provider

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/anthropics/anthropic-sdk-go"
	"github.com/anthropics/anthropic-sdk-go/option"
)

// DefaultAnthropicModel is the model used when settings name none (AI_MODEL /
// the setup wizard override it). Claude Opus 5.5 is Anthropic's current
// recommended default: vision, strict tool use, adaptive thinking.
const DefaultAnthropicModel = "claude-opus-5-5"

// Defaults for the Anthropic adapter.
const (
	DefaultMaxTokens        = 16000
	DefaultAnthropicTimeout = 120 * time.Second
	DefaultMaxRetries       = 2
)

// AnthropicOptions configures one Anthropic adapter. The service builds a new
// adapter per user message with the key/model read from settings at that
// moment, so a key entered in the setup wizard works without a restart.
type AnthropicOptions struct {
	APIKey     string // required; never logged
	Model      string // "" = DefaultAnthropicModel
	BaseURL    string // tests (httptest); "" = production
	HTTPClient *http.Client
	Timeout    time.Duration // per HTTP attempt; 0 = DefaultAnthropicTimeout
	MaxRetries int           // <0 = 0 retries; 0 = DefaultMaxRetries
}

// Anthropic implements Provider with the official Go SDK (streaming Messages
// API on the beta namespace, which carries server-side refusal fallbacks).
type Anthropic struct {
	apiKey     string
	model      string
	baseURL    string
	httpClient *http.Client
	timeout    time.Duration
	maxRetries int
}

// NewAnthropic builds the adapter. It returns ErrNotConfigured without a key.
func NewAnthropic(o AnthropicOptions) (*Anthropic, error) {
	if strings.TrimSpace(o.APIKey) == "" {
		return nil, ErrNotConfigured
	}
	a := &Anthropic{apiKey: o.APIKey, model: o.Model, baseURL: o.BaseURL, httpClient: o.HTTPClient, timeout: o.Timeout, maxRetries: o.MaxRetries}
	if a.model == "" {
		a.model = DefaultAnthropicModel
	}
	if a.timeout <= 0 {
		a.timeout = DefaultAnthropicTimeout
	}
	switch {
	case a.maxRetries < 0:
		a.maxRetries = 0
	case a.maxRetries == 0:
		a.maxRetries = DefaultMaxRetries
	}
	return a, nil
}

// Name implements Provider.
func (a *Anthropic) Name() string { return "anthropic" }

// Model returns the model id in use.
func (a *Anthropic) Model() string { return a.model }

// String never reveals the key.
func (a *Anthropic) String() string { return "provider.Anthropic{model:" + a.model + "}" }

// GoString never reveals the key.
func (a *Anthropic) GoString() string { return a.String() }

func (a *Anthropic) client() anthropic.Client {
	opts := []option.RequestOption{
		// Only the key from settings: never pick up ambient ANTHROPIC_* env,
		// profiles or federation on the server.
		option.WithoutEnvironmentDefaults(),
		option.WithAPIKey(a.apiKey),
		option.WithMaxRetries(a.maxRetries),
		option.WithRequestTimeout(a.timeout),
	}
	if a.baseURL != "" {
		opts = append(opts, option.WithBaseURL(a.baseURL))
	}
	if a.httpClient != nil {
		opts = append(opts, option.WithHTTPClient(a.httpClient))
	}
	return anthropic.NewClient(opts...)
}

// Stream implements Provider: one streamed Messages request, text deltas to
// onText, the accumulated message returned for the agent loop.
func (a *Anthropic) Stream(ctx context.Context, req Request, onText func(string)) (Response, error) {
	params := a.buildParams(req)
	c := a.client()
	stream := c.Beta.Messages.NewStreaming(ctx, params)
	defer stream.Close()

	msg := anthropic.BetaMessage{}
	for stream.Next() {
		ev := stream.Current()
		if err := msg.Accumulate(ev); err != nil {
			return Response{}, &Error{Code: "ai_error", Message: "malformed model stream", Err: err}
		}
		if onText != nil && ev.Type == "content_block_delta" && ev.Delta.Type == "text_delta" && ev.Delta.Text != "" {
			onText(ev.Delta.Text)
		}
	}
	if err := stream.Err(); err != nil {
		return Response{}, mapAnthropicError(ctx, err)
	}
	return toResponse(msg), nil
}

// supportsEffort reports models that accept output_config.effort.
func supportsEffort(model string) bool {
	for _, p := range []string{"claude-opus-5", "claude-sonnet-5", "claude-fable-5", "claude-mythos-5", "claude-haiku-5",
		"claude-opus-4-8", "claude-opus-4-7", "claude-opus-4-6", "claude-opus-4-5", "claude-sonnet-4-6"} {
		if strings.HasPrefix(model, p) {
			return true
		}
	}
	return false
}

// supportsServerFallback reports models documented for server-side
// refusal fallbacks (`fallbacks: "default"`).
func supportsServerFallback(model string) bool {
	switch model {
	case "claude-opus-5-5", "claude-opus-5", "claude-fable-5-1", "claude-fable-5-2", "claude-sonnet-5-5":
		return true
	}
	return false
}

// buildParams turns a neutral Request into the SDK request. Layout for
// prompt caching (render order tools → system → messages):
//   - tools: deterministic order, strict, eager input streaming;
//   - system[0]: the stable prompt with a cache_control breakpoint, which
//     caches tools + system together;
//   - system[1]: volatile context (date, reply language) after the breakpoint;
//   - top-level automatic cache_control so later tool rounds of the same
//     message reuse the conversation prefix (images included).
//
// No thinking/sampling params and tool_choice stays auto: valid for the
// default model and for an AI_MODEL override.
func (a *Anthropic) buildParams(req Request) anthropic.BetaMessageNewParams {
	maxTokens := req.MaxTokens
	if maxTokens <= 0 {
		maxTokens = DefaultMaxTokens
	}
	p := anthropic.BetaMessageNewParams{
		Model:        anthropic.Model(a.model),
		MaxTokens:    maxTokens,
		CacheControl: anthropic.NewBetaCacheControlEphemeralParam(),
	}
	if req.System != "" {
		p.System = append(p.System, anthropic.BetaTextBlockParam{Text: req.System, CacheControl: anthropic.NewBetaCacheControlEphemeralParam()})
	}
	if req.Context != "" {
		p.System = append(p.System, anthropic.BetaTextBlockParam{Text: req.Context})
	}
	for _, t := range req.Tools {
		p.Tools = append(p.Tools, anthropic.BetaToolUnionParam{OfTool: toolParam(t, supportsStrictTools(a.model))})
	}
	for _, m := range req.Messages {
		p.Messages = append(p.Messages, messageParam(m))
	}
	if supportsEffort(a.model) {
		p.OutputConfig = anthropic.BetaOutputConfigParam{Effort: anthropic.BetaOutputConfigEffortMedium}
	}
	if supportsServerFallback(a.model) {
		p.Betas = append(p.Betas, anthropic.AnthropicBetaServerSideFallback2026_07_01)
		p.Fallbacks = anthropic.BetaFallbacksParamOfDefault()
	}
	return p
}

// supportsStrictTools reports models that accept strict tool schemas and
// eager input streaming; older models answer 400 to both, so they get plain
// tools (inputs are validated server-side either way).
func supportsStrictTools(model string) bool {
	if supportsEffort(model) {
		return true
	}
	for _, p := range []string{"claude-opus-4-1", "claude-sonnet-4-5", "claude-haiku-4-5"} {
		if strings.HasPrefix(model, p) {
			return true
		}
	}
	return false
}

func toolParam(t Tool, strict bool) *anthropic.BetaToolParam {
	schema := anthropic.BetaToolInputSchemaParam{ExtraFields: map[string]any{}}
	for k, v := range t.Schema {
		switch k {
		case "type":
		case "properties":
			schema.Properties = v
		case "required":
			if r, ok := v.([]string); ok {
				schema.Required = r
			}
		default:
			schema.ExtraFields[k] = v
		}
	}
	tp := &anthropic.BetaToolParam{
		Name:        t.Name,
		Description: anthropic.String(t.Description),
		InputSchema: schema,
	}
	if strict {
		tp.Strict = anthropic.Bool(true)
		tp.EagerInputStreaming = anthropic.Bool(true)
	}
	return tp
}

func messageParam(m Message) anthropic.BetaMessageParam {
	if native, ok := m.Native.(anthropic.BetaMessageParam); ok {
		return native
	}
	role := anthropic.BetaMessageParamRoleUser
	if m.Role == RoleAssistant {
		role = anthropic.BetaMessageParamRoleAssistant
	}
	out := anthropic.BetaMessageParam{Role: role}
	for _, b := range m.Content {
		switch b.Type {
		case BlockText:
			if b.Text != "" {
				out.Content = append(out.Content, anthropic.NewBetaTextBlock(b.Text))
			}
		case BlockImage:
			if b.Image != nil {
				out.Content = append(out.Content, anthropic.NewBetaImageBlock(anthropic.BetaBase64ImageSourceParam{
					Data:      base64.StdEncoding.EncodeToString(b.Image.Data),
					MediaType: anthropic.BetaBase64ImageSourceMediaType(b.Image.MediaType),
				}))
			}
		case BlockToolUse:
			out.Content = append(out.Content, anthropic.BetaContentBlockParamUnion{OfToolUse: &anthropic.BetaToolUseBlockParam{
				ID: b.ToolUseID, Name: b.ToolName, Input: validJSONOrEmpty(b.Input),
			}})
		case BlockToolResult:
			out.Content = append(out.Content, anthropic.NewBetaToolResultBlock(b.ToolUseID, b.Text, b.IsError))
		}
	}
	return out
}

func validJSONOrEmpty(raw json.RawMessage) json.RawMessage {
	t := bytes.TrimSpace(raw)
	if len(t) == 0 || t[0] != '{' || !json.Valid(t) {
		return json.RawMessage(`{}`)
	}
	return t
}

// toResponse extracts text and tool calls and builds the verbatim history
// form of the assistant turn.
func toResponse(msg anthropic.BetaMessage) Response {
	r := Response{StopReason: string(msg.StopReason), Model: string(msg.Model)}
	var neutral []Block
	for _, c := range msg.Content {
		switch b := c.AsAny().(type) {
		case anthropic.BetaTextBlock:
			r.Text += b.Text
			neutral = append(neutral, Block{Type: BlockText, Text: b.Text})
		case anthropic.BetaToolUseBlock:
			in := append(json.RawMessage(nil), c.Input...)
			r.ToolCalls = append(r.ToolCalls, ToolCall{ID: b.ID, Name: b.Name, Input: in})
			neutral = append(neutral, Block{Type: BlockToolUse, ToolUseID: b.ID, ToolName: b.Name, Input: in})
		}
	}
	r.Message = Message{Role: RoleAssistant, Content: neutral, Native: historyParam(msg)}
	return r
}

// historyParam is the assistant turn as it must be echoed back:
//   - thinking blocks round-trip unchanged (tool-use turns on thinking models);
//   - after a mid-output server-side fallback, thinking / redacted_thinking /
//     tool_use blocks before the last `fallback` block are omitted, and the
//     fallback block stays where it appeared (model-migration guide);
//   - tool_use inputs that are not valid JSON (possible with eager input
//     streaming) are replaced by {} so the next request stays well-formed; the
//     tool_result tells the model its input was rejected.
func historyParam(msg anthropic.BetaMessage) anthropic.BetaMessageParam {
	lastFallback := -1
	for i, c := range msg.Content {
		if c.Type == "fallback" {
			lastFallback = i
		}
	}
	p := anthropic.BetaMessageParam{Role: anthropic.BetaMessageParamRoleAssistant}
	for i, c := range msg.Content {
		if i < lastFallback {
			switch c.Type {
			case "thinking", "redacted_thinking", "tool_use", "server_tool_use":
				continue
			}
		}
		bp := c.ToParam()
		if bp.OfToolUse != nil {
			bp.OfToolUse.Input = validJSONOrEmpty(json.RawMessage(c.Input))
		}
		p.Content = append(p.Content, bp)
	}
	return p
}

// mapAnthropicError converts SDK errors into user-safe provider errors. The
// upstream body and request are never included.
func mapAnthropicError(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	var apiErr *anthropic.Error
	if errors.As(err, &apiErr) {
		st := apiErr.StatusCode
		detail := upstreamDetail(apiErr.RawJSON())
		low := strings.ToLower(detail)
		switch {
		case strings.Contains(low, "credit balance") || strings.Contains(low, "billing"):
			return &Error{Code: "ai_no_credit", Message: "the AI account has no credit left", Status: st, Detail: detail, Err: err}
		case st == http.StatusNotFound && strings.Contains(low, "model"):
			return &Error{Code: "ai_model_unknown", Message: "the AI provider does not know the chosen model", Status: st, Detail: detail, Err: err}
		case st == http.StatusUnauthorized || st == http.StatusForbidden:
			return &Error{Code: "ai_auth_failed", Message: "the AI provider rejected the API key", Status: st, Err: err}
		case st == http.StatusTooManyRequests:
			return &Error{Code: "ai_rate_limited", Message: "the AI provider is rate limiting requests; try again shortly", Status: st, Err: err}
		case st == http.StatusBadRequest || st == http.StatusNotFound || st == http.StatusRequestEntityTooLarge:
			return &Error{Code: "ai_bad_request", Message: "the AI provider rejected the request", Status: st, Detail: detail, Err: err}
		case st >= 500:
			return &Error{Code: "ai_unavailable", Message: "the AI provider is unavailable; try again shortly", Status: st, Err: err}
		}
		return &Error{Code: "ai_error", Message: "the AI provider returned an error", Status: st, Err: err}
	}
	return &Error{Code: "ai_unavailable", Message: "could not reach the AI provider", Err: err}
}

// upstreamDetail reads "type: message" from an Anthropic error body, capped
// at 300 bytes. Error bodies carry no key or request content.
func upstreamDetail(raw string) string {
	var body struct {
		Error struct {
			Type    string `json:"type"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if json.Unmarshal([]byte(raw), &body) != nil || body.Error.Type == "" {
		return ""
	}
	d := body.Error.Type + ": " + body.Error.Message
	if len(d) > 300 {
		d = d[:300]
	}
	return d
}
