// Package setup implements the /setup wizard API (PLAN.md §1 Setup & admin
// gate): public setup status, live verification of Google OAuth and AI
// credentials, sealed credential storage (only while no ADMIN exists) and the
// household preferences of step 3.
package setup

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"budgetting/internal/auth"
	"budgetting/internal/config"
	"budgetting/internal/core"
	"budgetting/internal/db/dbq"
	"budgetting/internal/httpapi"
	"budgetting/internal/money"
	"budgetting/internal/settings"
)

// AI providers accepted by the wizard.
const (
	ProviderAnthropic = "anthropic"
	ProviderFake      = "fake"
)

const googleIDSuffix = ".apps.googleusercontent.com"

// Service is the setup module. It implements httpapi.Module.
type Service struct {
	cfg      *config.Config
	pool     *pgxpool.Pool
	state    *auth.SetupState
	settings *settings.Store
	env      settings.Env
	log      *slog.Logger
	google   GoogleVerifier
	ai       AIVerifier
	clock    core.Clock
}

// Option customises the Service (tests).
type Option func(*Service)

// WithGoogleVerifier replaces the Google credential probe.
func WithGoogleVerifier(v GoogleVerifier) Option { return func(s *Service) { s.google = v } }

// WithAIVerifier replaces the AI key probe.
func WithAIVerifier(v AIVerifier) Option { return func(s *Service) { s.ai = v } }

// WithClock replaces the clock.
func WithClock(c core.Clock) Option { return func(s *Service) { s.clock = c } }

// New builds the setup service. log may be nil.
func New(cfg *config.Config, pool *pgxpool.Pool, authSvc *auth.Service, store *settings.Store, log *slog.Logger, opts ...Option) *Service {
	if log == nil {
		log = slog.Default()
	}
	s := &Service{
		cfg: cfg, pool: pool, state: authSvc.Setup(), settings: store, env: settings.EnvFromConfig(cfg), log: log,
		google: NewGoogleVerifier(), ai: NewAIVerifier(), clock: core.SystemClock{},
	}
	for _, o := range opts {
		o(s)
	}
	return s
}

// Register mounts the routes. r.Setup is /api/setup and answers 409
// setup_complete once an ADMIN exists.
func (s *Service) Register(r *httpapi.Routes) {
	r.Public.GET("/setup/status", s.status)
	r.Setup.POST("/verify/google", s.verifyGoogle)
	r.Setup.POST("/verify/ai", s.verifyAI)
	r.Setup.POST("/credentials", s.saveCredentials)
	r.Member.GET("/household", s.getHousehold)
	r.Admin.PUT("/household", s.putHousehold)
	// AI key after setup (the /api/setup/* writes close once an ADMIN exists).
	r.Admin.GET("/settings/ai", s.getAISettings)
	r.Admin.POST("/settings/ai/verify", s.verifyAI)
	r.Admin.POST("/settings/ai/models", s.listAIModels)
	r.Admin.PUT("/settings/ai", s.putAISettings)
}

// ── status ────────────────────────────────────────────────────────────────

// Status is the body of GET /api/setup/status. It never carries secrets.
type Status struct {
	NeedsSetup          bool         `json:"needs_setup"`
	Google              GoogleStatus `json:"google"`
	AI                  AIStatus     `json:"ai"`
	HouseholdConfigured bool         `json:"household_configured"`
	FakeGoogle          bool         `json:"fake_google"`
}

type GoogleStatus struct {
	Configured         bool            `json:"configured"`
	Source             settings.Source `json:"source"`
	ClientIDSource     settings.Source `json:"client_id_source"`
	ClientSecretSource settings.Source `json:"client_secret_source"`
	RedirectURI        string          `json:"redirect_uri"`
}

type AIStatus struct {
	Configured     bool            `json:"configured"`
	Provider       string          `json:"provider"`
	Source         settings.Source `json:"source"`
	ProviderSource settings.Source `json:"provider_source"`
	APIKeySource   settings.Source `json:"api_key_source"`
	Model          string          `json:"model"`
}

// Status computes the current setup status.
func (s *Service) Status(ctx context.Context) (Status, error) {
	needs, err := s.state.NeedsSetup(ctx)
	if err != nil {
		return Status{}, err
	}
	eff, err := s.settings.Effective(ctx)
	if err != nil {
		return Status{}, err
	}
	st := Status{NeedsSetup: needs, FakeGoogle: s.cfg.GoogleFake}
	st.Google = GoogleStatus{
		Configured:         eff.GoogleConfigured(),
		ClientIDSource:     eff.GoogleClientID.Source,
		ClientSecretSource: eff.GoogleClientSecret.Source,
		RedirectURI:        s.cfg.GoogleRedirectURL,
	}
	switch {
	case eff.GoogleClientSecret.Set:
		st.Google.Source = eff.GoogleClientSecret.Source
	default:
		st.Google.Source = eff.GoogleClientID.Source
	}
	st.AI = AIStatus{
		Configured:     eff.AIConfigured(),
		Provider:       eff.AIProvider.Value,
		ProviderSource: eff.AIProvider.Source,
		APIKeySource:   eff.AIAPIKey.Source,
		Model:          eff.AIModel.Value,
	}
	if eff.AIAPIKey.Set {
		st.AI.Source = eff.AIAPIKey.Source
	} else if eff.AIProvider.Value == ProviderFake {
		st.AI.Source = eff.AIProvider.Source
	}
	hh, err := dbq.New(s.pool).GetHousehold(ctx)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return Status{}, err
	}
	st.HouseholdConfigured = err == nil && hh.SetupCompletedAt != nil
	return st, nil
}

func (s *Service) status(c *gin.Context) {
	st, err := s.Status(c.Request.Context())
	if err != nil {
		httpapi.Fail(c, err)
		return
	}
	c.Header("Cache-Control", "no-store")
	httpapi.OK(c, st)
}

// ── verification ──────────────────────────────────────────────────────────

// FieldStatus is the verification result of one input field.
type FieldStatus struct {
	OK      bool   `json:"ok"`
	Message string `json:"message"`
}

// GoogleVerifyResult is the body of POST /api/setup/verify/google.
type GoogleVerifyResult struct {
	OK          bool                   `json:"ok"`
	Fields      map[string]FieldStatus `json:"fields"`
	RedirectURI string                 `json:"redirect_uri"`
}

// AIVerifyResult is the body of POST /api/setup/verify/ai.
type AIVerifyResult struct {
	OK       bool                   `json:"ok"`
	Provider string                 `json:"provider"`
	Fields   map[string]FieldStatus `json:"fields"`
}

// decodeStrict decodes a JSON object rejecting unknown fields and trailing data.
func decodeStrict(c *gin.Context, dst any) bool {
	dec := json.NewDecoder(http.MaxBytesReader(c.Writer, c.Request.Body, 64<<10))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		httpapi.Fail(c, httpapi.Validation(map[string]string{"body": jsonErr(err)}))
		return false
	}
	if dec.More() {
		httpapi.Fail(c, httpapi.Validation(map[string]string{"body": "unexpected data after JSON object"}))
		return false
	}
	return true
}

// jsonErr turns decoder errors into short messages that never echo values.
func jsonErr(err error) string {
	var ute *json.UnmarshalTypeError
	var se *json.SyntaxError
	switch {
	case errors.As(err, &ute):
		return fmt.Sprintf("field %q has the wrong type", ute.Field)
	case errors.As(err, &se):
		return "malformed JSON"
	case strings.HasPrefix(err.Error(), "json: unknown field "):
		return "unknown field " + strings.TrimPrefix(err.Error(), "json: unknown field ")
	default:
		return "invalid JSON body"
	}
}

func checkClientID(id string) (FieldStatus, bool) {
	switch {
	case id == "":
		return FieldStatus{Message: "required"}, false
	case strings.ContainsAny(id, " \t\r\n") || !strings.HasSuffix(id, googleIDSuffix) || len(id) <= len(googleIDSuffix) || len(id) > 256:
		return FieldStatus{Message: "must look like …" + googleIDSuffix}, false
	}
	return FieldStatus{OK: true, Message: "format ok"}, true
}

func checkSecret(sec string) (FieldStatus, bool) {
	switch {
	case sec == "":
		return FieldStatus{Message: "required"}, false
	case strings.ContainsAny(sec, " \t\r\n") || len(sec) > 512:
		return FieldStatus{Message: "contains whitespace or is too long"}, false
	}
	return FieldStatus{OK: true}, true
}

type googleCreds struct {
	ClientID     string `json:"client_id"`
	ClientSecret string `json:"client_secret"`
}

func (s *Service) verifyGoogle(c *gin.Context) {
	var in googleCreds
	if !decodeStrict(c, &in) {
		return
	}
	ctx := c.Request.Context()
	id, sec := strings.TrimSpace(in.ClientID), strings.TrimSpace(in.ClientSecret)
	// Empty fields fall back to what is already configured (env or saved),
	// so values coming from .env can be checked without being sent.
	if id == "" || sec == "" {
		eff, err := s.settings.Effective(ctx)
		if err != nil {
			httpapi.Fail(c, err)
			return
		}
		if id == "" {
			id = eff.GoogleClientID.Value
		}
		if sec == "" {
			sec = eff.GoogleClientSecret.Value.Reveal()
		}
	}
	res, err := s.VerifyGoogle(ctx, id, sec)
	if err != nil {
		httpapi.Fail(c, err)
		return
	}
	httpapi.OK(c, res)
}

// VerifyGoogle checks the client id format and probes Google's token endpoint
// with a dummy code: invalid_grant means the client authenticated.
func (s *Service) VerifyGoogle(ctx context.Context, id, sec string) (GoogleVerifyResult, error) {
	res := GoogleVerifyResult{Fields: map[string]FieldStatus{}, RedirectURI: s.cfg.GoogleRedirectURL}
	idSt, idOK := checkClientID(id)
	secSt, secOK := checkSecret(sec)
	res.Fields["client_id"], res.Fields["client_secret"] = idSt, secSt
	if !idOK || !secOK {
		if idOK {
			res.Fields["client_id"] = FieldStatus{OK: true, Message: "format ok; not verified until the secret is valid"}
		}
		if !idOK && secOK {
			res.Fields["client_secret"] = FieldStatus{Message: "not verified: fix the client ID first"}
		}
		return res, nil
	}
	p, err := s.google.Probe(ctx, id, sec, s.cfg.GoogleRedirectURL)
	if err != nil {
		s.log.Warn("google credential probe failed", "err", err)
		return res, httpapi.NewError(http.StatusBadGateway, httpapi.CodeUpstream, "could not reach Google to verify the credentials")
	}
	desc := strings.ToLower(p.Description)
	switch {
	case p.Error == "redirect_uri_mismatch":
		res.Fields["client_id"] = FieldStatus{Message: "Google rejected the redirect URI: add " + s.cfg.GoogleRedirectURL + " to the client's Authorized redirect URIs"}
		res.Fields["client_secret"] = FieldStatus{Message: "not verified: fix the redirect URI first"}
	case p.Error == "invalid_grant" || (p.Status == http.StatusOK && p.Error == ""):
		res.OK = true
		res.Fields["client_id"] = FieldStatus{OK: true, Message: "valid"}
		res.Fields["client_secret"] = FieldStatus{OK: true, Message: "accepted"}
	case p.Error == "invalid_client" && strings.Contains(desc, "not found"):
		res.Fields["client_id"] = FieldStatus{Message: "Google does not know this OAuth client"}
		res.Fields["client_secret"] = FieldStatus{Message: "not verified: fix the client ID first"}
	case p.Error == "invalid_client" && desc == "unauthorized":
		res.Fields["client_id"] = FieldStatus{OK: true, Message: "valid"}
		res.Fields["client_secret"] = FieldStatus{Message: "rejected by Google"}
	case p.Error == "invalid_client":
		res.Fields["client_id"] = FieldStatus{Message: "rejected by Google (check the client ID and secret)"}
		res.Fields["client_secret"] = FieldStatus{Message: "rejected by Google (check the client ID and secret)"}
	case p.Error == "unauthorized_client":
		msg := "this OAuth client may not use the authorization-code flow; create a \"Web application\" client"
		res.Fields["client_id"] = FieldStatus{Message: msg}
		res.Fields["client_secret"] = FieldStatus{Message: "not verified"}
	default:
		s.log.Warn("unexpected google probe answer", "status", p.Status, "error", p.Error)
		return res, httpapi.NewError(http.StatusBadGateway, httpapi.CodeUpstream, "unexpected answer from Google while verifying the credentials")
	}
	return res, nil
}

type aiCreds struct {
	Provider string `json:"provider"`
	APIKey   string `json:"api_key"`
}

func (s *Service) verifyAI(c *gin.Context) {
	var in aiCreds
	if !decodeStrict(c, &in) {
		return
	}
	ctx := c.Request.Context()
	provider := strings.TrimSpace(in.Provider)
	if provider == "" {
		provider = ProviderAnthropic
	}
	key := strings.TrimSpace(in.APIKey)
	if key == "" && provider == ProviderAnthropic {
		eff, err := s.settings.Effective(ctx)
		if err != nil {
			httpapi.Fail(c, err)
			return
		}
		key = eff.AIAPIKey.Value.Reveal()
	}
	res, err := s.VerifyAI(ctx, provider, key)
	if err != nil {
		httpapi.Fail(c, err)
		return
	}
	httpapi.OK(c, res)
}

// listAIModels is POST /api/settings/ai/models {"api_key"?}: the models the
// typed key (or, without one, the stored key) may use, newest first. A
// verifier without model listing, or the fake provider, gives an empty list.
func (s *Service) listAIModels(c *gin.Context) {
	var in struct {
		APIKey string `json:"api_key"`
	}
	if !decodeStrict(c, &in) {
		return
	}
	ctx := c.Request.Context()
	key := strings.TrimSpace(in.APIKey)
	if key == "" {
		eff, err := s.settings.Effective(ctx)
		if err != nil {
			httpapi.Fail(c, err)
			return
		}
		key = eff.AIAPIKey.Value.Reveal()
	}
	c.Header("Cache-Control", "no-store")
	lister, ok := s.ai.(AIModelLister)
	if !ok || key == "" {
		httpapi.OK(c, gin.H{"items": []AIModel{}})
		return
	}
	if strings.ContainsAny(key, " \t\r\n") || len(key) > 512 {
		httpapi.Fail(c, httpapi.Validation(map[string]string{"api_key": "contains whitespace or is too long"}))
		return
	}
	models, status, err := lister.ListAnthropicModels(ctx, key)
	if err != nil {
		s.log.Warn("anthropic model list failed", "err", err)
		httpapi.Fail(c, httpapi.NewError(http.StatusBadGateway, httpapi.CodeUpstream, "could not reach Anthropic to list models"))
		return
	}
	switch status {
	case http.StatusOK:
	case http.StatusUnauthorized, http.StatusForbidden:
		httpapi.Fail(c, httpapi.Validation(map[string]string{"api_key": "invalid API key"}))
		return
	default:
		httpapi.Fail(c, httpapi.NewError(http.StatusBadGateway, httpapi.CodeUpstream, fmt.Sprintf("Anthropic answered with status %d; try again later", status)))
		return
	}
	if models == nil {
		models = []AIModel{}
	}
	httpapi.OK(c, gin.H{"items": models})
}

// VerifyAI probes the provider with the key (anthropic: GET /v1/models).
func (s *Service) VerifyAI(ctx context.Context, provider, key string) (AIVerifyResult, error) {
	res := AIVerifyResult{Provider: provider, Fields: map[string]FieldStatus{}}
	switch provider {
	case ProviderFake:
		res.OK = true
		res.Fields["api_key"] = FieldStatus{OK: true, Message: "not needed for the fake provider"}
		return res, nil
	case ProviderAnthropic:
	default:
		return res, httpapi.Validation(map[string]string{"provider": "must be anthropic or fake"})
	}
	if key == "" {
		res.Fields["api_key"] = FieldStatus{Message: "required"}
		return res, nil
	}
	if strings.ContainsAny(key, " \t\r\n") || len(key) > 512 {
		res.Fields["api_key"] = FieldStatus{Message: "contains whitespace or is too long"}
		return res, nil
	}
	status, err := s.ai.ProbeAnthropic(ctx, key)
	if err != nil {
		s.log.Warn("anthropic key probe failed", "err", err)
		return res, httpapi.NewError(http.StatusBadGateway, httpapi.CodeUpstream, "could not reach Anthropic to verify the key")
	}
	switch status {
	case http.StatusOK:
		res.OK = true
		res.Fields["api_key"] = FieldStatus{OK: true, Message: "valid"}
	case http.StatusUnauthorized:
		res.Fields["api_key"] = FieldStatus{Message: "invalid API key"}
	case http.StatusForbidden:
		res.Fields["api_key"] = FieldStatus{Message: "key is not permitted to use the API"}
	default:
		s.log.Warn("unexpected anthropic probe status", "status", status)
		return res, httpapi.NewError(http.StatusBadGateway, httpapi.CodeUpstream, fmt.Sprintf("Anthropic answered with status %d; try again later", status))
	}
	return res, nil
}

// ── credentials ───────────────────────────────────────────────────────────

type credentialsReq struct {
	Google *struct {
		ClientID     *string `json:"client_id"`
		ClientSecret *string `json:"client_secret"`
	} `json:"google"`
	AI *aiSettingsReq `json:"ai"`
}

// aiSettingsReq is the AI half of POST /api/setup/credentials and the body of
// PUT /api/settings/ai.
type aiSettingsReq struct {
	Provider *string `json:"provider"`
	APIKey   *string `json:"api_key"`
	Model    *string `json:"model"`
}

type settingWrite struct {
	key    string
	value  string
	delete bool
}

func given(p *string) bool { return p != nil && strings.TrimSpace(*p) != "" }
func val(p *string) string {
	if p == nil {
		return ""
	}
	return strings.TrimSpace(*p)
}

// planCredentials validates the request and returns the writes. Values that
// the environment provides are refused with 409.
func (s *Service) planCredentials(in credentialsReq) ([]settingWrite, error) {
	if in.Google == nil && in.AI == nil {
		return nil, httpapi.Validation(map[string]string{"body": "nothing to save: send google and/or ai"})
	}
	fields := map[string]string{}
	var conflicts []string
	var writes []settingWrite

	if g := in.Google; g != nil {
		if s.env.GoogleClientID != "" {
			if given(g.ClientID) {
				conflicts = append(conflicts, "google.client_id (GOOGLE_CLIENT_ID)")
			}
		} else if st, ok := checkClientID(val(g.ClientID)); !ok {
			fields["google.client_id"] = st.Message
		} else {
			writes = append(writes, settingWrite{key: settings.KeyGoogleClientID, value: val(g.ClientID)})
		}
		if s.env.GoogleClientSecret != "" {
			if given(g.ClientSecret) {
				conflicts = append(conflicts, "google.client_secret (GOOGLE_CLIENT_SECRET)")
			}
		} else if st, ok := checkSecret(val(g.ClientSecret)); !ok {
			fields["google.client_secret"] = st.Message
		} else {
			writes = append(writes, settingWrite{key: settings.KeyGoogleClientSecret, value: val(g.ClientSecret)})
		}
	}

	if in.AI != nil {
		writes = append(writes, s.planAI(in.AI, "ai.", false, fields, &conflicts)...)
	}

	if len(conflicts) > 0 {
		return nil, httpapi.NewError(http.StatusConflict, httpapi.CodeConflict,
			"these values come from the environment (.env) and cannot be changed here: "+strings.Join(conflicts, ", "))
	}
	if len(fields) > 0 {
		return nil, httpapi.Validation(fields)
	}
	return writes, nil
}

// planAI validates the AI settings. Field errors and conflict labels are keyed
// prefix+name (setup uses "ai.", the settings page none). With keepKey (a key
// is already configured) an omitted or empty api_key for anthropic keeps the
// stored key instead of being required.
func (s *Service) planAI(a *aiSettingsReq, prefix string, keepKey bool, fields map[string]string, conflicts *[]string) []settingWrite {
	var writes []settingWrite
	provider := val(a.Provider)
	switch {
	case s.env.AIProvider != "":
		if provider != "" {
			*conflicts = append(*conflicts, prefix+"provider (AI_PROVIDER)")
		}
		provider = s.env.AIProvider
	case provider == ProviderAnthropic || provider == ProviderFake:
		writes = append(writes, settingWrite{key: settings.KeyAIProvider, value: provider})
	case provider == "":
		fields[prefix+"provider"] = "required"
	default:
		fields[prefix+"provider"] = "must be anthropic or fake"
	}
	switch {
	case s.env.AIAPIKey != "":
		if given(a.APIKey) {
			*conflicts = append(*conflicts, prefix+"api_key (AI_API_KEY)")
		}
	case provider == ProviderFake:
		writes = append(writes, settingWrite{key: settings.KeyAIAPIKey, delete: true})
	case provider == ProviderAnthropic:
		k := val(a.APIKey)
		switch {
		case k == "" && keepKey:
			// keep the configured key: no write, no re-verification
		case k == "":
			fields[prefix+"api_key"] = "required"
		case strings.ContainsAny(k, " \t\r\n") || len(k) > 512:
			fields[prefix+"api_key"] = "contains whitespace or is too long"
		default:
			writes = append(writes, settingWrite{key: settings.KeyAIAPIKey, value: k})
		}
	}
	if a.Model != nil {
		m := val(a.Model)
		switch {
		case s.env.AIModel != "":
			if m != "" {
				*conflicts = append(*conflicts, prefix+"model (AI_MODEL)")
			}
		case len(m) > 128 || strings.ContainsAny(m, " \t\r\n"):
			fields[prefix+"model"] = "invalid model id"
		case m == "":
			writes = append(writes, settingWrite{key: settings.KeyAIModel, delete: true})
		default:
			writes = append(writes, settingWrite{key: settings.KeyAIModel, value: m})
		}
	}
	return writes
}

// applyWrites stores (sealed) or deletes the planned settings in one
// transaction and audits the key names only, never values.
func (s *Service) applyWrites(ctx context.Context, writes []settingWrite, userID *uuid.UUID, action string) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		st := s.settings.WithTx(tx)
		var saved, deleted []string
		for _, w := range writes {
			if w.delete {
				if err := st.Delete(ctx, w.key); err != nil {
					return err
				}
				deleted = append(deleted, w.key)
				continue
			}
			if err := st.Put(ctx, w.key, w.value); err != nil {
				return err
			}
			saved = append(saved, w.key)
		}
		after, _ := json.Marshal(map[string][]string{"saved": saved, "deleted": deleted}) // key names only, never values
		return dbq.New(tx).InsertAudit(ctx, dbq.InsertAuditParams{
			UserID: userID, Actor: "user", Action: action, Entity: "app_settings", After: after,
		})
	})
}

func (s *Service) saveCredentials(c *gin.Context) {
	var in credentialsReq
	if !decodeStrict(c, &in) {
		return
	}
	writes, err := s.planCredentials(in)
	if err != nil {
		httpapi.Fail(c, err)
		return
	}
	ctx := c.Request.Context()
	if err := s.applyWrites(ctx, writes, nil, "setup.credentials"); err != nil {
		httpapi.Fail(c, err)
		return
	}
	st, err := s.Status(ctx)
	if err != nil {
		httpapi.Fail(c, err)
		return
	}
	httpapi.OK(c, st)
}

// ── AI settings (admin, after setup) ──────────────────────────────────────

// AISettings is the body of GET/PUT /api/settings/ai. It never carries the key.
type AISettings struct {
	Provider     string          `json:"provider"`
	Configured   bool            `json:"configured"`
	Source       settings.Source `json:"source"`
	Model        string          `json:"model"`
	APIKeySource settings.Source `json:"api_key_source"`
}

// AISettings reports the effective AI configuration without any secret.
func (s *Service) AISettings(ctx context.Context) (AISettings, error) {
	st, err := s.Status(ctx)
	if err != nil {
		return AISettings{}, err
	}
	return AISettings{
		Provider: st.AI.Provider, Configured: st.AI.Configured, Source: st.AI.Source,
		Model: st.AI.Model, APIKeySource: st.AI.APIKeySource,
	}, nil
}

func (s *Service) getAISettings(c *gin.Context) {
	out, err := s.AISettings(c.Request.Context())
	if err != nil {
		httpapi.Fail(c, err)
		return
	}
	c.Header("Cache-Control", "no-store")
	httpapi.OK(c, out)
}

// putAISettings validates like the AI half of POST /api/setup/credentials,
// verifies a new Anthropic key before storing it, then seals and audits.
// The agent reads settings.Effective on every message, so the new key is
// used from the next message on without a restart.
func (s *Service) putAISettings(c *gin.Context) {
	var in aiSettingsReq
	if !decodeStrict(c, &in) {
		return
	}
	ctx := c.Request.Context()
	eff, err := s.settings.Effective(ctx)
	if err != nil {
		httpapi.Fail(c, err)
		return
	}
	fields := map[string]string{}
	var conflicts []string
	writes := s.planAI(&in, "", eff.AIAPIKey.Set, fields, &conflicts)
	if len(conflicts) > 0 {
		httpapi.Fail(c, httpapi.NewError(http.StatusConflict, httpapi.CodeConflict,
			"these values come from the environment (.env) and cannot be changed here: "+strings.Join(conflicts, ", ")))
		return
	}
	if len(fields) > 0 {
		httpapi.Fail(c, httpapi.Validation(fields))
		return
	}
	if writes, err = s.dropUnchanged(ctx, writes); err != nil {
		httpapi.Fail(c, err)
		return
	}
	for _, w := range writes {
		if w.key != settings.KeyAIAPIKey || w.delete {
			continue
		}
		// Only a new Anthropic key is written; probe it outside any transaction.
		res, err := s.VerifyAI(ctx, ProviderAnthropic, w.value)
		if err != nil {
			httpapi.Fail(c, err)
			return
		}
		if !res.OK {
			httpapi.Fail(c, httpapi.Validation(map[string]string{"api_key": res.Fields["api_key"].Message}))
			return
		}
	}
	if len(writes) > 0 {
		uid := auth.MustUser(c).ID
		if err := s.applyWrites(ctx, writes, &uid, "settings.ai"); err != nil {
			httpapi.Fail(c, err)
			return
		}
	}
	out, err := s.AISettings(ctx)
	if err != nil {
		httpapi.Fail(c, err)
		return
	}
	c.Header("Cache-Control", "no-store")
	httpapi.OK(c, out)
}

// dropUnchanged removes provider/model writes that would not change the
// stored value (and deletes of keys that are not stored), so the audit lists
// only what really changed. API key writes are always kept (and verified).
func (s *Service) dropUnchanged(ctx context.Context, writes []settingWrite) ([]settingWrite, error) {
	out := writes[:0]
	for _, w := range writes {
		if w.key != settings.KeyAIAPIKey {
			cur, ok, err := s.settings.Get(ctx, w.key)
			if err != nil {
				return nil, err
			}
			if (w.delete && !ok) || (!w.delete && ok && cur == w.value) {
				continue
			}
		}
		out = append(out, w)
	}
	return out, nil
}

// ── household (step 3) ────────────────────────────────────────────────────

// Household is the body of GET/PUT /api/household.
type Household struct {
	PrimaryCurrency     string     `json:"primary_currency"`
	DefaultLocale       string     `json:"default_locale"`
	OpeningBalanceMinor int64      `json:"opening_balance_minor"`
	OpeningBalanceAt    time.Time  `json:"opening_balance_at"`
	SetupCompletedAt    *time.Time `json:"setup_completed_at"`
	Configured          bool       `json:"configured"`
	UpdatedAt           time.Time  `json:"updated_at"`
}

func toHousehold(h dbq.HouseholdSetting) Household {
	return Household{
		PrimaryCurrency: strings.TrimSpace(h.PrimaryCurrency), DefaultLocale: h.DefaultLocale,
		OpeningBalanceMinor: h.OpeningBalanceMinor, OpeningBalanceAt: h.OpeningBalanceAt,
		SetupCompletedAt: h.SetupCompletedAt, Configured: h.SetupCompletedAt != nil, UpdatedAt: h.UpdatedAt,
	}
}

func (s *Service) getHousehold(c *gin.Context) {
	h, err := dbq.New(s.pool).GetHousehold(c.Request.Context())
	if err != nil {
		httpapi.Fail(c, err)
		return
	}
	httpapi.OK(c, toHousehold(h))
}

type householdReq struct {
	PrimaryCurrency     *string `json:"primary_currency"`
	DefaultLocale       *string `json:"default_locale"`
	OpeningBalanceMinor *int64  `json:"opening_balance_minor"`
	OpeningBalanceAt    *string `json:"opening_balance_at"`
}

// maxOpeningMinor bounds the opening balance (10^13 major units).
const maxOpeningMinor = 1_000_000_000_000_000

func (s *Service) putHousehold(c *gin.Context) {
	var in householdReq
	if !decodeStrict(c, &in) {
		return
	}
	fields := map[string]string{}
	var cur money.Currency
	if in.PrimaryCurrency == nil {
		fields["primary_currency"] = "required"
	} else if v, err := money.ParseCurrency(*in.PrimaryCurrency); err != nil {
		fields["primary_currency"] = "must be GEL, USD or EUR"
	} else {
		cur = v
	}
	if in.DefaultLocale == nil {
		fields["default_locale"] = "required"
	} else if *in.DefaultLocale != "ka" && *in.DefaultLocale != "en" {
		fields["default_locale"] = "must be ka or en"
	}
	if in.OpeningBalanceMinor == nil {
		fields["opening_balance_minor"] = "required"
	} else if *in.OpeningBalanceMinor > maxOpeningMinor || *in.OpeningBalanceMinor < -maxOpeningMinor {
		fields["opening_balance_minor"] = "out of range"
	}
	var at *time.Time
	if in.OpeningBalanceAt != nil {
		t, err := time.Parse(time.RFC3339, *in.OpeningBalanceAt)
		if err != nil {
			fields["opening_balance_at"] = "must be an RFC 3339 timestamp"
		} else {
			at = &t
		}
	}
	if len(fields) > 0 {
		httpapi.Fail(c, httpapi.Validation(fields))
		return
	}

	ctx := c.Request.Context()
	p := auth.MustUser(c)
	var out dbq.HouseholdSetting
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := dbq.New(tx)
		before, err := q.GetHousehold(ctx)
		if err != nil {
			return err
		}
		when := s.clock.Now()
		switch {
		case at != nil:
			when = *at
		case before.SetupCompletedAt != nil:
			when = before.OpeningBalanceAt
		}
		out, err = q.UpdateHousehold(ctx, dbq.UpdateHouseholdParams{
			PrimaryCurrency: string(cur), DefaultLocale: *in.DefaultLocale,
			OpeningBalanceMinor: *in.OpeningBalanceMinor, OpeningBalanceAt: when,
		})
		if err != nil {
			return err
		}
		b, _ := json.Marshal(toHousehold(before))
		a, _ := json.Marshal(toHousehold(out))
		if bytes.Equal(b, a) {
			return nil
		}
		uid := p.ID
		return q.InsertAudit(ctx, dbq.InsertAuditParams{
			UserID: &uid, Actor: "user", Action: "household.update", Entity: "household_settings", Before: b, After: a,
		})
	})
	if err != nil {
		httpapi.Fail(c, err)
		return
	}
	httpapi.OK(c, toHousehold(out))
}
