package googleauth

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"golang.org/x/oauth2"
	"golang.org/x/oauth2/google"
)

// CalendarScope is the only non-identity scope the app requests. Google treats
// it as sensitive (unverified-app warning), so it is never asked at sign-in:
// users opt in via /auth/google/login?calendar=1 ("Connect Google Calendar").
const CalendarScope = "https://www.googleapis.com/auth/calendar.events"

// SignInScopes are requested at sign-in: identity only, no warning screen.
var SignInScopes = []string{"openid", "email", "profile"}

// CalendarScopes are requested when the user connects Google Calendar.
var CalendarScopes = []string{"openid", "email", "profile", CalendarScope}

// HasCalendarScope reports whether a space-separated scope string grants Calendar.
func HasCalendarScope(scopes string) bool {
	for _, sc := range strings.Fields(scopes) {
		if sc == CalendarScope {
			return true
		}
	}
	return false
}

func wantsCalendar(scopes []string) bool { return HasCalendarScope(strings.Join(scopes, " ")) }

// Client is the OAuth client configuration resolved per request (credentials
// may be saved by the setup wizard after boot). Secret must never be logged.
type Client struct {
	ID          string
	Secret      string
	RedirectURL string
	// Scopes to request; empty means SignInScopes.
	Scopes []string
}

func (c Client) scopes() []string {
	if len(c.Scopes) == 0 {
		return SignInScopes
	}
	return c.Scopes
}

// String never reveals the secret.
func (c Client) String() string { return "googleauth.Client{id:" + c.ID + "}" }

// GoString never reveals the secret.
func (c Client) GoString() string { return c.String() }

func (c Client) config(endpoint oauth2.Endpoint) *oauth2.Config {
	return &oauth2.Config{
		ClientID:     c.ID,
		ClientSecret: c.Secret,
		RedirectURL:  c.RedirectURL,
		Scopes:       c.scopes(),
		Endpoint:     endpoint,
	}
}

// Identity is the OpenID Connect userinfo of the signed-in Google account.
type Identity struct {
	Sub           string
	Email         string
	EmailVerified bool
	Name          string
	Picture       string
}

// Provider abstracts the OAuth identity provider so tests and GOOGLE_FAKE=1
// never touch the network.
type Provider interface {
	// AuthCodeURL returns the consent URL; the provider derives the PKCE S256
	// challenge from verifier.
	AuthCodeURL(c Client, state, verifier string) string
	// Exchange trades the authorization code (with the PKCE verifier) for tokens.
	Exchange(ctx context.Context, c Client, code, verifier string) (*oauth2.Token, error)
	// UserInfo fetches the identity behind an access token.
	UserInfo(ctx context.Context, c Client, tok *oauth2.Token) (Identity, error)
	// TokenSource returns a source that refreshes tok when it expires.
	TokenSource(ctx context.Context, c Client, tok *oauth2.Token) oauth2.TokenSource
}

// GoogleProvider is the real Google implementation. Endpoint, UserInfoURL and
// HTTPClient are exported so tests can point them at a local server.
type GoogleProvider struct {
	Endpoint    oauth2.Endpoint
	UserInfoURL string
	HTTPClient  *http.Client
}

// NewGoogleProvider returns the production Google provider.
func NewGoogleProvider() *GoogleProvider {
	return &GoogleProvider{
		Endpoint:    google.Endpoint,
		UserInfoURL: "https://openidconnect.googleapis.com/v1/userinfo",
		HTTPClient:  &http.Client{Timeout: 15 * time.Second},
	}
}

func (p *GoogleProvider) ctx(ctx context.Context) context.Context {
	return context.WithValue(ctx, oauth2.HTTPClient, p.HTTPClient)
}

func (p *GoogleProvider) AuthCodeURL(c Client, state, verifier string) string {
	if wantsCalendar(c.scopes()) {
		// Offline access for background sync; consent so Google re-issues a
		// refresh token; keep any scopes granted earlier.
		return c.config(p.Endpoint).AuthCodeURL(state,
			oauth2.AccessTypeOffline,
			oauth2.SetAuthURLParam("prompt", "consent"),
			oauth2.SetAuthURLParam("include_granted_scopes", "true"),
			oauth2.S256ChallengeOption(verifier),
		)
	}
	return c.config(p.Endpoint).AuthCodeURL(state,
		oauth2.SetAuthURLParam("prompt", "select_account"),
		oauth2.S256ChallengeOption(verifier),
	)
}

func (p *GoogleProvider) Exchange(ctx context.Context, c Client, code, verifier string) (*oauth2.Token, error) {
	return c.config(p.Endpoint).Exchange(p.ctx(ctx), code, oauth2.VerifierOption(verifier))
}

func (p *GoogleProvider) UserInfo(ctx context.Context, _ Client, tok *oauth2.Token) (Identity, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, p.UserInfoURL, nil)
	if err != nil {
		return Identity{}, err
	}
	tok.SetAuthHeader(req)
	resp, err := p.HTTPClient.Do(req)
	if err != nil {
		return Identity{}, fmt.Errorf("googleauth: userinfo: %w", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return Identity{}, fmt.Errorf("googleauth: userinfo: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		return Identity{}, fmt.Errorf("googleauth: userinfo: status %d", resp.StatusCode)
	}
	var u struct {
		Sub           string   `json:"sub"`
		Email         string   `json:"email"`
		EmailVerified flexBool `json:"email_verified"`
		Name          string   `json:"name"`
		Picture       string   `json:"picture"`
	}
	if err := json.Unmarshal(body, &u); err != nil {
		return Identity{}, fmt.Errorf("googleauth: userinfo: decode: %w", err)
	}
	return Identity{Sub: u.Sub, Email: u.Email, EmailVerified: bool(u.EmailVerified), Name: u.Name, Picture: u.Picture}, nil
}

func (p *GoogleProvider) TokenSource(ctx context.Context, c Client, tok *oauth2.Token) oauth2.TokenSource {
	return c.config(p.Endpoint).TokenSource(p.ctx(ctx), tok)
}

// flexBool accepts true/false and "true"/"false" (Google has used both).
type flexBool bool

func (b *flexBool) UnmarshalJSON(data []byte) error {
	s := strings.Trim(string(data), `"`)
	switch s {
	case "true":
		*b = true
	case "false", "null", "":
		*b = false
	default:
		return errors.New("googleauth: invalid boolean")
	}
	return nil
}
