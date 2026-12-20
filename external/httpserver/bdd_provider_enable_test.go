//go:build http

package httpserver

// Godog harness for features/provider_enable.feature: providers[].enable: false
// keeps a provider row, its credentials and its models[] entries in config.yaml
// but hides the provider's models from every model picker, refuses a request
// naming one of them, and offers them again once the row is turned back on.
// Everything goes over the real HTTP surface; no LLM is involved.

import (
	"bytes"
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

	"github.com/cucumber/godog"
	"github.com/tidwall/gjson"

	"github.com/EvilFreelancer/coddy-agent/internal/acp"
	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/session"
)

// providerEnableBaseYAML is a configuration with one row on and one switched off
// by providers[].enable: false.
const providerEnableBaseYAML = `
providers:
  - name: live
    type: openai
    api_key: "k-live"
  - name: paused
    type: openai
    api_key: "k-paused"
    enable: false

models:
  - model: "live/qwen"
    max_tokens: 1024
  - model: "paused/qwen"
    max_tokens: 1024

agent:
  model: "live/qwen"
`

type providerEnableState struct {
	handler           http.Handler
	cfgPath           string
	listing, settings string
}

func providerEnableServer(t *testing.T) *providerEnableState {
	t.Helper()
	root := t.TempDir()
	t.Setenv(config.EnvCODDYHome, root)
	path := filepath.Join(root, "config.yaml")
	if err := os.WriteFile(path, []byte(providerEnableBaseYAML), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	runner := func(context.Context, *session.State, []acp.ContentBlock, acp.UpdateSender) (string, error) {
		return "", fmt.Errorf("unexpected provider turn")
	}
	mgr := session.NewManager(cfg, noopSender{}, runner, slog.Default(), root, nil)
	srv := New(cfg, mgr, slog.Default(), root)
	t.Cleanup(srv.Drain)
	return &providerEnableState{handler: srv.Handler(), cfgPath: path}
}

func (s *providerEnableState) request(method, path string, body []byte) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	s.handler.ServeHTTP(w, req)
	return w
}

func (s *providerEnableState) get(path string, dst *string) error {
	w := s.request(http.MethodGet, path, nil)
	if w.Code != http.StatusOK {
		return fmt.Errorf("GET %s: %d %s", path, w.Code, w.Body)
	}
	*dst = w.Body.String()
	return nil
}

func (s *providerEnableState) listed(id string) bool {
	for _, row := range gjson.Get(s.listing, "data").Array() {
		if row.Get("id").String() == id {
			return true
		}
	}
	return false
}

func (s *providerEnableState) saveRow(name, enabled string) error {
	if err := s.get("/coddy/config", &s.settings); err != nil {
		return err
	}
	var doc config.ConfigJSON
	if err := json.Unmarshal([]byte(s.settings), &doc); err != nil {
		return err
	}
	on := enabled == "true"
	for i := range doc.Providers {
		if doc.Providers[i].Name == name {
			doc.Providers[i].Enable = &on
		}
	}
	body, err := json.Marshal(doc)
	if err != nil {
		return err
	}
	w := s.request(http.MethodPut, "/coddy/config", body)
	if w.Code != http.StatusOK {
		return fmt.Errorf("PUT /coddy/config: %d %s", w.Code, w.Body)
	}
	saved, err := config.Load(s.cfgPath)
	if err != nil {
		return err
	}
	p := saved.FindProvider(name)
	if p == nil || p.Enable == nil || *p.Enable != on || p.APIKey != "k-"+name || saved.FindModelEntry(name+"/qwen") == nil {
		return fmt.Errorf("save with enable %s lost the setting, credentials or model", enabled)
	}
	return nil
}

func TestProviderEnableFeature(t *testing.T) {
	var state *providerEnableState
	suite := godog.TestSuite{
		Name: "provider-enable",
		ScenarioInitializer: func(sc *godog.ScenarioContext) {
			sc.Step(`^a configuration whose provider "paused" is switched off$`, func() error {
				state = providerEnableServer(t)
				return nil
			})
			sc.Step(`^a client asks for the model listing$`, func() error { return state.get("/v1/models", &state.listing) })
			sc.Step(`^the listing offers "([^"]+)"$`, func(id string) error {
				if !state.listed(id) {
					return fmt.Errorf("GET /v1/models lacks %q: %s", id, state.listing)
				}
				return nil
			})
			sc.Step(`^the listing offers no "([^"]+)"$`, func(id string) error {
				if state.listed(id) {
					return fmt.Errorf("GET /v1/models still offers %q: %s", id, state.listing)
				}
				return nil
			})
			sc.Step(`^the settings screen reads the configuration$`, func() error { return state.get("/coddy/config", &state.settings) })
			sc.Step(`^the provider "([^"]+)" is listed as switched off with its api key$`, func(name string) error {
				row := gjson.Get(state.settings, fmt.Sprintf(`providers.#(name=="%s")`, name))
				if !row.Exists() {
					return fmt.Errorf("GET /coddy/config lost the row %q: %s", name, state.settings)
				}
				if !row.Get("enable").Exists() || row.Get("enable").Bool() {
					return fmt.Errorf("row %q is not reported as switched off: %s", name, row.Raw)
				}
				if got := row.Get("api_key").String(); got != "k-paused" {
					return fmt.Errorf("row %q lost its api key: %s", name, row.Raw)
				}
				return nil
			})
			sc.Step(`^the logical model "([^"]+)" is still configured$`, func(model string) error {
				if !gjson.Get(state.settings, fmt.Sprintf(`models.#(model=="%s")`, model)).Exists() {
					return fmt.Errorf("GET /coddy/config lost the models[] entry %q: %s", model, state.settings)
				}
				return nil
			})
			sc.Step(`^the operator saves the row with enable (true|false)$`, func(value string) error { return state.saveRow("paused", value) })
		},
		Options: &godog.Options{
			Format:   "pretty",
			Paths:    []string{"../../features/provider_enable.feature"},
			TestingT: t,
		},
	}
	if status := suite.Run(); status != 0 {
		t.Fatalf("provider_enable.feature: status %d", status)
	}
}

func TestProviderEnableRequests(t *testing.T) {
	s := providerEnableServer(t)
	for _, path := range []string{"/v1/chat/completions", "/v1/responses"} {
		for _, tc := range []struct {
			model, param string
			status       int
			code         string
		}{
			{"paused/qwen", "model", 400, "provider_disabled"},
			{"paused/qwen", "metadata.model", 400, "provider_disabled"},
			{"paused/missing", "model", 404, "model_not_found"},
		} {
			t.Run(path+"/"+tc.param+"/"+tc.model, func(t *testing.T) {
				payload := map[string]any{"model": tc.model}
				if tc.param == "metadata.model" {
					payload["model"] = "agent"
					payload["metadata"] = map[string]string{"model": tc.model}
				}
				if path == "/v1/responses" {
					payload["input"] = "hi"
				} else {
					payload["messages"] = []map[string]string{{"role": "user", "content": "hi"}}
				}
				body, err := json.Marshal(payload)
				if err != nil {
					t.Fatal(err)
				}
				w := s.request(http.MethodPost, path, body)
				e := gjson.GetBytes(w.Body.Bytes(), "error")
				if w.Code != tc.status || e.Get("code").String() != tc.code || e.Get("param").String() != tc.param || e.Get("type").String() != "invalid_request_error" {
					t.Fatalf("unexpected response %d: %s", w.Code, w.Body)
				}
				msg := e.Get("message").String()
				if tc.status == 400 && (!strings.Contains(msg, "paused") || !strings.Contains(msg, "providers[].enable")) {
					t.Fatalf("missing provider or key: %s", msg)
				}
			})
		}
	}
}

func TestProviderEnableNoFallback(t *testing.T) {
	s := providerEnableServer(t)
	if err := s.saveRow("live", "false"); err != nil {
		t.Fatal(err)
	}
	for path, body := range map[string]string{
		"/v1/responses":        `{"model":"agent","input":"hi"}`,
		"/v1/chat/completions": `{"model":"agent","messages":[{"role":"user","content":"hi"}]}`,
	} {
		w := s.request(http.MethodPost, path, []byte(body))
		if w.Code != http.StatusBadRequest || gjson.GetBytes(w.Body.Bytes(), "error.code").String() != "provider_disabled" {
			t.Errorf("%s with no enabled model: %d %s", path, w.Code, w.Body)
		}
	}
}
