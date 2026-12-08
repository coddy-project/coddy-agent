//go:build http

package httpserver

// Godog harness for features/config_save_round_trip.feature: the settings screen's
// read-modify-write cycle (GET /coddy/config, PUT /coddy/config) over a config.yaml
// that spells its values the way operators write them, compared byte for byte with
// what lands on disk.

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

	"github.com/EvilFreelancer/coddy-agent/internal/acp"
	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/session"
	"gopkg.in/yaml.v3"
)

// spelledConfigYAML is a config kept by hand: paths under ${CODDY_HOME}, ~ and ${CWD},
// a key, a scrape token and a directory taken from the environment, quoted values, a
// flow list, a comment, and list entries that name only the fields their author cared
// about.
const spelledConfigYAML = `# yaml-language-server: $schema=https://coddy.dev/config.schema.json
# Workstation config, kept by hand.
providers:
  - name: local
    type: openai
    api_base: "http://127.0.0.1:8080/v1"
    api_key: ${CODDY_BDD_LOCAL_KEY}
  - name: spare
    type: openai
    api_key: "sk-spare" # rotated monthly
models:
  - model: local/qwen
    max_tokens: 4096
    temperature: 0.2
  - model: spare/tiny
    max_tokens: 1024
agent:
  model: local/qwen
  max_turns: 40
memory:
  dir: ${CODDY_HOME}/memory
skills:
  dirs:
    - ~/.agents/skills
    - ${CODDY_HOME}/skills
    - ${CWD}/.coddy/skills
    - ${CODDY_BDD_TEAM}/skills
logger:
  outputs: [stderr, file]
  file: ${CODDY_HOME}/coddy.log
metrics:
  enable: true
  host: 0.0.0.0
  port: 9100
  token: ${CODDY_BDD_METRICS_TOKEN}
`

type configRoundTripWorld struct {
	srv     *Server
	ts      *httptest.Server
	cfgPath string
	paths   config.Paths
	initial string
	saved   string
	// second is the document another browser read and holds on to.
	second map[string]interface{}
}

// startSpelledGateway serves spelledConfigYAML the way coddy serve would: the home is
// the --home directory (CODDY_HOME is not in the environment, so nothing but the
// loader knows what ${CODDY_HOME} stands for), and the relay's listen address is
// filled in on the live config as applyProcessOverrides in cmd/coddy/serve.go does.
func (w *configRoundTripWorld) startSpelledGateway(t *testing.T) error {
	t.Setenv(config.EnvCODDYHome, "")
	t.Setenv("CODDY_BDD_LOCAL_KEY", "sk-local")
	t.Setenv("CODDY_BDD_TEAM", "/opt/team")
	t.Setenv("CODDY_BDD_METRICS_TOKEN", "scrape-secret")
	dir := t.TempDir()
	home := filepath.Join(dir, "home")
	if err := os.MkdirAll(home, 0o755); err != nil {
		return err
	}
	paths := config.Paths{
		Home:       home,
		CWD:        filepath.Join(dir, "work"),
		ConfigPath: filepath.Join(home, "config.yaml"),
	}
	w.cfgPath = paths.ConfigPath
	w.paths = paths
	w.initial = spelledConfigYAML
	if err := os.WriteFile(w.cfgPath, []byte(spelledConfigYAML), 0o644); err != nil {
		return err
	}
	cfg, err := config.LoadWithPaths(paths)
	if err != nil {
		return err
	}
	cfg.Swarm.Host = cfg.Swarm.EffectiveHost()
	runner := func(context.Context, *session.State, []acp.ContentBlock, acp.UpdateSender) (string, error) {
		return string(acp.StopReasonEndTurn), nil
	}
	mgr := session.NewManager(cfg, noopSender{}, runner, slog.Default(), home, nil)
	w.srv = New(cfg, mgr, slog.Default(), home)
	w.ts = httptest.NewServer(w.srv.Handler())
	t.Cleanup(w.ts.Close)
	return nil
}

// read fetches the config document the settings screen edits.
func (w *configRoundTripWorld) read() (map[string]interface{}, error) {
	if w.ts == nil {
		return nil, fmt.Errorf("gateway not started")
	}
	res, err := http.Get(w.ts.URL + "/coddy/config")
	if err != nil {
		return nil, err
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("GET /coddy/config: status %d, want 200", res.StatusCode)
	}
	var doc map[string]interface{}
	if err := json.NewDecoder(res.Body).Decode(&doc); err != nil {
		return nil, err
	}
	return doc, nil
}

// save reads the config document, lets edit change it the way the form would, and
// writes the whole document back.
func (w *configRoundTripWorld) save(edit func(doc map[string]interface{}) error) error {
	doc, err := w.read()
	if err != nil {
		return err
	}
	if err := edit(doc); err != nil {
		return err
	}
	return w.put(doc)
}

// put writes doc as the settings screen does and reads the file that lands.
func (w *configRoundTripWorld) put(doc map[string]interface{}) error {
	body, err := json.Marshal(doc)
	if err != nil {
		return err
	}
	req, err := http.NewRequest(http.MethodPut, w.ts.URL+"/coddy/config", bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	put, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = put.Body.Close() }()
	if put.StatusCode != http.StatusOK {
		raw, _ := readAllString(put)
		return fmt.Errorf("PUT /coddy/config: status %d, want 200 (%s)", put.StatusCode, raw)
	}
	raw, err := os.ReadFile(w.cfgPath)
	if err != nil {
		return err
	}
	w.saved = string(raw)
	return nil
}

// withoutMetrics makes the server answer as a binary built without the metrics tag.
func (w *configRoundTripWorld) withoutMetrics() error {
	if w.srv == nil {
		return fmt.Errorf("gateway not started")
	}
	w.srv.SetUnbuiltSections([]string{"metrics"})
	return nil
}

// wantNoSection checks the form the settings screen is drawn from.
func (w *configRoundTripWorld) wantNoSection(section string) error {
	res, err := http.Get(w.ts.URL + "/coddy/config/schema")
	if err != nil {
		return err
	}
	defer func() { _ = res.Body.Close() }()
	var doc struct {
		Properties map[string]interface{} `json:"properties"`
	}
	if err := json.NewDecoder(res.Body).Decode(&doc); err != nil {
		return err
	}
	if _, offered := doc.Properties[section]; offered {
		return fmt.Errorf("GET /coddy/config/schema still offers the %q section", section)
	}
	return nil
}

func (w *configRoundTripWorld) saveUnchanged() error {
	return w.save(func(map[string]interface{}) error { return nil })
}

func (w *configRoundTripWorld) saveWithField(field string, value int) error {
	return w.save(func(doc map[string]interface{}) error {
		section, key, ok := strings.Cut(field, ".")
		if !ok {
			return fmt.Errorf("field %q must be section.key", field)
		}
		obj, _ := doc[section].(map[string]interface{})
		if obj == nil {
			return fmt.Errorf("GET /coddy/config carries no %q section", section)
		}
		obj[key] = value
		return nil
	})
}

func (w *configRoundTripWorld) useFourSpaceLayout() error {
	var doc yaml.Node
	if err := yaml.Unmarshal([]byte(w.initial), &doc); err != nil {
		return err
	}
	var encoded bytes.Buffer
	encoder := yaml.NewEncoder(&encoded)
	encoder.SetIndent(4)
	if err := encoder.Encode(&doc); err != nil {
		return err
	}
	if err := encoder.Close(); err != nil {
		return err
	}
	if doc.Kind != yaml.DocumentNode || len(doc.Content) == 0 {
		return fmt.Errorf("config document has no root mapping")
	}
	root := doc.Content[0]
	lines := strings.Split(strings.TrimSuffix(encoded.String(), "\n"), "\n")
	formatted := make([]string, 0, len(lines)+len(root.Content)/2)
	haveSection := false
	for _, line := range lines {
		if isConfigSectionLine(line, root) {
			if haveSection && formatted[len(formatted)-1] != "" {
				formatted = append(formatted, "")
			}
			haveSection = true
		}
		formatted = append(formatted, line)
	}
	w.initial = strings.Join(formatted, "\n") + "\n"
	return os.WriteFile(w.cfgPath, []byte(w.initial), 0o644)
}

func isConfigSectionLine(line string, root *yaml.Node) bool {
	if strings.HasPrefix(line, " ") || strings.HasPrefix(line, "\t") {
		return false
	}
	for i := 0; i+1 < len(root.Content); i += 2 {
		key := root.Content[i].Value
		if line == key+":" || strings.HasPrefix(line, key+": ") {
			return true
		}
	}
	return false
}

func (w *configRoundTripWorld) secondReads() error {
	doc, err := w.read()
	w.second = doc
	return err
}

// secondSaves sends back the document the second browser read long ago, with one
// value of its own changed.
func (w *configRoundTripWorld) secondSaves(field, value string) error {
	if w.second == nil {
		return fmt.Errorf("the second browser has read nothing")
	}
	section, key, ok := strings.Cut(field, ".")
	if !ok {
		return fmt.Errorf("field %q must be section.key", field)
	}
	obj, _ := w.second[section].(map[string]interface{})
	if obj == nil {
		return fmt.Errorf("the document carries no %q section", section)
	}
	obj[key] = value
	return w.put(w.second)
}

func (w *configRoundTripWorld) wantBothSaves() error {
	return w.wantSaved(strings.NewReplacer(
		"  max_turns: 40\n", "  max_turns: 42\n",
		"agent:\n  model: local/qwen\n", "agent:\n  model: spare/tiny\n",
	).Replace(w.initial))
}

func (w *configRoundTripWorld) wantUnchanged() error {
	return w.wantSaved(w.initial)
}

func (w *configRoundTripWorld) wantOneLineChanged(before, after string) error {
	if strings.Count(w.initial, before) != 1 {
		return fmt.Errorf("the fixture must carry %q exactly once", before)
	}
	return w.wantSaved(strings.Replace(w.initial, before, after, 1))
}

func (w *configRoundTripWorld) wantSaved(want string) error {
	if w.saved == want {
		return nil
	}
	return fmt.Errorf("config.yaml after the save:\n%s\nwant:\n%s", w.saved, want)
}

// saveBrowserKey writes the extension key through the Settings endpoint.
func (w *configRoundTripWorld) saveBrowserKey(key string) error {
	return w.save(func(doc map[string]interface{}) error {
		doc["browser"] = map[string]interface{}{"enable": true, "token": key}
		return nil
	})
}

// wantBrowserKey checks the key a fresh server would load from the saved file.
func (w *configRoundTripWorld) wantBrowserKey(key string) error {
	cfg, err := config.LoadWithPaths(w.paths)
	if err != nil {
		return err
	}
	if cfg.Browser.Token != key {
		return fmt.Errorf("reloaded browser key = %q, want %q", cfg.Browser.Token, key)
	}
	return nil
}

func (w *configRoundTripWorld) saveProviderKey(key string) error {
	return w.save(func(doc map[string]interface{}) error {
		providers, ok := doc["providers"].([]interface{})
		if !ok || len(providers) == 0 {
			return fmt.Errorf("GET /coddy/config carries no providers")
		}
		provider, ok := providers[0].(map[string]interface{})
		if !ok {
			return fmt.Errorf("GET /coddy/config carries an invalid provider")
		}
		provider["api_key"] = key
		return nil
	})
}

func (w *configRoundTripWorld) wantProviderKey(key string) error {
	cfg, err := config.LoadWithPaths(w.paths)
	if err != nil {
		return err
	}
	if len(cfg.Providers) == 0 || cfg.Providers[0].APIKey != key {
		return fmt.Errorf("reloaded provider key does not match the Settings input")
	}
	return nil
}

func TestConfigSaveRoundTripFeature(t *testing.T) {
	suite := godog.TestSuite{
		Name: "config_save_round_trip",
		ScenarioInitializer: func(sc *godog.ScenarioContext) {
			w := &configRoundTripWorld{}
			sc.Step(`^a coddy server whose config\.yaml spells its paths with \$\{CODDY_HOME\}, \$\{CWD\}, ~ and \$\{VAR\}$`, func() error {
				return w.startSpelledGateway(t)
			})
			sc.Step(`^the settings screen saves the browser key "([^"]*)"$`, w.saveBrowserKey)
			sc.Step(`^a fresh configuration load keeps the browser key "([^"]*)"$`, w.wantBrowserKey)
			sc.Step(`^the settings screen saves the provider key "([^"]*)"$`, w.saveProviderKey)
			sc.Step(`^a fresh configuration load keeps the provider key "([^"]*)"$`, w.wantProviderKey)
			sc.Step(`^the binary behind the server has no metrics support$`, w.withoutMetrics)
			sc.Step(`^the settings screen saves the config without changing anything$`, w.saveUnchanged)
			sc.Step(`^the settings screen saves the config with "([^"]*)" set to (\d+)$`, w.saveWithField)
			sc.Step(`^the config file uses four-space indentation and blank lines between sections$`, w.useFourSpaceLayout)
			sc.Step(`^a second browser has read the config$`, w.secondReads)
			sc.Step(`^the second browser saves what it read with "([^"]*)" set to "([^"]*)"$`, w.secondSaves)
			sc.Step(`^the settings form offers no "([^"]*)" section$`, w.wantNoSection)
			sc.Step(`^config\.yaml carries both saves and is otherwise what it was$`, w.wantBothSaves)
			sc.Step(`^config\.yaml is byte for byte what it was$`, w.wantUnchanged)
			sc.Step(`^config\.yaml is what it was with "([^"]*)" written as "([^"]*)"$`, w.wantOneLineChanged)
		},
		Options: &godog.Options{
			Format:   "pretty",
			Paths:    []string{"../../features/config_save_round_trip.feature"},
			TestingT: t,
		},
	}
	if suite.Run() != 0 {
		t.Fatal("config_save_round_trip feature failed")
	}
}
