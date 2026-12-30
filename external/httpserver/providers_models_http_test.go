//go:build http

package httpserver

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/credentials"
	"github.com/EvilFreelancer/coddy-agent/internal/acp"
	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/llm"
	"github.com/EvilFreelancer/coddy-agent/internal/session"
)

func newProviderModelsServer(t *testing.T, cfg *config.Config) *httptest.Server {
	t.Helper()
	runner := func(context.Context, *session.State, []acp.ContentBlock, acp.UpdateSender) (string, error) {
		return "", nil
	}
	mgr := session.NewManager(cfg, noopSender{}, runner, slog.Default(), "/tmp", nil)
	srv := New(cfg, mgr, slog.Default(), "/tmp")
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)
	return ts
}

func TestProviderModelsUnknownProvider404(t *testing.T) {
	ts := newProviderModelsServer(t, &config.Config{})

	res, err := http.Get(ts.URL + "/coddy/providers/nope/models")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", res.StatusCode)
	}
}

func TestProviderModelsHappyPath(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":[{"id":"gpt-4o","context_length":131072},{"id":"gpt-4o-mini","max_model_len":8192}]}`))
	}))
	defer upstream.Close()

	ts := newProviderModelsServer(t, &config.Config{
		Providers: []config.ProviderConfig{
			{Name: "openai", Type: "openai", APIBase: upstream.URL, APIKey: "sk-test"},
		},
	})

	res, err := http.Get(ts.URL + "/coddy/providers/openai/models")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", res.StatusCode)
	}
	var body struct {
		OK     bool `json:"ok"`
		Models []struct {
			ID            string `json:"id"`
			ContextWindow int    `json:"context_window"`
		} `json:"models"`
	}
	if err := json.NewDecoder(res.Body).Decode(&body); err != nil {
		t.Fatal(err)
	}
	if !body.OK || len(body.Models) != 2 {
		t.Fatalf("unexpected body: %+v", body)
	}
	if body.Models[0].ContextWindow != 131072 || body.Models[1].ContextWindow != 8192 {
		t.Fatalf("context_window not forwarded: %+v", body.Models)
	}
}

func TestProviderModelsUpstreamErrorReturnsOKFalse(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer upstream.Close()

	ts := newProviderModelsServer(t, &config.Config{
		Providers: []config.ProviderConfig{
			{Name: "openai", Type: "openai", APIBase: upstream.URL, APIKey: "bad"},
		},
	})

	res, err := http.Get(ts.URL + "/coddy/providers/openai/models")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200 (graceful fallback)", res.StatusCode)
	}
	var body struct {
		OK bool `json:"ok"`
	}
	if err := json.NewDecoder(res.Body).Decode(&body); err != nil {
		t.Fatal(err)
	}
	if body.OK {
		t.Fatal("ok = true, want false on upstream error")
	}
}

// postProviderModels posts the provider row JSON to POST /coddy/providers/models.
func postProviderModels(t *testing.T, ts *httptest.Server, body string) *http.Response {
	t.Helper()
	res, err := http.Post(ts.URL+"/coddy/providers/models", "application/json", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	return res
}

// The settings form must be able to fetch models for a provider row that has
// not been saved yet: the sign-in fields and the model fetch both operate on
// the document being edited, not only on config.yaml on disk (issue #335).
func TestProviderModelsPostUnsavedProvider(t *testing.T) {
	var gotAuth string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":[{"id":"m1","context_window":32768},{"id":"m2"}]}`))
	}))
	defer upstream.Close()

	ts := newProviderModelsServer(t, &config.Config{})

	res := postProviderModels(t, ts, `{"name":"fresh","type":"openai","api_base":"`+upstream.URL+`","api_key":"sk-fresh"}`)
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", res.StatusCode)
	}
	var body struct {
		OK     bool `json:"ok"`
		Models []struct {
			ID            string `json:"id"`
			ContextWindow int    `json:"context_window"`
		} `json:"models"`
	}
	if err := json.NewDecoder(res.Body).Decode(&body); err != nil {
		t.Fatal(err)
	}
	if !body.OK || len(body.Models) != 2 {
		t.Fatalf("unexpected body: %+v", body)
	}
	if body.Models[0].ContextWindow != 32768 {
		t.Fatalf("context_window = %d, want 32768", body.Models[0].ContextWindow)
	}
	if gotAuth != "Bearer sk-fresh" {
		t.Fatalf("Authorization = %q, want Bearer sk-fresh", gotAuth)
	}
}

// A sparse post that only names a saved provider behaves like the GET lookup:
// the stored credentials apply without travelling in the request body.
func TestProviderModelsPostSavedProviderByName(t *testing.T) {
	var gotAuth string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":[{"id":"m1"}]}`))
	}))
	defer upstream.Close()

	ts := newProviderModelsServer(t, &config.Config{
		Providers: []config.ProviderConfig{
			{Name: "demo", Type: "openai", APIBase: upstream.URL, APIKey: "sk-saved"},
		},
	})

	res := postProviderModels(t, ts, `{"name":"demo"}`)
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", res.StatusCode)
	}
	var body struct {
		OK bool `json:"ok"`
	}
	if err := json.NewDecoder(res.Body).Decode(&body); err != nil {
		t.Fatal(err)
	}
	if !body.OK {
		t.Fatal("ok = false, want true")
	}
	if gotAuth != "Bearer sk-saved" {
		t.Fatalf("Authorization = %q, want Bearer sk-saved", gotAuth)
	}
}

// Fields the body carries override the saved row, so the form previews the
// provider as it is being edited, not as it was last saved.
func TestProviderModelsPostPostedFieldsOverrideSaved(t *testing.T) {
	var gotAuth string
	upstreamA := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusTeapot) // must not be reached
	}))
	defer upstreamA.Close()
	upstreamB := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":[{"id":"m1"}]}`))
	}))
	defer upstreamB.Close()

	ts := newProviderModelsServer(t, &config.Config{
		Providers: []config.ProviderConfig{
			{Name: "demo", Type: "openai", APIBase: upstreamA.URL, APIKey: "sk-saved"},
		},
	})

	res := postProviderModels(t, ts, `{"name":"demo","type":"openai","api_base":"`+upstreamB.URL+`","api_key":"sk-post"}`)
	defer func() { _ = res.Body.Close() }()
	var body struct {
		OK bool `json:"ok"`
	}
	if err := json.NewDecoder(res.Body).Decode(&body); err != nil {
		t.Fatal(err)
	}
	if !body.OK {
		t.Fatal("ok = false, want true")
	}
	if gotAuth != "Bearer sk-post" {
		t.Fatalf("Authorization = %q, want Bearer sk-post", gotAuth)
	}
}

// Issue #335: a provider that was signed in through the device flow but never
// saved to config.yaml still lists its models - the stored hub credential file
// is resolved by provider name and type, the same way sign-in resolved it.
func TestProviderModelsPostNeuralDeepUnsaved(t *testing.T) {
	home := t.TempDir()
	authDir := filepath.Join(home, "providers", "nd")
	if err := os.MkdirAll(authDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(authDir, "neuraldeep-auth.json"), []byte(`{"api_key":"nd-key"}`), 0o600); err != nil {
		t.Fatal(err)
	}

	var gotAuth, gotPath string
	hub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		gotPath = r.URL.Path
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":[{"id":"nd-m1"}]}`))
	}))
	defer hub.Close()
	t.Setenv(llm.EnvNeuralDeepBaseURL, hub.URL+"/v1")

	ts := newProviderModelsServer(t, &config.Config{Paths: config.Paths{Home: home}})

	res := postProviderModels(t, ts, `{"name":"nd","type":"neuraldeep"}`)
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", res.StatusCode)
	}
	var body struct {
		OK     bool `json:"ok"`
		Models []struct {
			ID string `json:"id"`
		} `json:"models"`
	}
	if err := json.NewDecoder(res.Body).Decode(&body); err != nil {
		t.Fatal(err)
	}
	if !body.OK || len(body.Models) != 1 || body.Models[0].ID != "nd-m1" {
		t.Fatalf("unexpected body: %+v", body)
	}
	if gotPath != "/v1/models" {
		t.Fatalf("upstream path = %q, want /v1/models", gotPath)
	}
	if gotAuth != "Bearer nd-key" {
		t.Fatalf("Authorization = %q, want Bearer nd-key", gotAuth)
	}
}

func TestProviderModelsPostBadRequests(t *testing.T) {
	ts := newProviderModelsServer(t, &config.Config{})

	for name, body := range map[string]string{
		"invalid JSON":   `{`,
		"empty object":   `{}`,
		"missing type":   `{"name":"fresh"}`,
		"unknown type":   `{"name":"fresh","type":"bogus"}`,
		"invalid name":   `{"name":"a b","type":"openai"}`,
		"dot-dot name":   `{"name":"../x","type":"openai"}`,
		"slash name":     `{"name":"a/b","type":"openai"}`,
		"bad proxy word": `{"name":"fresh","type":"openai","proxy":"sure"}`,
	} {
		t.Run(name, func(t *testing.T) {
			res := postProviderModels(t, ts, body)
			defer func() { _ = res.Body.Close() }()
			if res.StatusCode != http.StatusBadRequest {
				t.Fatalf("status = %d, want 400", res.StatusCode)
			}
		})
	}
}

// A body that overrides api_base must not receive the saved row's credentials:
// the stored key is inherited only while the request still targets the saved
// endpoint, otherwise a changed URL would silently leak it to a different host.
func TestProviderModelsPostBaseOverrideDropsSavedCredentials(t *testing.T) {
	var gotAuth string
	upstreamA := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusTeapot) // must not be reached
	}))
	defer upstreamA.Close()
	upstreamB := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":[{"id":"m1"}]}`))
	}))
	defer upstreamB.Close()

	ts := newProviderModelsServer(t, &config.Config{
		Providers: []config.ProviderConfig{
			{Name: "demo", Type: "openai", APIBase: upstreamA.URL, APIKey: "sk-saved"},
		},
	})

	res := postProviderModels(t, ts, `{"name":"demo","api_base":"`+upstreamB.URL+`"}`)
	defer func() { _ = res.Body.Close() }()
	var body struct {
		OK bool `json:"ok"`
	}
	if err := json.NewDecoder(res.Body).Decode(&body); err != nil {
		t.Fatal(err)
	}
	if !body.OK {
		t.Fatal("ok = false, want true")
	}
	if strings.Contains(gotAuth, "sk-saved") {
		t.Fatalf("Authorization = %q: saved key must not be sent to the overridden api_base", gotAuth)
	}
}

// api_key and api_key_command are one credential slot: posting only
// api_key_command does not resurrect the saved row's static key - the posted
// command runs and its output is the credential sent upstream.
func TestProviderModelsPostCredentialPairIsAtomic(t *testing.T) {
	var gotAuth string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":[{"id":"m1"}]}`))
	}))
	defer upstream.Close()

	ts := newProviderModelsServer(t, &config.Config{
		Providers: []config.ProviderConfig{
			{Name: "demo", Type: "openai", APIBase: upstream.URL, APIKey: "sk-saved"},
		},
	})

	res := postProviderModels(t, ts, `{"name":"demo","api_key_command":"echo cmd-sourced-key"}`)
	defer func() { _ = res.Body.Close() }()
	var body struct {
		OK bool `json:"ok"`
	}
	if err := json.NewDecoder(res.Body).Decode(&body); err != nil {
		t.Fatal(err)
	}
	if !body.OK {
		t.Fatal("ok = false, want true")
	}
	if gotAuth != "Bearer cmd-sourced-key" {
		t.Fatalf("Authorization = %q, want Bearer cmd-sourced-key (posted command, not the saved key)", gotAuth)
	}
}

// proxy "none" overrides a saved proxy URL: the fetch must reach the upstream
// directly instead of dying on the dead proxy the saved row still names.
func TestProviderModelsPostProxyNoneOverridesSaved(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":[{"id":"m1"}]}`))
	}))
	defer upstream.Close()

	ts := newProviderModelsServer(t, &config.Config{
		Providers: []config.ProviderConfig{
			{Name: "demo", Type: "openai", APIBase: upstream.URL, APIKey: "sk-saved", Proxy: "http://127.0.0.1:1"},
		},
	})

	res := postProviderModels(t, ts, `{"name":"demo","proxy":"none"}`)
	defer func() { _ = res.Body.Close() }()
	var body struct {
		OK bool `json:"ok"`
	}
	if err := json.NewDecoder(res.Body).Decode(&body); err != nil {
		t.Fatal(err)
	}
	if !body.OK {
		t.Fatal(`ok = false, want true - posted "none" must bypass the saved dead proxy`)
	}
}

func TestProviderModelsPostUpstreamError(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer upstream.Close()

	ts := newProviderModelsServer(t, &config.Config{})

	res := postProviderModels(t, ts, `{"name":"fresh","type":"openai","api_base":"`+upstream.URL+`","api_key":"bad"}`)
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200 (graceful fallback)", res.StatusCode)
	}
	var body struct {
		OK bool `json:"ok"`
	}
	if err := json.NewDecoder(res.Body).Decode(&body); err != nil {
		t.Fatal(err)
	}
	if body.OK {
		t.Fatal("ok = true, want false on upstream error")
	}
}

// A browser page on another site can send a POST without a preflight only as a
// "simple" request - text/plain, a form encoding - never as application/json.
// Refusing every other content type is what keeps such a page from making an
// unauthenticated loopback server run a posted api_key_command or contact an
// upstream on its behalf.
func TestProviderModelsPostRequiresJSONContentType(t *testing.T) {
	var hits int
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits++
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":[{"id":"m1"}]}`))
	}))
	defer upstream.Close()
	ts := newProviderModelsServer(t, &config.Config{})
	marker := filepath.Join(t.TempDir(), "ran")
	body := `{"name":"fresh","type":"openai","api_base":"` + upstream.URL +
		`","api_key_command":"echo key > ` + filepath.ToSlash(marker) + `"}`

	for _, contentType := range []string{"text/plain", "text/plain;charset=UTF-8", "application/x-www-form-urlencoded", ""} {
		t.Run(contentType, func(t *testing.T) {
			req, err := http.NewRequest(http.MethodPost, ts.URL+"/coddy/providers/models", strings.NewReader(body))
			if err != nil {
				t.Fatal(err)
			}
			if contentType != "" {
				req.Header.Set("Content-Type", contentType)
			}
			res, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			_ = res.Body.Close()
			if res.StatusCode != http.StatusUnsupportedMediaType {
				t.Fatalf("status = %d, want 415", res.StatusCode)
			}
		})
	}
	if hits != 0 {
		t.Fatalf("upstream contacted %d times, want 0", hits)
	}
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("the posted api_key_command ran for a request that is not JSON")
	}

	// The same body as JSON (a charset parameter included) is served.
	req, err := http.NewRequest(http.MethodPost, ts.URL+"/coddy/providers/models", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json; charset=utf-8")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200 for application/json", res.StatusCode)
	}
}

// A body that overrides proxy must not receive the saved row's credentials:
// like a changed api_base, a changed route would hand the stored key to
// whoever runs the proxy the body names.
func TestProviderModelsPostProxyOverrideDropsSavedCredentials(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusTeapot)
	}))
	defer upstream.Close()
	var proxied string
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		proxied = r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":[{"id":"m1"}]}`))
	}))
	defer proxy.Close()

	ts := newProviderModelsServer(t, &config.Config{
		Providers: []config.ProviderConfig{
			{Name: "demo", Type: "openai", APIBase: upstream.URL, APIKey: "sk-saved"},
		},
	})

	res := postProviderModels(t, ts, `{"name":"demo","proxy":"`+proxy.URL+`"}`)
	_ = res.Body.Close()
	if strings.Contains(proxied, "sk-saved") {
		t.Fatalf("the proxy the body named received the saved key: Authorization = %q", proxied)
	}
}

func TestProviderModelsUserAgentOverride(t *testing.T) {
	for _, protocol := range []string{"openai", "anthropic"} {
		t.Run(protocol, func(t *testing.T) {
			var seen string
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				seen = r.Header.Get("User-Agent")
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"data":[]}`))
			}))
			defer upstream.Close()
			ts := newProviderModelsServer(t, &config.Config{Providers: []config.ProviderConfig{{Name: "test", Type: protocol, APIBase: upstream.URL, UserAgent: "coddy"}}})
			sdk := "OpenAI/Go"
			if protocol == "anthropic" {
				sdk = "Anthropic/Go"
			}
			for _, tc := range []struct{ body, prefix string }{
				{`{"name":"test"}`, "Coddy/"},
				{`{"name":"test","user_agent":"` + protocol + `"}`, sdk},
				{`{"name":"test","user_agent":"coddy"}`, "Coddy/"},
			} {
				res, err := http.Post(ts.URL+"/coddy/providers/models", "application/json", strings.NewReader(tc.body))
				if err != nil {
					t.Fatal(err)
				}
				_ = res.Body.Close()
				if res.StatusCode != http.StatusOK || !strings.HasPrefix(seen, tc.prefix) {
					t.Fatalf("status %d, identity %q, want %q", res.StatusCode, seen, tc.prefix)
				}
			}
		})
	}
}

func TestProviderModelsKimiDraftIdentity(t *testing.T) {
	if !llm.KimiRefreshSupported() {
		t.Skip("managed Kimi storage requires secure durable locking")
	}
	const a = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	const b = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	home := t.TempDir()
	cli := t.TempDir()
	if err := os.Chmod(home, 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("KIMI_CODE_HOME", cli)
	if err := os.MkdirAll(filepath.Join(cli, "credentials"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cli, "credentials", "kimi-code.json"), []byte(`{"access_token":"cli","expires_at":4102444800}`), 0600); err != nil {
		t.Fatal(err)
	}
	for id, data := range map[string]string{a: `{"access_token":"a","generation":1}`, b: `broken`} {
		dir := config.KimiIdentityDir(home, id)
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(llm.NewKimiCredentialStore(dir).CredentialPath("china"), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	hits := make(chan string, 10)
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits <- r.Host
		http.Error(w, "blocked", http.StatusBadGateway)
	}))
	defer proxy.Close()
	ts := newProviderModelsServer(t, &config.Config{Paths: config.Paths{Home: home}, Providers: []config.ProviderConfig{
		{Name: "other", Type: "kimi", Region: "china", KimiIdentity: a, Proxy: proxy.URL},
		{Name: "another", Type: "kimi", Region: "china"},
	}})
	for _, tc := range []struct {
		name, method, body string
		hit                bool
	}{
		{"saved get", "GET", "", true},
		{"omitted", "POST", `{"name":"other"}`, true},
		{"draft corrupt", "POST", `{"name":"other","kimi_identity":"` + b + `"}`, false},
		{"explicit empty", "POST", `{"name":"other","kimi_identity":""}`, false},
		{"changed region", "POST", `{"name":"other","region":"global"}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var res *http.Response
			var err error
			if tc.method == "GET" {
				res, err = http.Get(ts.URL + "/coddy/providers/other/models")
				if err != nil {
					t.Fatal(err)
				}
			} else {
				res = postProviderModels(t, ts, tc.body)
			}
			defer func() { _ = res.Body.Close() }()
			var body struct {
				OK    bool   `json:"ok"`
				Error string `json:"error"`
			}
			if err := json.NewDecoder(res.Body).Decode(&body); err != nil {
				t.Fatal(err)
			}
			if res.StatusCode != 200 || body.OK {
				t.Fatalf("status %d, body %+v", res.StatusCode, body)
			}
			select {
			case host := <-hits:
				if !tc.hit || host != "api.kimi.com:443" {
					t.Fatalf("unexpected proxy request %q", host)
				}
			default:
				if tc.hit {
					t.Fatalf("expected proxy request, error %s", body.Error)
				}
			}
			if tc.name == "draft corrupt" && !strings.Contains(body.Error, "unreadable credential file") {
				t.Fatalf("expected corrupt credential error: %s", body.Error)
			}
		})
	}
}

func TestProviderModelsKimiProxyAndPlatformCredentials(t *testing.T) {
	hits := make(chan string, 20)
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits <- r.Host
		http.Error(w, "blocked", http.StatusBadGateway)
	}))
	defer proxy.Close()
	ts := newProviderModelsServer(t, &config.Config{Providers: []config.ProviderConfig{{Name: "kimi", Type: "kimi", Mode: "platform", Region: "china", APIKey: "saved", Proxy: proxy.URL}}})
	for _, tc := range []struct {
		name, body string
		hit        bool
	}{
		{"saved platform", `{"name":"kimi"}`, true},
		{"changed identity", `{"name":"kimi","kimi_identity":"bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"}`, false},
		{"changed region", `{"name":"kimi","region":"global"}`, false},
		{"explicit empty proxy", `{"name":"kimi","proxy":""}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			res := postProviderModels(t, ts, tc.body)
			defer func() { _ = res.Body.Close() }()
			if res.StatusCode != 200 {
				t.Fatalf("status %d", res.StatusCode)
			}
			select {
			case host := <-hits:
				if !tc.hit || host != "api.moonshot.cn:443" {
					t.Fatalf("unexpected proxy request %q", host)
				}
			default:
				if tc.hit {
					t.Fatal("expected proxy request")
				}
			}
		})
	}
}

func TestProviderModelCatalogDoesNotOverrideProviderModalities(t *testing.T) {
	no := false
	rows := withCatalogLimits([]llm.ModelEntry{{ID: "gpt-4o", Multimodal: &no, ImageOutput: &no}})
	raw, err := json.Marshal(rows[0])
	if err != nil {
		t.Fatal(err)
	}
	var row map[string]any
	if err := json.Unmarshal(raw, &row); err != nil {
		t.Fatal(err)
	}
	if row["multimodal"] != false || row["image_output"] != false {
		t.Fatalf("provider values lost: %s", raw)
	}
	catalog, ok := row["catalog"].(map[string]any)
	if !ok || catalog["multimodal"] != true {
		t.Fatalf("catalog was overridden: %s", raw)
	}
}

func TestProviderModelsProtectedHost(t *testing.T) {
	t.Setenv("DEMO_API_KEY", "env-not-allowed")
	t.Setenv("FRESH_API_KEY", "env-not-allowed")
	calls := make(chan string, 8)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls <- r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":[{"id":"m1"}]}`))
	}))
	defer upstream.Close()
	home := t.TempDir()
	paths := config.Paths{Home: home, CWD: home, ConfigPath: filepath.Join(home, "config.yaml"), Credentials: credentials.NewSession("owner")}
	body := fmt.Sprintf(`{"providers":[{"name":"demo","type":"openai","api_base":%q,"api_key":"synthetic-host-key"}],"models":[{"model":"demo/m1"}]}`, upstream.URL)
	cfg, err := config.ParseAndValidateConfigJSON([]byte(body), paths)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = cfg.StageCredentials(); err != nil {
		t.Fatal(err)
	}
	yb, err := config.MarshalConfigYAMLForEdit(cfg, nil, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	if err = config.AtomicWriteConfigYAML(paths.ConfigPath, yb); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, post string
		status     int
		wantAuth   string
		expired    bool
	}{
		{"saved", "", 200, "Bearer synthetic-host-key", false},
		{"preview", `{"name":"demo"}`, 200, "Bearer synthetic-host-key", false},
		{"new provider", `{"name":"fresh","type":"openai","api_base":"` + upstream.URL + `"}`, 200, "", false},
		{"moved", `{"name":"demo","api_base":"` + upstream.URL + `/other"}`, 400, "", false},
		{"command", `{"name":"demo","api_key_command":"exit 1"}`, 400, "", false},
		{"expired", "", 200, "", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			active := paths
			if tc.expired {
				active.Credentials = credentials.NewSession("owner")
			}
			live, err := config.LoadWithPaths(active)
			if err != nil {
				t.Fatal(err)
			}
			ts := newProviderModelsServer(t, live)
			var res *http.Response
			if tc.post != "" {
				res = postProviderModels(t, ts, tc.post)
			} else {
				res, err = ts.Client().Get(ts.URL + "/coddy/providers/demo/models")
				if err != nil {
					t.Fatal(err)
				}
			}
			defer func() { _ = res.Body.Close() }()
			if res.StatusCode != tc.status {
				t.Fatalf("status %d, want %d", res.StatusCode, tc.status)
			}
			if tc.status == 200 {
				var dto struct {
					OK    bool
					Error string
				}
				if err = json.NewDecoder(res.Body).Decode(&dto); err != nil {
					t.Fatal(err)
				}
				if dto.OK == tc.expired || tc.expired && !strings.Contains(dto.Error, "host credential unavailable") {
					t.Fatal("wrong model discovery result")
				}
			}
			called := tc.status == 200 && !tc.expired
			select {
			case auth := <-calls:
				if !called || auth != tc.wantAuth {
					t.Fatal("unexpected upstream request or authorization")
				}
			default:
				if called {
					t.Fatal("model listing did not reach provider")
				}
			}
		})
	}
}

func TestProtectedDiscoveryErrorDoesNotEchoKey(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "rejected "+r.Header.Get("Authorization"), http.StatusUnauthorized)
	}))
	defer upstream.Close()
	paths := config.Paths{Home: t.TempDir(), Credentials: credentials.NewSession("test")}
	cfg, err := config.ParseAndValidateConfigJSON([]byte(fmt.Sprintf(`{"providers":[{"name":"demo","type":"openai","api_base":%q,"api_key":"synthetic-echo"}]}`, upstream.URL)), paths)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = cfg.StageCredentials(); err != nil {
		t.Fatal(err)
	}
	_, err = listProviderModels(t.Context(), cfg, &cfg.Providers[0])
	if err == nil || strings.Contains(err.Error(), "synthetic-echo") {
		t.Fatal("expected sanitized provider error")
	}
}
