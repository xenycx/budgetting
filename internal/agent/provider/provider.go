// Package provider is the LLM adapter layer of the agent: a small,
// provider-neutral model of one streamed model turn (system prompt, history,
// user content with images, tool definitions in; text deltas, tool calls and a
// stop reason out) plus two implementations: Anthropic (official Go SDK) and a
// deterministic offline Fake.
package provider

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
)

// Role of a message in the conversation.
type Role string

const (
	RoleUser      Role = "user"
	RoleAssistant Role = "assistant"
)

// BlockType is the kind of a content block.
type BlockType string

const (
	BlockText       BlockType = "text"
	BlockImage      BlockType = "image"
	BlockToolUse    BlockType = "tool_use"
	BlockToolResult BlockType = "tool_result"
)

// Stop reasons (Anthropic's vocabulary; other providers map onto it).
const (
	StopEndTurn   = "end_turn"
	StopToolUse   = "tool_use"
	StopMaxTokens = "max_tokens"
	StopRefusal   = "refusal"
)

// Image is a validated image attachment. Data is the raw bytes (never logged).
type Image struct {
	MediaType string // image/jpeg | image/png | image/webp | image/gif
	Data      []byte
}

// String never prints the image bytes.
func (i Image) String() string { return fmt.Sprintf("Image{%s, %d bytes}", i.MediaType, len(i.Data)) }

// GoString never prints the image bytes.
func (i Image) GoString() string { return i.String() }

// Block is one content block.
type Block struct {
	Type BlockType
	Text string // text, or tool_result content

	Image *Image // image

	ToolUseID string          // tool_use id / tool_result tool_use_id
	ToolName  string          // tool_use
	Input     json.RawMessage // tool_use input
	IsError   bool            // tool_result
}

// Message is one conversation turn.
type Message struct {
	Role    Role
	Content []Block
	// Native is the provider's own verbatim form of an assistant turn it
	// produced (e.g. thinking blocks that must be sent back unchanged). An
	// adapter re-sends Native when it recognises its type and falls back to
	// Content otherwise.
	Native any
}

// Text returns a user/assistant text message.
func Text(role Role, s string) Message {
	return Message{Role: role, Content: []Block{{Type: BlockText, Text: s}}}
}

// Tool is a tool definition. Schema is the full JSON Schema object of the
// input (type, properties, required, additionalProperties).
type Tool struct {
	Name        string
	Description string
	Schema      map[string]any
}

// Request is one model turn.
type Request struct {
	// System is the stable system prompt (cacheable; must not vary per request).
	System string
	// Context is volatile system text (current date, reply language), sent
	// after the cache breakpoint.
	Context   string
	Messages  []Message
	Tools     []Tool
	MaxTokens int64
}

// ToolCall is a tool_use block requested by the model. Input is the raw JSON
// the model produced; callers must validate it.
type ToolCall struct {
	ID    string
	Name  string
	Input json.RawMessage
}

// Response is the result of one streamed model turn.
type Response struct {
	Message    Message // assistant turn to append to the history
	Text       string
	ToolCalls  []ToolCall
	StopReason string
	Model      string
}

// Provider streams one model turn. onText receives text deltas as they
// arrive (it may be nil).
type Provider interface {
	Name() string
	Stream(ctx context.Context, req Request, onText func(string)) (Response, error)
}

// Error is a provider failure safe to show to the user (no secrets, no
// upstream bodies).
type Error struct {
	Code    string // ai_auth_failed | ai_rate_limited | ai_unavailable | ai_bad_request | ai_no_credit | ai_model_unknown | ai_error
	Message string
	// Detail is the provider's own error type and message (never the key or
	// the request), for the server log only.
	Detail string
	Status int // upstream HTTP status when known
	Err    error
}

func (e *Error) Error() string { return e.Code + ": " + e.Message }
func (e *Error) Unwrap() error { return e.Err }

// ErrNotConfigured means the provider has no API key.
var ErrNotConfigured = errors.New("provider: AI provider not configured")
