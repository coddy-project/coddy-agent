//go:build http

package httpserver

import (
	"context"
	"encoding/json"
	"fmt"
	"html"
	"html/template"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/cucumber/godog"

	"github.com/EvilFreelancer/coddy-agent/internal/acp"
	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/llm"
	"github.com/EvilFreelancer/coddy-agent/internal/proxytest"
	"github.com/EvilFreelancer/coddy-agent/internal/session"
)

// neuralDeepBDDState drives features/neuraldeep_auth.feature: a stand-in hub
// (browser-callback start page, device flow, whoami/status/revoke) plus a
// stand-in OpenAI-compatible API that records the Authorization header.
type neuralDeepBDDState struct {
	home string
	// provider is the name of the row the scenario signs in; "neuraldeep"
	// unless the scenario starts from a row saved under another name.
	provider string
	hub      *httptest.Server
	// hubMirror stands in for the international deployment's hub; it mints a
	// different key so a login can be traced back to the hub that issued it.
	hubMirror *httptest.Server
	api       *httptest.Server
	// proxy is the provider row's own proxy, when the scenario names one.
	proxy   *proxytest.Proxy
	server  *Server
	ts      *httptest.Server
	loginID string

	mu       sync.Mutex
	apiAuths []string

	prevHubEnv       string
	prevBaseEnv      string
	prevKeyEnv       string
	prevOpenAIKeyEnv string
}

const neuralDeepBDDKey = "sk-bdd-tier-key"

// neuralDeepBDDMirrorKey is what the mirror hub mints; distinct from the
// default hub's key so the Then-steps can tell the two deployments apart.
const neuralDeepBDDMirrorKey = "sk-bdd-mirror-key"

// bddHubCallbackPage is the hub page the stand serves: html/template escapes
// the link in the attribute and quotes it in the script, as a real page must.
var bddHubCallbackPage = template.Must(template.New("hub").Parse(`<!doctype html><body><h2>ok</h2><a href="{{.}}">continue</a><script>location.replace({{.}})</script></body>`))

func (s *neuralDeepBDDState) reset() error {
	s.home, _ = os.MkdirTemp("", "coddy-nd-bdd-*")
	s.provider = "neuraldeep"
	s.apiAuths = nil
	s.loginID = ""

	s.hub = standInHub(neuralDeepBDDKey)

	s.api = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/models" {
			http.NotFound(w, r)
			return
		}
		s.mu.Lock()
		s.apiAuths = append(s.apiAuths, r.Header.Get("Authorization"))
		s.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprint(w, `{"data":[{"id":"qwen3.6-35b-a3b"},{"id":"gpt-oss-120b"}]}`)
	}))

	s.prevHubEnv = os.Getenv(llm.EnvNeuralDeepHubURL)
	s.prevBaseEnv = os.Getenv(llm.EnvNeuralDeepBaseURL)
	s.prevKeyEnv = os.Getenv("NEURALDEEP_API_KEY")
	s.prevOpenAIKeyEnv = os.Getenv("OPENAI_API_KEY")
	if err := os.Setenv(llm.EnvNeuralDeepHubURL, s.hub.URL); err != nil {
		return err
	}
	// A real $CODDY_HOME/.env loaded elsewhere in this process must not leak
	// an explicit key into the credential-source assertions.
	if err := os.Setenv("NEURALDEEP_API_KEY", ""); err != nil {
		return err
	}
	// The same for a row named "openai": its NAME_API_KEY is OPENAI_API_KEY.
	if err := os.Setenv("OPENAI_API_KEY", ""); err != nil {
		return err
	}
	return os.Setenv(llm.EnvNeuralDeepBaseURL, s.api.URL)
}

// standInHub serves the hub endpoints the sign-in flows touch (browser
// callback start page, device flow, whoami/status/revoke) and mints key.
func standInHub(key string) *httptest.Server {
	// The shared backend builds both links from PUBLIC_URL, even on the mirror.
	verificationHub := llm.NeuralDeepHubURL
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/cli/auth/start":
			q := r.URL.Query()
			cb := fmt.Sprintf("http://127.0.0.1:%s/cb?state=%s&key=%s",
				q.Get("port"), url.QueryEscape(q.Get("state")), url.QueryEscape(key))
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			// Production answers with an HTML page whose script (and fallback
			// link) navigate to the loopback callback; the test browser follows
			// the link exactly like a user agent executing location.replace.
			_ = bddHubCallbackPage.Execute(w, cb)
		case "/api/cli/device/start":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"device_code": "dev-bdd", "user_code": "BDDX-CODE",
				"verification_uri":          verificationHub + "/device",
				"verification_uri_complete": verificationHub + "/device?code=BDDX-CODE",
				"interval":                  0, "expires_in": 900,
			})
		case "/api/cli/device/token":
			_, _ = fmt.Fprint(w, `{"access_token":"`+key+`","token_type":"bearer","label":"coddy @ bdd"}`)
		case "/api/cli/whoami":
			if r.Header.Get("Authorization") != "Bearer "+key {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]string{"email": "bdd@example.com", "name": "bdd", "tier": "starter"})
		case "/api/cli/status":
			if r.Header.Get("Authorization") != "Bearer "+key {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"tier": "starter",
				"models": []map[string]any{
					{"id": "qwen3.6-35b-a3b", "mode": "chat", "ctx": 262144},
					{"id": "gpt-oss-120b", "mode": "chat", "ctx": 131072},
				},
			})
		case "/api/cli/revoke":
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
		default:
			http.NotFound(w, r)
		}
	}))
}

func (s *neuralDeepBDDState) close() {
	if s.ts != nil {
		s.ts.Close()
		s.ts = nil
	}
	if s.proxy != nil {
		s.proxy.Close()
		s.proxy = nil
	}
	if s.server != nil {
		s.server.Drain()
		s.server = nil
	}
	if s.hub != nil {
		s.hub.Close()
		s.hub = nil
	}
	if s.hubMirror != nil {
		s.hubMirror.Close()
		s.hubMirror = nil
	}
	if s.api != nil {
		s.api.Close()
		s.api = nil
	}
	_ = os.Setenv(llm.EnvNeuralDeepHubURL, s.prevHubEnv)
	_ = os.Setenv(llm.EnvNeuralDeepBaseURL, s.prevBaseEnv)
	_ = os.Setenv("NEURALDEEP_API_KEY", s.prevKeyEnv)
	_ = os.Setenv("OPENAI_API_KEY", s.prevOpenAIKeyEnv)
	if s.home != "" {
		_ = os.RemoveAll(s.home)
		s.home = ""
	}
}

func (s *neuralDeepBDDState) authPath() string {
	return config.NeuralDeepAuthPath(s.home, s.provider)
}

// --- @cli scenario -----------------------------------------------------------

func (s *neuralDeepBDDState) givenHubAndAPI() error {
	// reset() already stood everything up; the step exists for readability.
	if s.hub == nil || s.api == nil {
		return fmt.Errorf("stand-ins are not running")
	}
	return nil
}

func (s *neuralDeepBDDState) signInWithBrowserCallback() error {
	browse := func(authURL string) error {
		resp, err := http.Get(authURL)
		if err != nil {
			return err
		}
		body, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		m := regexp.MustCompile(`href="([^"]+)"`).FindSubmatch(body)
		if m == nil {
			return fmt.Errorf("no callback link in the hub page: %s", body)
		}
		// The page escapes the link for HTML; a browser reads it back unescaped.
		cb, err := http.Get(html.UnescapeString(string(m[1])))
		if err != nil {
			return err
		}
		_ = cb.Body.Close()
		if cb.StatusCode != http.StatusOK {
			return fmt.Errorf("callback status %d", cb.StatusCode)
		}
		return nil
	}
	errCh := make(chan error, 1)
	key, err := llm.NeuralDeepSignIn(context.Background(), s.hub.URL, s.hub.Client(), s.authPath(), func(p llm.NeuralDeepLoginPrompt) {
		go func() { errCh <- browse(p.AuthURL) }()
	})
	if err != nil {
		return err
	}
	if browseErr := <-errCh; browseErr != nil {
		return browseErr
	}
	if key != neuralDeepBDDKey {
		return fmt.Errorf("key = %q, want the hub-issued key", key)
	}
	// The CLI applies the login to config.yaml right after the greeting.
	cfg, err := config.LoadFromCLI(config.CLIPaths{Home: s.home})
	if err != nil {
		return err
	}
	_, err = llm.ApplyNeuralDeepLoginToConfig(context.Background(), cfg, "neuraldeep", s.hub.URL, "", key, s.hub.Client())
	return err
}

func (s *neuralDeepBDDState) authFileHoldsKey() error {
	key, err := llm.LoadNeuralDeepKey(s.authPath())
	if err != nil {
		return err
	}
	if key != neuralDeepBDDKey {
		return fmt.Errorf("stored key = %q, want the hub-issued key", key)
	}
	if runtime.GOOS != "windows" {
		fi, err := os.Stat(s.authPath())
		if err != nil {
			return err
		}
		if fi.Mode().Perm() != 0o600 {
			return fmt.Errorf("auth file mode = %v, want 0600", fi.Mode().Perm())
		}
	}
	return nil
}

func (s *neuralDeepBDDState) modelListUsesHubKey() error {
	if s.ts != nil {
		// @http scenario: through the running server's REST surface.
		res, err := http.Get(s.ts.URL + "/coddy/providers/" + s.provider + "/models")
		if err != nil {
			return err
		}
		defer func() { _ = res.Body.Close() }()
		var out struct {
			OK     bool `json:"ok"`
			Models []struct {
				ID string `json:"id"`
			} `json:"models"`
		}
		if err := json.NewDecoder(res.Body).Decode(&out); err != nil {
			return err
		}
		if !out.OK || len(out.Models) != 2 {
			return fmt.Errorf("model list = %+v", out)
		}
	} else {
		// @cli scenario: the same resolver the CLI and agent use.
		models, err := llm.ListModels(context.Background(), llm.ProviderInput{
			Type:     "neuraldeep",
			AuthPath: s.authPath(),
		})
		if err != nil {
			return err
		}
		if len(models) != 2 {
			return fmt.Errorf("models = %+v, want the two tier models", models)
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.apiAuths) == 0 {
		return fmt.Errorf("the API received no model-list request")
	}
	for i, got := range s.apiAuths {
		if got != "Bearer "+neuralDeepBDDKey {
			return fmt.Errorf("request %d Authorization = %q, want the hub key", i+1, got)
		}
	}
	return nil
}

func (s *neuralDeepBDDState) configGainedProviderAndModels() error {
	cfg, err := config.LoadFromCLI(config.CLIPaths{Home: s.home})
	if err != nil {
		return err
	}
	prov := cfg.FindProvider("neuraldeep")
	if prov == nil || prov.Type != "neuraldeep" {
		return fmt.Errorf("neuraldeep provider missing from config: %+v", cfg.Providers)
	}
	for _, ref := range []string{"neuraldeep/qwen3.6-35b-a3b", "neuraldeep/gpt-oss-120b"} {
		if cfg.FindModelEntry(ref) == nil {
			return fmt.Errorf("model %s missing from config", ref)
		}
	}
	if !strings.HasPrefix(cfg.Agent.Model, "neuraldeep/") {
		return fmt.Errorf("agent.model = %q, want a neuraldeep default", cfg.Agent.Model)
	}
	return nil
}

// --- @http scenario ----------------------------------------------------------

func (s *neuralDeepBDDState) startServerWithProvider() error {
	return s.startServerWith(config.ProviderConfig{Name: "neuraldeep", Type: "neuraldeep"})
}

// startServerWithOpenAIRow saves the row config.example.yaml ships: a
// provider named "openai" of type openai. The scenario then treats it the way
// Settings does when the type picker is switched to neuraldeep and nothing is
// saved yet - every call names the row, none of them carries its new type.
func (s *neuralDeepBDDState) startServerWithOpenAIRow() error {
	s.provider = "openai"
	return s.startServerWith(config.ProviderConfig{Name: "openai", Type: "openai"})
}

// saveProviderAsNeuralDeep saves what the form holds after the switch: the
// same row, now of type neuraldeep.
func (s *neuralDeepBDDState) saveProviderAsNeuralDeep() error {
	return s.editSavedProviderRow(func(row map[string]any) {
		row["type"] = "neuraldeep"
	})
}

func (s *neuralDeepBDDState) startServerWithProxiedProvider() error {
	s.proxy = proxytest.New()
	return s.startServerWith(config.ProviderConfig{Name: "neuraldeep", Type: "neuraldeep", Proxy: s.proxy.URL()})
}

func (s *neuralDeepBDDState) startServerWith(prov config.ProviderConfig) error {
	cfg := &config.Config{
		Paths:     config.Paths{Home: s.home, ConfigPath: filepath.Join(s.home, "config.yaml")},
		Providers: []config.ProviderConfig{prov},
	}
	runner := func(context.Context, *session.State, []acp.ContentBlock, acp.UpdateSender) (string, error) {
		return "", nil
	}
	dir, err := os.MkdirTemp("", "coddy-nd-bdd-sessions-*")
	if err != nil {
		return err
	}
	mgr := session.NewManager(cfg, noopSender{}, runner, slog.Default(), dir, nil)
	s.server = New(cfg, mgr, slog.Default(), filepath.Dir(dir))
	s.ts = httptest.NewServer(s.server.Handler())
	return nil
}

func (s *neuralDeepBDDState) signInReachedHubThroughProxy() error {
	carried := s.proxy.Carried()
	for _, want := range []string{"/api/cli/device/start", "/api/cli/device/token"} {
		if !slices.Contains(carried, want) {
			return fmt.Errorf("the proxy did not carry %s; it carried %v", want, carried)
		}
	}
	return nil
}

func (s *neuralDeepBDDState) signInThroughRESTDeviceFlow() error {
	return s.signInThroughRESTDeviceFlowWith("")
}

// signInThroughRESTDeviceFlowWith runs the SPA's device sign-in; apiBase is the
// optional endpoint picked in Settings before saving.
func (s *neuralDeepBDDState) signInThroughRESTDeviceFlowWith(apiBase string) error {
	var payload io.Reader
	if apiBase != "" {
		payload = strings.NewReader(`{"api_base":"` + apiBase + `"}`)
	}
	res, err := http.Post(s.ts.URL+"/coddy/providers/"+s.provider+"/neuraldeep-auth/device", "application/json", payload)
	if err != nil {
		return err
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("device start status %d", res.StatusCode)
	}
	var start struct {
		LoginID         string `json:"login_id"`
		UserCode        string `json:"user_code"`
		VerificationURL string `json:"verification_url"`
	}
	if err := json.NewDecoder(res.Body).Decode(&start); err != nil {
		return err
	}
	if start.LoginID == "" || start.UserCode == "" || start.VerificationURL == "" {
		return fmt.Errorf("incomplete device start: %+v", start)
	}
	wantHub := llm.NeuralDeepOfficialHubFor(apiBase)
	if want := wantHub + "/device?code=BDDX-CODE"; start.VerificationURL != want {
		return fmt.Errorf("verification URL = %q, want %q", start.VerificationURL, want)
	}
	s.loginID = start.LoginID

	deadline := time.Now().Add(3 * time.Second)
	for {
		poll, err := http.Get(s.ts.URL + "/coddy/providers/" + s.provider + "/neuraldeep-auth/device/" + s.loginID)
		if err != nil {
			return err
		}
		var status struct {
			Status string `json:"status"`
			Error  string `json:"error"`
		}
		if err := json.NewDecoder(poll.Body).Decode(&status); err != nil {
			_ = poll.Body.Close()
			return err
		}
		_ = poll.Body.Close()
		switch status.Status {
		case "completed":
			return nil
		case "failed":
			return fmt.Errorf("device login failed: %s", status.Error)
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("device login did not complete, last status %q", status.Status)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func (s *neuralDeepBDDState) providerReportsConnectedMasked() error {
	res, err := http.Get(s.ts.URL + "/coddy/providers/" + s.provider + "/neuraldeep-auth")
	if err != nil {
		return err
	}
	defer func() { _ = res.Body.Close() }()
	var st struct {
		Connected bool   `json:"connected"`
		Masked    string `json:"masked"`
		Source    string `json:"source"`
	}
	if err := json.NewDecoder(res.Body).Decode(&st); err != nil {
		return err
	}
	if !st.Connected || st.Source != "oauth" {
		return fmt.Errorf("status = %+v, want a connected oauth login", st)
	}
	if st.Masked == "" || strings.Contains(st.Masked, neuralDeepBDDKey) {
		return fmt.Errorf("masked = %q must hide the key", st.Masked)
	}
	return nil
}

func (s *neuralDeepBDDState) signOutOverREST() error {
	req, err := http.NewRequest(http.MethodDelete, s.ts.URL+"/coddy/providers/"+s.provider+"/neuraldeep-auth", nil)
	if err != nil {
		return err
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	_ = res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("sign-out status %d", res.StatusCode)
	}
	return nil
}

func (s *neuralDeepBDDState) providerReportsDisconnected() error {
	res, err := http.Get(s.ts.URL + "/coddy/providers/" + s.provider + "/neuraldeep-auth")
	if err != nil {
		return err
	}
	defer func() { _ = res.Body.Close() }()
	var st struct {
		Connected bool   `json:"connected"`
		Source    string `json:"source"`
	}
	if err := json.NewDecoder(res.Body).Decode(&st); err != nil {
		return err
	}
	if st.Connected || st.Source != "none" {
		return fmt.Errorf("status after sign-out = %+v, want disconnected", st)
	}
	return nil
}

// neuralDeepMirrorAPIBase is the international deployment Settings can pick.
const neuralDeepMirrorAPIBase = "https://api.neuraldeep.tech/v1"

func (s *neuralDeepBDDState) pointProviderAtMirror() error {
	return s.editSavedProviderRow(func(row map[string]any) {
		row["api_base"] = neuralDeepMirrorAPIBase
	})
}

// editSavedProviderRow saves the settings document with the one provider row
// changed by edit, validating first like Settings does.
func (s *neuralDeepBDDState) editSavedProviderRow(edit func(row map[string]any)) error {
	res, err := http.Get(s.ts.URL + "/coddy/config")
	if err != nil {
		return err
	}
	var doc map[string]any
	err = json.NewDecoder(res.Body).Decode(&doc)
	_ = res.Body.Close()
	if err != nil {
		return err
	}
	provs, _ := doc["providers"].([]any)
	if len(provs) != 1 {
		return fmt.Errorf("providers = %+v, want exactly one", doc["providers"])
	}
	row, _ := provs[0].(map[string]any)
	if row == nil {
		return fmt.Errorf("provider row = %+v, want an object", provs[0])
	}
	edit(row)
	body, err := json.Marshal(doc)
	if err != nil {
		return err
	}

	// Settings validates before it saves; both have to accept the change.
	val, err := http.Post(s.ts.URL+"/coddy/config/validate", "application/json", strings.NewReader(string(body)))
	if err != nil {
		return err
	}
	var verdict struct {
		OK    bool   `json:"ok"`
		Error string `json:"error"`
	}
	err = json.NewDecoder(val.Body).Decode(&verdict)
	_ = val.Body.Close()
	if err != nil {
		return err
	}
	if !verdict.OK {
		return fmt.Errorf("validate rejected the change: %s", verdict.Error)
	}

	req, err := http.NewRequest(http.MethodPut, s.ts.URL+"/coddy/config", strings.NewReader(string(body)))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	put, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	snippet, _ := io.ReadAll(put.Body)
	_ = put.Body.Close()
	if put.StatusCode != http.StatusOK {
		return fmt.Errorf("save status %d: %s", put.StatusCode, strings.TrimSpace(string(snippet)))
	}
	return nil
}

func (s *neuralDeepBDDState) savedConfigKeepsMirror() error {
	// On disk, so a restarted server reads the same endpoint.
	cfg, err := config.LoadFromCLI(config.CLIPaths{Home: s.home})
	if err != nil {
		return err
	}
	prov := cfg.FindProvider("neuraldeep")
	if prov == nil || prov.APIBase != neuralDeepMirrorAPIBase {
		return fmt.Errorf("config.yaml provider = %+v, want api_base %s", prov, neuralDeepMirrorAPIBase)
	}
	// And over REST, so Settings shows the choice again after a reload.
	res, err := http.Get(s.ts.URL + "/coddy/config")
	if err != nil {
		return err
	}
	defer func() { _ = res.Body.Close() }()
	var doc struct {
		Providers []struct {
			Name    string `json:"name"`
			APIBase string `json:"api_base"`
		} `json:"providers"`
	}
	if err := json.NewDecoder(res.Body).Decode(&doc); err != nil {
		return err
	}
	if len(doc.Providers) != 1 || doc.Providers[0].APIBase != neuralDeepMirrorAPIBase {
		return fmt.Errorf("GET /coddy/config providers = %+v, want the mirror", doc.Providers)
	}
	return nil
}

// startServerWithHubPerDeployment brings up the server of the @http scenarios
// plus a second stand-in hub for the mirror, and routes hub resolution by
// endpoint the way production does (api.neuraldeep.tech -> hub.neuraldeep.tech).
func (s *neuralDeepBDDState) startServerWithHubPerDeployment() error {
	if err := s.startServerWithProvider(); err != nil {
		return err
	}
	s.hubMirror = standInHub(neuralDeepBDDMirrorKey)
	s.server.neuralDeepHubFor = func(apiBase string) string {
		if base, ok := llm.NormalizeNeuralDeepAPIBase(apiBase); ok && base == neuralDeepMirrorAPIBase {
			return s.hubMirror.URL
		}
		return s.hub.URL
	}
	return nil
}

func (s *neuralDeepBDDState) signInWithMirrorSelected() error {
	// The saved row still points at the default deployment; only the form
	// carries the pick, exactly like Settings before Save.
	return s.signInThroughRESTDeviceFlowWith(neuralDeepMirrorAPIBase)
}

func (s *neuralDeepBDDState) storedLoginIssuedByMirrorHub() error {
	st, err := llm.InspectNeuralDeepAuth(config.NeuralDeepAuthPath(s.home, "neuraldeep"))
	if err != nil {
		return err
	}
	if !st.Connected {
		return fmt.Errorf("stored login = %+v, want connected", st)
	}
	if st.Hub != s.hubMirror.URL {
		return fmt.Errorf("stored login hub = %q, want the mirror hub %q", st.Hub, s.hubMirror.URL)
	}
	key, err := llm.LoadNeuralDeepKey(config.NeuralDeepAuthPath(s.home, "neuraldeep"))
	if err != nil {
		return err
	}
	if key != neuralDeepBDDMirrorKey {
		return fmt.Errorf("stored key = %q, want the one the mirror hub mints", key)
	}
	return nil
}

func (s *neuralDeepBDDState) statusNamesMirrorHubForMirrorEndpoint() error {
	// The SPA reads the status for the endpoint currently picked in the form,
	// so it can warn when the stored login came from the other deployment.
	fetch := func(apiBase string) (map[string]any, error) {
		u := s.ts.URL + "/coddy/providers/neuraldeep/neuraldeep-auth"
		if apiBase != "" {
			u += "?api_base=" + url.QueryEscape(apiBase)
		}
		res, err := http.Get(u)
		if err != nil {
			return nil, err
		}
		defer func() { _ = res.Body.Close() }()
		if res.StatusCode != http.StatusOK {
			return nil, fmt.Errorf("status %d for %s", res.StatusCode, u)
		}
		var doc map[string]any
		return doc, json.NewDecoder(res.Body).Decode(&doc)
	}
	forMirror, err := fetch(neuralDeepMirrorAPIBase)
	if err != nil {
		return err
	}
	if forMirror["hub"] != s.hubMirror.URL || forMirror["endpoint_hub"] != s.hubMirror.URL {
		return fmt.Errorf("status for the mirror = %+v, want hub and endpoint_hub %q", forMirror, s.hubMirror.URL)
	}
	forDefault, err := fetch("")
	if err != nil {
		return err
	}
	// Same stored login, but the default endpoint would need the other hub.
	if forDefault["hub"] != s.hubMirror.URL || forDefault["endpoint_hub"] != s.hub.URL {
		return fmt.Errorf("status for the default = %+v, want hub %q and endpoint_hub %q", forDefault, s.hubMirror.URL, s.hub.URL)
	}
	return nil
}

func initializeNeuralDeepScenario(sc *godog.ScenarioContext) {
	s := &neuralDeepBDDState{}
	sc.Before(func(ctx context.Context, _ *godog.Scenario) (context.Context, error) {
		return ctx, s.reset()
	})
	sc.After(func(ctx context.Context, _ *godog.Scenario, _ error) (context.Context, error) {
		s.close()
		return ctx, nil
	})

	sc.Step(`^a stand-in NeuralDeep hub and API for provider "neuraldeep"$`, s.givenHubAndAPI)
	sc.Step(`^I sign in to NeuralDeep with the browser callback flow$`, s.signInWithBrowserCallback)
	sc.Step(`^the neuraldeep auth file holds the hub key with private permissions$`, s.authFileHoldsKey)
	sc.Step(`^the provider model list is fetched with the hub key$`, s.modelListUsesHubKey)
	sc.Step(`^the config gains the neuraldeep provider and its tier models$`, s.configGainedProviderAndModels)

	sc.Step(`^a coddy HTTP server with a neuraldeep provider and a stand-in hub$`, s.startServerWithProvider)
	sc.Step(`^a coddy HTTP server with a neuraldeep provider that names a proxy of its own, and a stand-in hub$`, s.startServerWithProxiedProvider)
	sc.Step(`^a coddy HTTP server whose saved provider "openai" is of type openai, and a stand-in hub$`, s.startServerWithOpenAIRow)
	sc.Step(`^I save the provider as type neuraldeep over REST$`, s.saveProviderAsNeuralDeep)
	sc.Step(`^the sign-in reached the hub through that proxy$`, s.signInReachedHubThroughProxy)
	sc.Step(`^I sign in to NeuralDeep through the device flow over REST$`, s.signInThroughRESTDeviceFlow)
	sc.Step(`^the neuraldeep provider reports connected with a masked key$`, s.providerReportsConnectedMasked)
	sc.Step(`^I sign out of NeuralDeep over REST$`, s.signOutOverREST)
	sc.Step(`^the neuraldeep provider reports disconnected$`, s.providerReportsDisconnected)
	sc.Step(`^I point the neuraldeep provider at the international mirror over REST$`, s.pointProviderAtMirror)
	sc.Step(`^the saved config keeps the neuraldeep provider on the mirror$`, s.savedConfigKeepsMirror)
	sc.Step(`^a coddy HTTP server with a neuraldeep provider and a stand-in hub for each deployment$`, s.startServerWithHubPerDeployment)
	sc.Step(`^I sign in through the REST device flow with the international mirror selected$`, s.signInWithMirrorSelected)
	sc.Step(`^the stored login was issued by the mirror hub$`, s.storedLoginIssuedByMirrorHub)
	sc.Step(`^the sign-in status names the mirror hub for the mirror endpoint$`, s.statusNamesMirrorHubForMirrorEndpoint)
}

func TestNeuralDeepAuthE2E(t *testing.T) {
	suite := godog.TestSuite{
		Name:                "neuraldeep_auth",
		ScenarioInitializer: initializeNeuralDeepScenario,
		Options: &godog.Options{
			Format:   "pretty",
			Paths:    []string{"../../features/neuraldeep_auth.feature"},
			TestingT: t,
		},
	}
	if suite.Run() != 0 {
		t.Fatal("neuraldeep_auth feature failed")
	}
}
