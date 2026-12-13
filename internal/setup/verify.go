package setup

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// GoogleProbe is the raw answer of Google's token endpoint to a dummy
// authorization code. Error is the OAuth error code ("invalid_grant", …).
type GoogleProbe struct {
	Status      int
	Error       string
	Description string
}

// GoogleVerifier probes OAuth client credentials. Implementations must not
// log the secret.
type GoogleVerifier interface {
	Probe(ctx context.Context, clientID, clientSecret, redirectURL string) (GoogleProbe, error)
}

// AIVerifier probes an AI provider key and returns the HTTP status of an
// authenticated, read-only request.
type AIVerifier interface {
	ProbeAnthropic(ctx context.Context, apiKey string) (status int, err error)
}

// GoogleHTTPVerifier calls Google's real token endpoint.
type GoogleHTTPVerifier struct {
	TokenURL string
	Client   *http.Client
}

// NewGoogleVerifier returns the production verifier.
func NewGoogleVerifier() *GoogleHTTPVerifier {
	return &GoogleHTTPVerifier{TokenURL: "https://oauth2.googleapis.com/token", Client: &http.Client{Timeout: 10 * time.Second}}
}

// probeCode is deliberately not a real code: Google answers invalid_grant
// only after it has authenticated the client.
const probeCode = "budgetting-setup-probe"

func (v *GoogleHTTPVerifier) Probe(ctx context.Context, clientID, clientSecret, redirectURL string) (GoogleProbe, error) {
	form := url.Values{
		"grant_type":    {"authorization_code"},
		"code":          {probeCode},
		"client_id":     {clientID},
		"client_secret": {clientSecret},
		"redirect_uri":  {redirectURL},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, v.TokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return GoogleProbe{}, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	resp, err := v.Client.Do(req)
	if err != nil {
		return GoogleProbe{}, fmt.Errorf("setup: google probe: %w", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	p := GoogleProbe{Status: resp.StatusCode}
	var e struct {
		Error       string `json:"error"`
		Description string `json:"error_description"`
	}
	if json.Unmarshal(body, &e) == nil {
		p.Error, p.Description = e.Error, e.Description
	}
	return p, nil
}

// AnthropicHTTPVerifier calls GET /v1/models with the key.
type AnthropicHTTPVerifier struct {
	BaseURL string
	Client  *http.Client
}

// NewAIVerifier returns the production verifier.
func NewAIVerifier() *AnthropicHTTPVerifier {
	return &AnthropicHTTPVerifier{BaseURL: "https://api.anthropic.com", Client: &http.Client{Timeout: 10 * time.Second}}
}

func (v *AnthropicHTTPVerifier) ProbeAnthropic(ctx context.Context, apiKey string) (int, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(v.BaseURL, "/")+"/v1/models?limit=1", nil)
	if err != nil {
		return 0, err
	}
	req.Header.Set("x-api-key", apiKey)
	req.Header.Set("anthropic-version", "2023-06-01")
	resp, err := v.Client.Do(req)
	if err != nil {
		return 0, fmt.Errorf("setup: anthropic probe: %w", err)
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
	return resp.StatusCode, nil
}

// AIModel is one model the key may use, as GET /v1/models lists it.
type AIModel struct {
	ID          string `json:"id"`
	DisplayName string `json:"display_name"`
	CreatedAt   string `json:"created_at,omitempty"`
}

// AIModelLister lists the models an Anthropic key can use (newest first).
// Kept apart from AIVerifier so existing fakes keep compiling.
type AIModelLister interface {
	ListAnthropicModels(ctx context.Context, apiKey string) (models []AIModel, status int, err error)
}

func (v *AnthropicHTTPVerifier) ListAnthropicModels(ctx context.Context, apiKey string) ([]AIModel, int, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(v.BaseURL, "/")+"/v1/models?limit=1000", nil)
	if err != nil {
		return nil, 0, err
	}
	req.Header.Set("x-api-key", apiKey)
	req.Header.Set("anthropic-version", "2023-06-01")
	resp, err := v.Client.Do(req)
	if err != nil {
		return nil, 0, fmt.Errorf("setup: anthropic models: %w", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode != http.StatusOK {
		return nil, resp.StatusCode, nil
	}
	var out struct {
		Data []AIModel `json:"data"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		return nil, resp.StatusCode, fmt.Errorf("setup: anthropic models: %w", err)
	}
	return out.Data, resp.StatusCode, nil
}
