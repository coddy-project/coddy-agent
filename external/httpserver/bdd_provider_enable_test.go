//go:build http

package httpserver

// Godog harness for features/provider_enable.feature: providers[].enable: false
// keeps a provider row, its credentials and its models[] entries in config.yaml
// but hides the provider's models from every model picker, refuses a request
// naming one of them, and offers them again once the row is turned back on.
// Everything goes over the real HTTP surface; no LLM is involved.

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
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

// providerEnableSavedJSON is the settings form turning the row back on.
const providerEnableSavedJSON = `{"providers":[{"name":"live","type":"openai","api_key":"k-live"},` +
	`{"name":"paused","type":"openai","api_key":"k-paused","enable":true}],` +
	`"models":[{"model":"live/qwen","max_tokens":1024},{"model":"paused/qwen","max_tokens":1024}],` +
	`"agent":{"model":"live/qwen"}}`

type providerEnableState struct {
	root    string
	cfgPath string
	ts      *httptest.Server
	srv     *Server
	mgr     *session.Manager

	listing  string
	settings string
	status   int
	answer   string
}

func (s *providerEnableState) reset() error {
	s.close()
	s.root, _ = os.MkdirTemp("", "coddy-provider-enable-*")
	s.listing, s.settings, s.answer = "", "", ""
	s.status = 0
	return nil
}

func (s *providerEnableState) close() {
	if s.ts != nil {
		s.ts.Close()
		s.ts = nil
	}
	if s.srv != nil {
		s.srv.Drain()
		s.srv = nil
	}
	if s.root != "" {
		_ = os.RemoveAll(s.root)
		s.root = ""
	}
}

func (s *providerEnableState) startServer() error {
	home := filepath.Join(s.root, "home")
	if err := os.MkdirAll(home, 0o755); err != nil {
		return err
	}
	s.cfgPath = filepath.Join(home, "config.yaml")
	if err := os.WriteFile(s.cfgPath, []byte(providerEnableBaseYAML), 0o644); err != nil {
		return err
	}
	cfg, err := config.Load(s.cfgPath)
	if err != nil {
		return err
	}
	runner := func(context.Context, *session.State, []acp.ContentBlock, acp.UpdateSender) (string, error) {
		return "", nil
	}
	s.mgr = session.NewManager(cfg, noopSender{}, runner, slog.Default(), s.root, nil)
	s.srv = New(cfg, s.mgr, slog.Default(), s.root)
	s.ts = httptest.NewServer(s.srv.Handler())
	return nil
}

// fetch reads one GET answer of the server.
func (s *providerEnableState) fetch(path string) (int, string, error) {
	res, err := s.ts.Client().Get(s.ts.URL + path)
	if err != nil {
		return 0, "", err
	}
	defer func() { _ = res.Body.Close() }()
	raw, err := io.ReadAll(res.Body)
	if err != nil {
		return 0, "", err
	}
	return res.StatusCode, string(raw), nil
}

func (s *providerEnableState) readListing() error {
	status, body, err := s.fetch("/v1/models")
	if err != nil {
		return err
	}
	if status != http.StatusOK {
		return fmt.Errorf("GET /v1/models answered %d: %s", status, body)
	}
	s.listing = body
	return nil
}

func (s *providerEnableState) readSettings() error {
	status, body, err := s.fetch("/coddy/config")
	if err != nil {
		return err
	}
	if status != http.StatusOK {
		return fmt.Errorf("GET /coddy/config answered %d: %s", status, body)
	}
	s.settings = body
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

func (s *providerEnableState) postChat(model string) error {
	body, err := json.Marshal(map[string]any{
		"model":    model,
		"messages": []map[string]string{{"role": "user", "content": "hello"}},
		"stream":   false,
	})
	if err != nil {
		return err
	}
	res, err := s.ts.Client().Post(s.ts.URL+"/v1/chat/completions", "application/json", strings.NewReader(string(body)))
	if err != nil {
		return err
	}
	defer func() { _ = res.Body.Close() }()
	raw, err := io.ReadAll(res.Body)
	if err != nil {
		return err
	}
	s.status = res.StatusCode
	s.answer = string(raw)
	return nil
}

func (s *providerEnableState) saveRow() error {
	req, err := http.NewRequest(http.MethodPut, s.ts.URL+"/coddy/config", strings.NewReader(providerEnableSavedJSON))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	res, err := s.ts.Client().Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = res.Body.Close() }()
	raw, err := io.ReadAll(res.Body)
	if err != nil {
		return err
	}
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("PUT /coddy/config answered %d: %s", res.StatusCode, raw)
	}
	return nil
}

func TestProviderEnableFeature(t *testing.T) {
	state := &providerEnableState{}
	suite := godog.TestSuite{
		Name: "provider-enable",
		ScenarioInitializer: func(sc *godog.ScenarioContext) {
			sc.Before(func(ctx context.Context, _ *godog.Scenario) (context.Context, error) {
				return ctx, state.reset()
			})
			sc.After(func(ctx context.Context, _ *godog.Scenario, _ error) (context.Context, error) {
				state.close()
				return ctx, nil
			})
			sc.Step(`^a configuration whose provider "([^"]+)" is switched off$`, func(string) error {
				return state.startServer()
			})
			sc.Step(`^a client asks for the model listing$`, state.readListing)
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
			sc.Step(`^the settings screen reads the configuration$`, state.readSettings)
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
			sc.Step(`^a client posts a chat completion for "([^"]+)"$`, state.postChat)
			sc.Step(`^the request is refused with a message naming "([^"]+)" and the key providers\[\]\.enable$`, func(name string) error {
				if state.status != http.StatusBadRequest {
					return fmt.Errorf("status %d, want 400: %s", state.status, state.answer)
				}
				msg := gjson.Get(state.answer, "error.message").String()
				if msg == "" {
					msg = state.answer
				}
				if !strings.Contains(msg, name) || !strings.Contains(msg, "providers[].enable") {
					return fmt.Errorf("the refusal names neither %q nor providers[].enable: %s", name, state.answer)
				}
				return nil
			})
			sc.Step(`^the operator saves the row with enable true$`, state.saveRow)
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
