package configapi

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/config"
)

func TestDecisionsModelCapabilitiesGetAndSave(t *testing.T) {
	home := t.TempDir()
	paths := config.Paths{Home: home, ConfigPath: filepath.Join(home, "config.yaml")}
	source := `providers:
  - name: hosted
    type: neuraldeep
  - name: custom
    type: openai
    api_base: http://localhost:8000/v1
models:
  - model: hosted/frida-decisions
    decisions: {enable: false}
  - model: hosted/clef-flash
  - model: custom/frida-decisions
    decisions: {enable: true, api: decisions, only: true}
`
	if err := os.WriteFile(paths.ConfigPath, []byte(source), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.LoadWithPaths(paths)
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	b := Backend{
		Live:      func() *config.Config { return cfg },
		Install:   func(next *config.Config) error { cfg = next; return nil },
		Revisions: NewRevisions(),
	}
	b.Register(mux)
	get := func() map[string]json.RawMessage {
		t.Helper()
		rr := httptest.NewRecorder()
		mux.ServeHTTP(rr, httptest.NewRequest(http.MethodGet, "/coddy/config", nil))
		if rr.Code != http.StatusOK {
			t.Fatalf("GET = %d: %s", rr.Code, rr.Body)
		}
		var doc map[string]json.RawMessage
		if err := json.Unmarshal(rr.Body.Bytes(), &doc); err != nil {
			t.Fatal(err)
		}
		return doc
	}
	assertCatalog := func(doc map[string]json.RawMessage) {
		t.Helper()
		var catalog map[string]config.DecisionsModelOptions
		if err := json.Unmarshal(doc[decisionsCapabilitiesKey], &catalog); err != nil {
			t.Fatalf("GET omitted or returned invalid %s: %v", decisionsCapabilitiesKey, err)
		}
		want := config.DecisionsModelOptions{Enable: true, API: "systemone", Only: true}
		if len(catalog) != 2 || catalog["hosted/frida-decisions"] != want || catalog["hosted/clef-flash"] != want {
			t.Fatalf("GET catalog = %+v, want catalog options for both hosted models only", catalog)
		}
	}
	doc := get()
	assertCatalog(doc)
	if string(doc["decisions"]) != "{}" {
		t.Fatalf("GET decisions = %s, want no default model", doc["decisions"])
	}
	for _, forged := range []json.RawMessage{json.RawMessage(`{"hosted/frida-decisions":{"enable":false,"api":"forged"}}`), json.RawMessage(`"not a capability map"`)} {
		doc[decisionsCapabilitiesKey] = forged
		raw, err := json.Marshal(doc)
		if err != nil {
			t.Fatal(err)
		}
		rr := httptest.NewRecorder()
		mux.ServeHTTP(rr, httptest.NewRequest(http.MethodPut, "/coddy/config", bytes.NewReader(raw)))
		if rr.Code != http.StatusOK || strings.Contains(rr.Body.String(), decisionsCapabilitiesKey) {
			t.Fatalf("PUT = %d: %s", rr.Code, rr.Body)
		}
		saved, err := os.ReadFile(paths.ConfigPath)
		if err != nil {
			t.Fatal(err)
		}
		disabled := cfg.FindModelEntry("hosted/frida-decisions")
		auto := cfg.FindModelEntry("hosted/clef-flash")
		manual := cfg.FindModelEntry("custom/frida-decisions")
		if strings.Contains(string(saved), decisionsCapabilitiesKey) ||
			auto == nil || auto.Decisions != nil ||
			disabled == nil || disabled.Decisions == nil || *disabled.Decisions != (config.DecisionsModelOptions{}) ||
			manual == nil || manual.Decisions == nil || *manual.Decisions != (config.DecisionsModelOptions{Enable: true, API: "decisions", Only: true}) {
			t.Fatalf("PUT changed model overrides or wrote computed data: %s", saved)
		}
		assertCatalog(get())
	}
}

func TestDecisionsSaveRequiresExplicitModel(t *testing.T) {
	home := t.TempDir()
	paths := config.Paths{Home: home, ConfigPath: filepath.Join(home, "config.yaml")}
	const source = "decisions: {enable: false}\n"
	if err := os.WriteFile(paths.ConfigPath, []byte(source), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.LoadWithPaths(paths)
	if err != nil {
		t.Fatal(err)
	}
	b := Backend{
		Live:    func() *config.Config { return cfg },
		Install: func(next *config.Config) error { cfg = next; return nil },
	}
	rr := httptest.NewRecorder()
	b.configPut(rr, httptest.NewRequest(http.MethodPut, "/coddy/config", strings.NewReader(`{"decisions":{"enable":true}}`)))
	if rr.Code != http.StatusBadRequest || !strings.Contains(rr.Body.String(), "model is required") {
		t.Fatalf("PUT = %d: %s", rr.Code, rr.Body)
	}
	saved, err := os.ReadFile(paths.ConfigPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(saved) != source || cfg.Decisions != (config.DecisionsConfig{}) {
		t.Fatalf("rejected PUT changed configuration: %+v, %s", cfg.Decisions, saved)
	}
}

func TestDecisionsModelCapabilitiesOmittedWithoutCatalogMatches(t *testing.T) {
	cfg := &config.Config{
		Providers: []config.ProviderConfig{{Name: "local", Type: "openai", APIBase: "http://localhost:8000/v1"}},
		Models:    []config.ModelEntry{{Model: "local/gpt-6-luna", Decisions: &config.DecisionsModelOptions{Enable: true, API: "decisions"}}},
	}
	b := Backend{Live: func() *config.Config { return cfg }}
	rr := httptest.NewRecorder()
	b.configGet(rr, httptest.NewRequest(http.MethodGet, "/coddy/config", nil))
	if rr.Code != http.StatusOK || strings.Contains(rr.Body.String(), decisionsCapabilitiesKey) {
		t.Fatalf("GET = %d: %s", rr.Code, rr.Body)
	}
}

// One live configuration keeps one revision; a revision this process never issued -
// from before a restart, or made up - names nothing, and neither does one older than
// the configurations kept, so the save falls back to the live configuration.
func TestRevisions(t *testing.T) {
	served := NewRevisions()
	first := &config.Config{}
	rev := served.Revision(first)
	if again := served.Revision(first); again != rev {
		t.Fatalf("one configuration got two revisions: %q and %q", rev, again)
	}
	if got := served.Lookup(rev); got != first {
		t.Fatalf("lookup(%q) = %p, want the configuration served under it", rev, got)
	}
	if got := NewRevisions().Lookup(rev); got != nil {
		t.Fatalf("another process resolved %q", rev)
	}
	for _, unknown := range []string{"", "made-up", rev + "0"} {
		if got := served.Lookup(unknown); got != nil {
			t.Fatalf("lookup(%q) resolved to %p", unknown, got)
		}
	}
	for i := 0; i < RevisionsKept; i++ {
		served.Revision(&config.Config{})
	}
	if got := served.Lookup(rev); got != nil {
		t.Fatalf("a revision older than the %d kept still resolves", RevisionsKept)
	}
}

// setPath writes one dot path of a JSON document: keys, array indices and
// `+` for an append, inventing objects but never walking through a scalar.
func TestSetPath(t *testing.T) {
	doc := map[string]any{
		"providers": []any{map[string]any{"name": "openai"}},
		"agent":     map[string]any{"model": "openai/gpt-5"},
	}
	if _, err := setPath(doc, []string{"providers", "+"}, map[string]any{"name": "neuraldeep"}); err != nil {
		t.Fatalf("append: %s", err)
	}
	providers := doc["providers"].([]any)
	if len(providers) != 2 || providers[1].(map[string]any)["name"] != "neuraldeep" {
		t.Fatalf("append landed wrong: %#v", providers)
	}
	if _, err := setPath(doc, []string{"models", "+"}, map[string]any{"model": "neuraldeep/qwen3.6-35b-a3b"}); err != nil {
		t.Fatalf("append to a missing array: %s", err)
	}
	if models, ok := doc["models"].([]any); !ok || len(models) != 1 {
		t.Fatalf("missing array was not created: %#v", doc["models"])
	}
	if _, err := setPath(doc, []string{"agent", "model"}, "neuraldeep/qwen3.6-35b-a3b"); err != nil {
		t.Fatalf("overwrite: %s", err)
	}
	if doc["agent"].(map[string]any)["model"] != "neuraldeep/qwen3.6-35b-a3b" {
		t.Fatalf("overwrite landed wrong: %#v", doc["agent"])
	}
	if _, err := setPath(doc, []string{"ui", "locale"}, "ru"); err != nil {
		t.Fatalf("nested create: %s", err)
	}
	if doc["ui"].(map[string]any)["locale"] != "ru" {
		t.Fatalf("nested create landed wrong: %#v", doc["ui"])
	}
	if _, err := setPath(doc, []string{"providers", "0", "name"}, "renamed"); err != nil {
		t.Fatalf("index write: %s", err)
	}
	if providers := doc["providers"].([]any); providers[0].(map[string]any)["name"] != "renamed" {
		t.Fatalf("index write landed wrong: %#v", providers)
	}
	if _, err := setPath(doc, []string{"agent", "model", "x"}, 1); err == nil {
		t.Fatal("a scalar was walked through")
	}
	if _, err := setPath(doc, []string{"providers", "+", "name"}, 1); err == nil {
		t.Fatal("+ addressed a non-final segment")
	}
	if _, err := setPath(doc, []string{"agent", "+"}, 1); err == nil {
		t.Fatal("+ appended to an object")
	}
	if _, err := setPath(doc, []string{"providers", "nope"}, 1); err == nil {
		t.Fatal("a non-index addressed an array")
	}
}

// ApplyPath writes one dot path through the save transaction a settings save
// runs under: the file keeps the operator's comments, the change lands, and
// the new configuration is installed.
func TestApplyPath(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.yaml")
	source := "# the operator's own comment stays\nproviders: []\n"
	if err := os.WriteFile(cfgPath, []byte(source), 0o600); err != nil {
		t.Fatal(err)
	}
	paths := config.Paths{ConfigPath: cfgPath, Home: dir}
	base, err := config.LoadWithPaths(paths)
	if err != nil {
		t.Fatal(err)
	}
	installed := 0
	backend := &Backend{
		Live: func() *config.Config { return base },
		Install: func(c *config.Config) error {
			installed++
			base = c
			return nil
		},
		Schema: func() ([]byte, error) { return []byte("{}"), nil },
	}
	if err := backend.ApplyPath("providers.+", json.RawMessage(`{"name":"neuraldeep","type":"neuraldeep","api_key":"sk-test"}`)); err != nil {
		t.Fatalf("append provider: %s", err)
	}
	if err := backend.ApplyPath("models.+", json.RawMessage(`{"model":"neuraldeep/qwen3.6-35b-a3b"}`)); err != nil {
		t.Fatalf("append model: %s", err)
	}
	if installed != 2 {
		t.Fatalf("installed %d configurations, want one per write", installed)
	}
	if len(base.Providers) != 1 || base.Providers[0].Name != "neuraldeep" || base.Providers[0].APIKey != "sk-test" {
		t.Fatalf("provider landed wrong: %#v", base.Providers)
	}
	if len(base.Models) != 1 || base.Models[0].Model != "neuraldeep/qwen3.6-35b-a3b" {
		t.Fatalf("model landed wrong: %#v", base.Models)
	}
	written, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(written, []byte("# the operator's own comment stays")) {
		t.Fatalf("a save dropped the operator's comment:\n%s", written)
	}
	// A path that walks through a scalar is a parse refusal the client sees.
	if err := backend.ApplyPath("providers.0.name.x", json.RawMessage(`1`)); !ConfigBadRequest(err) {
		t.Fatalf("scalar walk: %v", err)
	}
}

func TestUpsertProvider(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.yaml")
	source := "# preserved\nproviders:\n  - name: neuraldeep\n    type: neuraldeep\n    api_key: old\n    api_base: https://hub.example/v1\n    proxy: http://proxy.example:8080\n    timeout_ms: 45000\nmodels:\n  - model: neuraldeep/qwen\n    max_tokens: 4096\n"
	if err := os.WriteFile(cfgPath, []byte(source), 0o600); err != nil {
		t.Fatal(err)
	}
	paths := config.Paths{ConfigPath: cfgPath, Home: dir}
	base, err := config.LoadWithPaths(paths)
	if err != nil {
		t.Fatal(err)
	}
	installed := 0
	backend := &Backend{
		Live: func() *config.Config { return base },
		Install: func(c *config.Config) error {
			installed++
			base = c
			return nil
		},
		Schema: func() ([]byte, error) { return []byte("{}"), nil },
	}
	maxTokens := 8192
	err = backend.UpsertProvider(NamedProvider{
		Name: "neuraldeep", Type: "neuraldeep", APIKey: "new",
	}, []NamedModel{{Model: "neuraldeep/qwen", MaxTokens: &maxTokens}, {Model: "neuraldeep/other"}})
	if err != nil {
		t.Fatal(err)
	}
	if installed != 1 {
		t.Fatalf("provider and models installed %d times, want one transaction", installed)
	}
	if len(base.Providers) != 1 || base.Providers[0].APIKey != "new" || base.Providers[0].APIBase != "https://hub.example/v1" || base.Providers[0].Proxy != "http://proxy.example:8080" || base.Providers[0].TimeoutMS != 45000 {
		t.Fatalf("upsert did not preserve provider fields: %#v", base.Providers[0])
	}
	if len(base.Models) != 2 || base.Models[0].Model != "neuraldeep/qwen" || base.Models[0].MaxTokens != 8192 || base.Models[1].Model != "neuraldeep/other" {
		t.Fatalf("models landed wrong: %#v", base.Models)
	}
	written, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(written, []byte("# preserved")) {
		t.Fatalf("comment lost: %s", written)
	}
}

// The MCP tab saves project trust immediately, but the timeout goes through
// Save all with the revision from before the trust change.
func TestMCPTimeoutSaveKeepsNewerProjectTrust(t *testing.T) {
	home := t.TempDir()
	paths := config.Paths{Home: home, ConfigPath: filepath.Join(home, "config.yaml")}
	if err := os.WriteFile(paths.ConfigPath, []byte("mcp:\n  project_trust: allow\n  idle_timeout_seconds: 45\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.LoadWithPaths(paths)
	if err != nil {
		t.Fatal(err)
	}
	b := Backend{
		Live:      func() *config.Config { return cfg },
		Install:   func(next *config.Config) error { cfg = next; return nil },
		Revisions: NewRevisions(),
	}
	doc := config.ConfigToJSONDTO(cfg)
	doc.Revision = b.Revisions.Revision(cfg)
	if err := b.ApplyPath("mcp.project_trust", json.RawMessage(`"deny"`)); err != nil {
		t.Fatal(err)
	}
	for _, timeout := range []*int{new(int), nil} {
		doc.MCP.IdleTimeoutSeconds = timeout
		raw, err := json.Marshal(doc)
		if err != nil {
			t.Fatal(err)
		}
		rr := httptest.NewRecorder()
		b.configPut(rr, httptest.NewRequest(http.MethodPut, "/coddy/config", bytes.NewReader(raw)))
		if rr.Code != http.StatusOK {
			t.Fatalf("PUT = %d: %s", rr.Code, rr.Body)
		}
		want := config.MCP{ProjectTrust: config.ProjectTrustDeny, IdleTimeoutSeconds: timeout}
		if !reflect.DeepEqual(cfg.MCP, want) {
			t.Fatalf("MCP = %+v, want %+v", cfg.MCP, want)
		}
	}
}
