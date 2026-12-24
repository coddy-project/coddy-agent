//go:build http

package httpserver

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/llm"
)

// The SPA signs in to NeuralDeep through the hub's device flow: the browser
// and this server may run on different machines, so the CLI's loopback
// callback cannot be received here. Login attempts reuse the codex attempt
// bookkeeping (same mutex, same drain semantics).

type neuralDeepAuthStatusResponse struct {
	Connected bool   `json:"connected"`
	Masked    string `json:"masked,omitempty"`
	KeyName   string `json:"key_name,omitempty"`
	// Source names the credential requests will actually use:
	// "oauth", "api_key", "api_key_command", "env", or "none". The SPA warns
	// when an explicit key shadows a stored login.
	Source string `json:"source"`
	// Hub is where the stored login was issued (recorded in the credential
	// file); EndpointHub is the hub a sign-in for the queried api_base would
	// use. The SPA warns when they differ, since a key minted by one
	// deployment is not honored by the other.
	Hub         string `json:"hub,omitempty"`
	EndpointHub string `json:"endpoint_hub,omitempty"`
}

// neuralDeepDeviceStartRequest is the optional body of the device start: the
// endpoint picked in the settings form, which may not be saved yet.
type neuralDeepDeviceStartRequest struct {
	APIBase string  `json:"api_base"`
	Proxy   *string `json:"proxy"`
}

// neuralDeepDeviceStartBodyLimit bounds the optional JSON body.
const neuralDeepDeviceStartBodyLimit = 4 << 10

// cancelNeuralDeepAuthLogins stops every sign-in still waiting for approval.
func (s *Server) cancelNeuralDeepAuthLogins() {
	s.codexAuthMu.Lock()
	defer s.codexAuthMu.Unlock()
	for _, attempt := range s.neuralDeepAuthLogins {
		if err := attempt.stop(); err != nil {
			s.log.Warn("provider login invalidation failed during shutdown")
		}
	}
}

// cancelNeuralDeepAuthLoginsFor stops the pending sign-ins of one provider.
// A new login supersedes the previous one, and a sign-out must not leave a
// background wait that later re-stores a credential the user just removed.
func (s *Server) cancelNeuralDeepAuthLoginsFor(provider string) error {
	s.codexAuthMu.Lock()
	defer s.codexAuthMu.Unlock()
	for _, attempt := range s.neuralDeepAuthLogins {
		if attempt.ProviderName == provider {
			if err := attempt.stop(); err != nil {
				return err
			}
		}
	}
	return nil
}

func (s *Server) registerNeuralDeepAuthRoutes() {
	s.mux.HandleFunc("GET /coddy/providers/{name}/neuraldeep-auth", s.coddyProviderNeuralDeepAuthGet)
	s.mux.HandleFunc("DELETE /coddy/providers/{name}/neuraldeep-auth", s.coddyProviderNeuralDeepAuthDelete)
	s.mux.HandleFunc("POST /coddy/providers/{name}/neuraldeep-auth/device", s.coddyProviderNeuralDeepAuthDevicePost)
	s.mux.HandleFunc("GET /coddy/providers/{name}/neuraldeep-auth/device/{loginID}", s.coddyProviderNeuralDeepAuthDeviceGet)
	s.mux.HandleFunc("DELETE /coddy/providers/{name}/neuraldeep-auth/device/{loginID}", s.coddyProviderNeuralDeepAuthDeviceDelete)
}

// neuralDeepAuthStatus reports the stored login for provider; apiBase is the
// endpoint the caller is interested in (the settings form's current pick),
// falling back to the saved row so EndpointHub always names a hub.
func (s *Server) neuralDeepAuthStatus(name string, provider config.ProviderConfig, apiBase string) (neuralDeepAuthStatusResponse, error) {
	st, err := llm.InspectNeuralDeepAuth(config.NeuralDeepAuthPath(s.activeCfg().Paths.Home, name))
	if err != nil {
		return neuralDeepAuthStatusResponse{}, err
	}
	if strings.TrimSpace(apiBase) == "" {
		apiBase = provider.APIBase
	}
	resp := neuralDeepAuthStatusResponse{
		Connected:   st.Connected,
		Masked:      st.Masked,
		KeyName:     st.KeyName,
		Source:      "none",
		Hub:         st.Hub,
		EndpointHub: s.neuralDeepHubFor(apiBase),
	}
	switch {
	case strings.TrimSpace(provider.APIKey) != "":
		resp.Source = "api_key"
	case strings.TrimSpace(provider.APIKeyCommand) != "":
		resp.Source = "api_key_command"
	case strings.TrimSpace(os.Getenv(config.ProviderAPIKeyEnvVarName(name))) != "":
		resp.Source = "env"
	case st.Connected:
		resp.Source = "oauth"
	}
	return resp, nil
}

func (s *Server) coddyProviderNeuralDeepAuthGet(w http.ResponseWriter, r *http.Request) {
	name, provider, ok := s.resolveNeuralDeepAuthProvider(w, r.PathValue("name"))
	if !ok {
		return
	}
	// ?api_base= is the endpoint picked in the form. A value that names no
	// NeuralDeep endpoint counts as omitted: the answer then describes the
	// resolved row (which itself falls back to the default deployment, like
	// requests do; a row still saved as another type has no endpoint here)
	// rather than failing the status read.
	apiBase, _ := llm.NormalizeNeuralDeepAPIBase(r.URL.Query().Get("api_base"))
	resp, err := s.neuralDeepAuthStatus(name, provider, apiBase)
	if err != nil {
		writeCoddyConfigErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeCodexAuthJSON(w, http.StatusOK, resp)
}

func (s *Server) coddyProviderNeuralDeepAuthDelete(w http.ResponseWriter, r *http.Request) {
	name, provider, ok := s.resolveNeuralDeepAuthProvider(w, r.PathValue("name"))
	if !ok {
		return
	}
	if raw, present := r.URL.Query()["proxy"]; present {
		if len(raw) != 1 {
			writeCoddyConfigErr(w, http.StatusBadRequest, "proxy must occur once")
			return
		}
		if err := applySignInProxy(&provider, &raw[0]); err != nil {
			writeCoddyConfigErr(w, http.StatusBadRequest, err.Error())
			return
		}
	}
	// A background device wait finishing after the sign-out would silently
	// re-store a credential; supersede every pending attempt first.
	if err := s.cancelNeuralDeepAuthLoginsFor(name); err != nil {
		writeCoddyConfigErr(w, 500, "could not invalidate provider login")
		return
	}
	path := config.NeuralDeepAuthPath(s.activeCfg().Paths.Home, name)
	// Honest logout: ask the hub to revoke the key first, best-effort. A hub
	// that is unreachable must not keep the user locked in.
	if key, err := llm.LoadNeuralDeepKey(path); err == nil && key != "" {
		st, _ := llm.InspectNeuralDeepAuth(path)
		hub := st.Hub
		if hub == "" {
			hub = s.neuralDeepHubFor(provider.APIBase)
		}
		// The revoke goes the row's own way or not at all: a default client
		// would take the route the row's proxy setting ruled out.
		if _, err := llm.HTTPClientForProviderProxy(provider.Proxy); err == nil {
			revokeCtx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
			_ = llm.RevokeNeuralDeepKey(revokeCtx, hub, key, provider.Proxy)
			cancel()
		}
	}
	if err := llm.RemoveNeuralDeepAuth(path); err != nil {
		writeCoddyConfigErr(w, http.StatusInternalServerError, "could not remove NeuralDeep credentials")
		return
	}
	s.providerCredentialChanged(name, "neuraldeep")
	resp, err := s.neuralDeepAuthStatus(name, provider, "")
	if err != nil {
		writeCoddyConfigErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeCodexAuthJSON(w, http.StatusOK, resp)
}

func (s *Server) coddyProviderNeuralDeepAuthDevicePost(w http.ResponseWriter, r *http.Request) {
	if !requireJSONRequest(w, r) {
		return
	}
	name, provider, ok := s.resolveNeuralDeepAuthProvider(w, r.PathValue("name"))
	if !ok {
		return
	}
	var body neuralDeepDeviceStartRequest
	if err := decodeNeuralDeepDeviceStartBody(r, &body); err != nil {
		writeCoddyConfigErr(w, http.StatusBadRequest, err.Error())
		return
	}
	apiBase, err := neuralDeepDeviceStartEndpoint(body, provider)
	if err != nil {
		writeCoddyConfigErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := applySignInProxy(&provider, body.Proxy); err != nil {
		writeCoddyConfigErr(w, http.StatusBadRequest, err.Error())
		return
	}
	client, err := llm.HTTPClientForProviderProxy(provider.Proxy)
	if err != nil {
		writeCoddyConfigErr(w, http.StatusBadRequest, err.Error())
		return
	}
	hub := s.neuralDeepHubFor(apiBase)
	label := llm.NeuralDeepDeviceLabel(name)
	loginID := newCodexAuthLoginID()
	// The wait outlives this request but not the server: Drain cancels it.
	waitCtx, cancel := context.WithCancel(context.Background())
	attempt := &codexAuthLoginAttempt{ProviderName: name, Status: "pending", CreatedAt: time.Now(), cancel: cancel}
	// Keep a start cancellable by sign-out or a successful newer start without
	// superseding a working attempt until the hub response is validated.
	s.codexAuthMu.Lock()
	attempt.CreatedAt = time.Now()
	s.neuralDeepAuthLogins[loginID] = attempt
	s.codexAuthMu.Unlock()

	// The hub call answers this request, so it follows the request context,
	// but a supersede or sign-out in the meantime aborts it as well.
	startCtx, stopStart := context.WithCancel(r.Context())
	defer stopStart()
	stopOnCancel := context.AfterFunc(waitCtx, stopStart)
	defer stopOnCancel()
	login, err := llm.StartNeuralDeepDeviceLogin(startCtx, hub, client, label)
	// Read before cancel(): afterwards waitCtx is always done and a plain
	// hub failure would masquerade as a supersede.
	superseded := waitCtx.Err() != nil
	if err != nil || superseded {
		cancel()
		s.codexAuthMu.Lock()
		delete(s.neuralDeepAuthLogins, loginID)
		s.codexAuthMu.Unlock()
		if superseded {
			// Cancelled while the hub was answering, or right after it did:
			// a newer start or a sign-out owns the provider now.
			writeCoddyConfigErr(w, http.StatusConflict, "NeuralDeep sign-in superseded before the hub answered")
			return
		}
		writeCoddyConfigErr(w, http.StatusBadGateway, err.Error())
		return
	}

	// The mirror shares the backend's PUBLIC_URL. Keep the public device page
	// on the selected portal and validate both resulting URLs before polling.
	portal := llm.NeuralDeepOfficialHubFor(apiBase)
	login.VerificationURI = regionalDeviceURL(login.VerificationURI, portal)
	login.VerificationURIComplete = regionalDeviceURL(login.VerificationURIComplete, portal)
	if !validNeuralDeepVerificationTargets(login, apiBase) {
		cancel()
		s.codexAuthMu.Lock()
		delete(s.neuralDeepAuthLogins, loginID)
		s.codexAuthMu.Unlock()
		writeCoddyConfigErr(w, http.StatusBadGateway, "NeuralDeep hub returned an invalid verification URL")
		return
	}
	s.codexAuthMu.Lock()
	if waitCtx.Err() != nil {
		delete(s.neuralDeepAuthLogins, loginID)
		s.codexAuthMu.Unlock()
		cancel()
		writeCoddyConfigErr(w, http.StatusConflict, "NeuralDeep sign-in superseded before the hub answered")
		return
	}
	// A validated newer start supersedes older starts and waits. A start
	// still being validated cannot cancel an already working attempt, and an
	// older response must not cancel a newer start still in flight.
	for id, old := range s.neuralDeepAuthLogins {
		if id == loginID {
			continue
		}
		stale := time.Since(old.CreatedAt) > authLoginMaxAge
		if (old.ProviderName == name && !old.CreatedAt.After(attempt.CreatedAt)) || stale {
			if err := old.stop(); err != nil {
				delete(s.neuralDeepAuthLogins, loginID)
				s.codexAuthMu.Unlock()
				cancel()
				writeCoddyConfigErr(w, http.StatusInternalServerError, "could not invalidate provider login")
				return
			}
		}
		if stale {
			delete(s.neuralDeepAuthLogins, id)
		}
	}
	s.codexAuthMu.Unlock()

	authPath := config.NeuralDeepAuthPath(s.activeCfg().Paths.Home, name)
	s.bgWG.Add(1)
	go func() {
		defer s.bgWG.Done()
		defer cancel()
		_, err := llm.CompleteNeuralDeepDeviceLoginWith(waitCtx, hub, client, login, func(ctx context.Context, key string) error {
			return s.persistNeuralDeepLogin(ctx, attempt, authPath, key, hub, label)
		})
		if err == nil {
			return
		}
		s.codexAuthMu.Lock()
		defer s.codexAuthMu.Unlock()
		if attempt.Status == "pending" {
			attempt.Status = "failed"
			attempt.Error = err.Error()
		}
	}()

	writeCodexAuthJSON(w, http.StatusOK, codexAuthLoginResponse{
		LoginID: loginID,
		// The complete URI (pre-filled code) when the hub provides one,
		// otherwise the plain portal URI - complete is optional in RFC 8628.
		VerificationURL: login.VerificationTarget(),
		UserCode:        login.UserCode,
		Status:          "pending",
	})
}

func (s *Server) coddyProviderNeuralDeepAuthDeviceGet(w http.ResponseWriter, r *http.Request) {
	name, _, ok := s.resolveNeuralDeepAuthProvider(w, r.PathValue("name"))
	if !ok {
		return
	}
	s.codexAuthMu.Lock()
	attempt := s.neuralDeepAuthLogins[r.PathValue("loginID")]
	if attempt == nil || attempt.ProviderName != name {
		s.codexAuthMu.Unlock()
		writeCoddyConfigErr(w, http.StatusNotFound, "unknown NeuralDeep login")
		return
	}
	response := codexAuthLoginResponse{
		Status:    attempt.Status,
		Connected: attempt.Connected,
		Error:     attempt.Error,
	}
	s.codexAuthMu.Unlock()
	writeCodexAuthJSON(w, http.StatusOK, response)
}

func (s *Server) coddyProviderNeuralDeepAuthDeviceDelete(w http.ResponseWriter, r *http.Request) {
	name, _, ok := s.resolveNeuralDeepAuthProvider(w, r.PathValue("name"))
	if !ok {
		return
	}
	loginID := r.PathValue("loginID")
	s.codexAuthMu.Lock()
	attempt := s.neuralDeepAuthLogins[loginID]
	if attempt == nil || attempt.ProviderName != name {
		s.codexAuthMu.Unlock()
		writeCoddyConfigErr(w, http.StatusNotFound, "unknown NeuralDeep login")
		return
	}
	if attempt.Status == "completed" {
		s.codexAuthMu.Unlock()
		writeCoddyConfigErr(w, http.StatusConflict, "NeuralDeep login already completed; refresh the provider status")
		return
	}
	if attempt.Status != "pending" {
		s.codexAuthMu.Unlock()
		writeCoddyConfigErr(w, http.StatusNotFound, "NeuralDeep login is not pending")
		return
	}
	// The save checks this context under the same lock.
	attempt.cancel()
	delete(s.neuralDeepAuthLogins, loginID)
	s.codexAuthMu.Unlock()
	w.WriteHeader(http.StatusNoContent)
}

func regionalDeviceURL(raw, portal string) string {
	const canonical = llm.NeuralDeepHubURL + "/device"
	if raw == canonical || strings.HasPrefix(raw, canonical+"?") {
		return portal + strings.TrimPrefix(raw, llm.NeuralDeepHubURL)
	}
	return raw
}

// The issuer response is untrusted even when transport uses a stand-in hub.
func validNeuralDeepVerificationTargets(login *llm.NeuralDeepDeviceLogin, apiBase string) bool {
	expected, err := url.Parse(llm.NeuralDeepOfficialHubFor(apiBase))
	if err != nil {
		return false
	}
	for _, raw := range []string{login.VerificationURI, login.VerificationURIComplete} {
		if raw == "" {
			continue
		}
		u, err := url.Parse(raw)
		if err != nil || u.Scheme != "https" || u.User != nil || !strings.EqualFold(u.Hostname(), expected.Hostname()) || (u.Port() != "" && u.Port() != "443") || u.Opaque != "" {
			return false
		}
		if path := u.EscapedPath(); path != "/device" && path != "/app/device" {
			return false
		}
	}
	return true
}

// resolveNeuralDeepAuthProvider accepts saved neuraldeep providers, valid
// unsaved names and saved rows the settings form is switching to neuraldeep,
// so a row can sign in before the document is saved (same convention as
// codex, see resolveSignInProvider).
func (s *Server) resolveNeuralDeepAuthProvider(w http.ResponseWriter, rawName string) (string, config.ProviderConfig, bool) {
	return s.resolveSignInProvider(w, rawName, "neuraldeep")
}

// persistNeuralDeepLogin stores the key a device login minted and marks the
// attempt completed, both under the attempt lock: a sign-out or a newer login
// cancels attempts under the same lock, so the cancellation check here cannot
// be overtaken by a removal that has already happened, and a cancelled
// attempt never resurrects a credential the user just removed.
func (s *Server) persistNeuralDeepLogin(ctx context.Context, attempt *codexAuthLoginAttempt, authPath, key, hub, label string) error {
	s.codexAuthMu.Lock()
	defer s.codexAuthMu.Unlock()
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("neuraldeep auth: login cancelled before the key was stored: %w", err)
	}
	if err := llm.SaveNeuralDeepAuth(authPath, key, hub, llm.NeuralDeepClientID, label); err != nil {
		return err
	}
	attempt.Status = "completed"
	attempt.Connected = true
	// A new key is another account as far as the usage cache is concerned.
	s.providerCredentialChanged(attempt.ProviderName, "neuraldeep")
	return nil
}

// providerCredentialChanged forgets what the manager learned about a
// provider row under its previous credential, after a credential of
// providerType changed (login, logout): the cached account usage, and the
// last read of the row's model listing, so its context windows are read again
// with the new credential rather than after the hour or the retry backoff.
func (s *Server) providerCredentialChanged(name, providerType string) {
	s.dropProviderUsage(name, providerType)
	if s.mgr != nil && strings.TrimSpace(name) != "" {
		s.mgr.ForgetContextWindows(name)
	}
}

// dropProviderUsage forgets the cached account usage of a provider after a
// credential of providerType changed (login, logout), including a sticky
// rejected-key mark.
func (s *Server) dropProviderUsage(name, providerType string) {
	if s.mgr != nil && strings.TrimSpace(name) != "" && signInOwnsProviderUsage(s.activeCfg(), name, providerType) {
		s.mgr.DropProviderUsage(name)
	}
}

// signInOwnsProviderUsage reports whether a credential change of
// providerType concerns the cached usage of the row named name: it does when
// the row is saved with that type or not saved at all. A row still saved as
// another type is one the settings form is switching; the credential that
// changed is not the one its cache describes, and the usage fingerprint
// catches the new type once the row is saved.
func signInOwnsProviderUsage(c *config.Config, name, providerType string) bool {
	if c == nil {
		return true
	}
	saved := c.FindProvider(name)
	return saved == nil || saved.Type == providerType
}

// neuralDeepDeviceStartEndpoint settles which deployment a device sign-in is
// for: the api_base in the optional JSON body (the settings form's current
// pick, possibly unsaved), else the saved row. A body value outside the
// allowlist is refused up front - the hub it would resolve to is the default
// one, and a key minted there is useless on the endpoint the user picked.
func neuralDeepDeviceStartEndpoint(body neuralDeepDeviceStartRequest, provider config.ProviderConfig) (string, error) {
	if strings.TrimSpace(body.APIBase) == "" {
		return provider.APIBase, nil
	}
	base, ok := llm.NormalizeNeuralDeepAPIBase(body.APIBase)
	if !ok {
		return "", fmt.Errorf("api_base %q is not a NeuralDeep endpoint; use one of %s",
			strings.TrimSpace(body.APIBase), strings.Join(llm.NeuralDeepAPIBases(), ", "))
	}
	return base, nil
}

func decodeNeuralDeepDeviceStartBody(r *http.Request, out *neuralDeepDeviceStartRequest) error {
	if r.Body == nil {
		return nil
	}
	raw, err := io.ReadAll(io.LimitReader(r.Body, neuralDeepDeviceStartBodyLimit))
	if err != nil {
		return fmt.Errorf("read request body: %w", err)
	}
	if strings.TrimSpace(string(raw)) == "" {
		return nil
	}
	if err := json.Unmarshal(raw, out); err != nil {
		return fmt.Errorf("invalid JSON body: %w", err)
	}
	return nil
}
