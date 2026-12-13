package googleauth

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"html/template"
	"net/http"
	"net/mail"
	"net/url"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"golang.org/x/oauth2"

	"budgetting/internal/crypto"
)

// FakeProvider is the offline identity provider used when GOOGLE_FAKE=1
// (development and e2e only; config refuses it in production). The consent
// "page" is served by this package at /auth/fake/consent; the authorization
// code carries the chosen identity plus the PKCE challenge, which Exchange
// verifies like the real token endpoint would.
type FakeProvider struct{}

// FakeAccessToken is the static access token returned by FakeProvider.TokenSource.
const FakeAccessToken = "fake-access-token"

type fakeCode struct {
	Email     string `json:"e"`
	Name      string `json:"n"`
	Challenge string `json:"c,omitempty"`
	Scope     string `json:"s,omitempty"`
}

func encodeFake(v fakeCode) string {
	b, _ := json.Marshal(v)
	return base64.RawURLEncoding.EncodeToString(b)
}

func decodeFake(s string) (fakeCode, error) {
	var v fakeCode
	b, err := base64.RawURLEncoding.DecodeString(s)
	if err != nil {
		return v, errors.New("googleauth: fake: malformed code")
	}
	if err := json.Unmarshal(b, &v); err != nil || v.Email == "" {
		return v, errors.New("googleauth: fake: malformed code")
	}
	return v, nil
}

func (FakeProvider) AuthCodeURL(c Client, state, verifier string) string {
	return "/auth/fake/consent?" + url.Values{
		"state":          {state},
		"code_challenge": {oauth2.S256ChallengeFromVerifier(verifier)},
		"scope":          {strings.Join(c.scopes(), " ")},
	}.Encode()
}

func (FakeProvider) Exchange(_ context.Context, _ Client, code, verifier string) (*oauth2.Token, error) {
	fc, err := decodeFake(code)
	if err != nil {
		return nil, err
	}
	if fc.Challenge == "" || oauth2.S256ChallengeFromVerifier(verifier) != fc.Challenge {
		return nil, errors.New("googleauth: fake: PKCE verifier mismatch")
	}
	tok := &oauth2.Token{
		AccessToken:  "fake-access." + encodeFake(fakeCode{Email: fc.Email, Name: fc.Name}),
		RefreshToken: "fake-refresh-" + crypto.RandomToken(16),
		TokenType:    "Bearer",
		Expiry:       time.Now().Add(time.Hour),
	}
	scope := fc.Scope
	if scope == "" {
		scope = strings.Join(SignInScopes, " ")
	}
	return tok.WithExtra(map[string]any{"scope": scope}), nil
}

func (FakeProvider) UserInfo(_ context.Context, _ Client, tok *oauth2.Token) (Identity, error) {
	rest, ok := strings.CutPrefix(tok.AccessToken, "fake-access.")
	if !ok {
		return Identity{}, errors.New("googleauth: fake: unknown access token")
	}
	fc, err := decodeFake(rest)
	if err != nil {
		return Identity{}, err
	}
	email := strings.ToLower(fc.Email)
	sum := sha256.Sum256([]byte(email))
	return Identity{
		Sub:           "fake-" + hex.EncodeToString(sum[:10]),
		Email:         email,
		EmailVerified: true,
		Name:          fc.Name,
	}, nil
}

func (FakeProvider) TokenSource(context.Context, Client, *oauth2.Token) oauth2.TokenSource {
	return oauth2.StaticTokenSource(&oauth2.Token{AccessToken: FakeAccessToken, TokenType: "Bearer"})
}

var fakeConsentTmpl = template.Must(template.New("consent").Parse(`<!doctype html>
<html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1">
<title>Development sign-in — fake Google provider (GOOGLE_FAKE=1)</title></head>
<body style="margin:0;min-height:100vh;display:grid;place-items:center;background:#08090C;color:#FAFAFA;font:14px/1.5 system-ui,sans-serif">
<main style="width:min(420px,92vw);padding:28px;border:1px dashed #E8B04B;border-radius:14px;background:rgba(22,24,29,.85)">
<h1 style="font-size:18px;margin:0 0 6px">Development sign-in — fake Google provider (GOOGLE_FAKE=1)</h1>
<p style="color:#A1A1AA;margin:0 0 18px">This is not Google. It exists only because GOOGLE_FAKE=1 is set and is never available in production. Enter any identity to continue.</p>
{{if .Error}}<p role="alert" style="color:#F28B82;margin:0 0 12px">{{.Error}}</p>{{end}}
<form method="post" action="/auth/fake/consent">
<input type="hidden" name="state" value="{{.State}}">
<input type="hidden" name="code_challenge" value="{{.Challenge}}">
<input type="hidden" name="scope" value="{{.Scope}}">
<p style="color:#A1A1AA;margin:0 0 12px;font-size:12px">Scopes: {{.Scope}}</p>
<label style="display:block;margin-bottom:12px">Email<br>
<input name="email" type="email" required value="{{.Email}}" autocomplete="off" style="width:100%;box-sizing:border-box;height:40px;padding:0 10px;border-radius:10px;border:1px solid rgba(255,255,255,.15);background:rgba(0,0,0,.3);color:#FAFAFA"></label>
<label style="display:block;margin-bottom:18px">Name<br>
<input name="name" type="text" value="{{.Name}}" autocomplete="off" style="width:100%;box-sizing:border-box;height:40px;padding:0 10px;border-radius:10px;border:1px solid rgba(255,255,255,.15);background:rgba(0,0,0,.3);color:#FAFAFA"></label>
<button type="submit" style="height:40px;padding:0 16px;border:0;border-radius:10px;background:#F4F4F5;color:#08090C;font-weight:600;cursor:pointer">Continue as this user</button>
<a href="/auth/google/callback?error=access_denied&amp;state={{.State}}" style="margin-left:12px;color:#A1A1AA">Cancel</a>
</form></main></body></html>`))

type fakeConsentView struct {
	State, Challenge, Scope, Email, Name, Error string
}

func (s *Service) fakeConsentPage(c *gin.Context) {
	s.renderFakeConsent(c, http.StatusOK, fakeConsentView{State: c.Query("state"), Challenge: c.Query("code_challenge"), Scope: c.Query("scope")})
}

func (s *Service) fakeConsentSubmit(c *gin.Context) {
	v := fakeConsentView{
		State:     c.PostForm("state"),
		Challenge: c.PostForm("code_challenge"),
		Scope:     c.PostForm("scope"),
		Email:     strings.ToLower(strings.TrimSpace(c.PostForm("email"))),
		Name:      strings.TrimSpace(c.PostForm("name")),
	}
	if a, err := mail.ParseAddress(v.Email); err != nil || a.Address != v.Email || a.Name != "" {
		v.Error = "Enter a valid email address."
		s.renderFakeConsent(c, http.StatusUnprocessableEntity, v)
		return
	}
	code := encodeFake(fakeCode{Email: v.Email, Name: v.Name, Challenge: v.Challenge, Scope: v.Scope})
	c.Redirect(http.StatusSeeOther, "/auth/google/callback?"+url.Values{"code": {code}, "state": {v.State}}.Encode())
}

func (s *Service) renderFakeConsent(c *gin.Context, status int, v fakeConsentView) {
	c.Header("Cache-Control", "no-store")
	c.Status(status)
	c.Header("Content-Type", "text/html; charset=utf-8")
	_ = fakeConsentTmpl.Execute(c.Writer, v)
}
