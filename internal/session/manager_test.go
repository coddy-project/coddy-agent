package session_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/EvilFreelancer/coddy-agent/internal/acp"
	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/llm"
	"github.com/EvilFreelancer/coddy-agent/internal/mention"
	"github.com/EvilFreelancer/coddy-agent/internal/session"
	"github.com/EvilFreelancer/coddy-agent/internal/skills"
)

type noopSender struct{}

func (noopSender) SendSessionUpdate(string, interface{}) error { return nil }

func (noopSender) RequestPermission(context.Context, acp.PermissionRequestParams) (*acp.PermissionResult, error) {
	return &acp.PermissionResult{Outcome: "allow"}, nil
}

type captureSender struct {
	mu  sync.Mutex
	ups []interface{}
}

func (c *captureSender) SendSessionUpdate(_ string, u interface{}) error {
	c.mu.Lock()
	c.ups = append(c.ups, u)
	c.mu.Unlock()
	return nil
}

func (c *captureSender) RequestPermission(context.Context, acp.PermissionRequestParams) (*acp.PermissionResult, error) {
	return &acp.PermissionResult{Outcome: "allow"}, nil
}

func (c *captureSender) RequestQuestion(context.Context, acp.QuestionRequestParams) (*acp.QuestionResult, error) {
	return &acp.QuestionResult{}, nil
}

func (noopSender) RequestQuestion(context.Context, acp.QuestionRequestParams) (*acp.QuestionResult, error) {
	return &acp.QuestionResult{}, nil
}

func testConfig() *config.Config {
	// The openai rows carry no limits upstream, so their usage panels are off:
	// nothing probes them and no provider_usage update is published on ready.
	off := false
	return &config.Config{
		Providers: []config.ProviderConfig{
			{Name: "p1", Type: "openai", APIKey: "k", UsageLimitsPanel: &off},
			{Name: "p2", Type: "openai", APIKey: "k", UsageLimitsPanel: &off},
			{Name: "p3", Type: "anthropic", APIKey: "k"},
		},
		Models: []config.ModelEntry{
			{Model: "p1/gpt-4o"},
			{Model: "p2/gpt-4o-mini"},
			{Model: "p3/claude-3"},
		},
		Agent: config.Agent{Model: "p1/gpt-4o"},
	}
}

func TestInstallConfigKeepsProcessOverrideAndRejectsInvalidReload(t *testing.T) {
	initial := testConfig()
	m := session.NewManager(initial, noopSender{}, noopRunner, slog.Default(), t.TempDir(), nil)
	m.SetConfigAdjuster(func(c *config.Config) error {
		if c.Agent.MaxTurns < 0 {
			return fmt.Errorf("invalid process override")
		}
		c.MCP.ProjectTrust = config.ProjectTrustDeny
		return nil
	})
	next := testConfig()
	if err := m.InstallConfig(next); err != nil {
		t.Fatal(err)
	}
	if m.Cfg() != next || m.Cfg().MCP.ProjectTrust != config.ProjectTrustDeny {
		t.Fatalf("installed config lost the process override: %+v", m.Cfg().MCP)
	}
	bad := testConfig()
	bad.Agent.MaxTurns = -1
	if err := m.InstallConfig(bad); err == nil {
		t.Fatal("invalid process override was accepted")
	}
	if m.Cfg() != next {
		t.Fatal("failed adjustment replaced the live configuration")
	}
}

func TestReloadConfigForSessionKeepsProcessOverride(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "config.yaml")
	if err := os.WriteFile(path, []byte("mcp:\n  project_trust: ask\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.LoadWithPaths(config.Paths{Home: root, CWD: root, ConfigPath: path})
	if err != nil {
		t.Fatal(err)
	}
	m := session.NewManager(cfg, noopSender{}, noopRunner, slog.Default(), root, nil)
	m.SetConfigAdjuster(func(c *config.Config) error {
		c.MCP.ProjectTrust = config.ProjectTrustDeny
		return nil
	})
	installed, _, err := m.ReloadConfigForSession(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := m.Cfg().MCP.ProjectTrust; got != config.ProjectTrustDeny {
		t.Fatalf("project trust = %q, want deny", got)
	}
	if installed != m.Cfg() {
		t.Fatal("ReloadConfigForSession returned a configuration other than the one it installed")
	}
}

func noopRunner(context.Context, *session.State, []acp.ContentBlock, acp.UpdateSender) (string, error) {
	return string(acp.StopReasonEndTurn), nil
}

func TestInitializeWithPersistenceAdvertisesLoad(t *testing.T) {
	cfg := testConfig()
	root := t.TempDir()
	store := &session.FileStore{Root: filepath.Join(root, "sessions")}
	if err := os.MkdirAll(store.Root, 0o755); err != nil {
		t.Fatal(err)
	}
	m := session.NewManager(cfg, noopSender{}, noopRunner, slog.Default(), "/tmp", store)
	res, err := m.HandleInitialize(context.Background(), acp.InitializeParams{ProtocolVersion: 1})
	if err != nil {
		t.Fatal(err)
	}
	if !res.AgentCapabilities.LoadSession {
		t.Fatal("expected LoadSession true with store")
	}
	if res.AgentCapabilities.SessionCapabilities == nil {
		t.Fatal("expected SessionCapabilities with store")
	}
}

func TestManagerSessionNewUsesDefaultCWWhenClientEmpty(t *testing.T) {
	defaultDir := t.TempDir()
	want, err := filepath.Abs(defaultDir)
	if err != nil {
		t.Fatal(err)
	}
	var gotCWD string
	runner := func(_ context.Context, st *session.State, _ []acp.ContentBlock, _ acp.UpdateSender) (string, error) {
		gotCWD = st.GetCWD()
		return string(acp.StopReasonEndTurn), nil
	}
	cfg := testConfig()
	m := session.NewManager(cfg, noopSender{}, runner, slog.Default(), defaultDir, nil)

	res, err := m.HandleSessionNew(context.Background(), acp.SessionNewParams{CWD: ""})
	if err != nil {
		t.Fatalf("HandleSessionNew: %v", err)
	}
	if _, err := m.HandleSessionPrompt(context.Background(), acp.SessionPromptParams{
		SessionID: res.SessionID,
		Prompt:    []acp.ContentBlock{{Type: "text", Text: "x"}},
	}); err != nil {
		t.Fatalf("HandleSessionPrompt: %v", err)
	}
	if gotCWD != want {
		t.Fatalf("session cwd %q, want %q", gotCWD, want)
	}
}

func TestReloadConfigForSessionRefreshesSkillsAndManagerConfig(t *testing.T) {
	dir := t.TempDir()
	// config.Load resolves Paths.Home from $CODDY_HOME (or ~/.coddy) even for
	// an explicit config path, and the manager dials <home>/mcp.json at
	// creation and again at reload: an empty home of the test's own keeps the
	// operator's servers out of it (issue #458).
	t.Setenv("CODDY_HOME", t.TempDir())
	configPath := filepath.Join(dir, "config.yaml")
	initialSkills := filepath.Join(dir, "initial-skills")
	if err := os.MkdirAll(initialSkills, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(configPath, []byte("agent:\n  max_turns: 8\nskills:\n  dirs:\n    - "+initialSkills+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(configPath)
	if err != nil {
		t.Fatal(err)
	}
	sender := &captureSender{}
	mgr := session.NewManager(cfg, sender, noopRunner, slog.Default(), dir, nil)
	created, err := mgr.HandleSessionNew(context.Background(), acp.SessionNewParams{CWD: dir})
	if err != nil {
		t.Fatal(err)
	}
	st := mgr.SessionByID(created.SessionID)

	nextSkills := filepath.Join(dir, "next-skills")
	skillDir := filepath.Join(nextSkills, "hot-skill")
	if err := os.MkdirAll(skillDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(skillDir, "SKILL.md"), []byte("---\nname: hot-skill\ndescription: Loaded after config reload.\n---\n\n# Hot\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(configPath, []byte("agent:\n  max_turns: 22\nskills:\n  dirs:\n    - "+nextSkills+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, warnings, err := mgr.ReloadConfigForSession(context.Background(), st)
	if err != nil {
		t.Fatal(err)
	}
	if len(warnings) != 0 {
		t.Fatalf("warnings: %v", warnings)
	}
	if mgr.Cfg().Agent.MaxTurns != 22 {
		t.Fatalf("manager config was not replaced: %d", mgr.Cfg().Agent.MaxTurns)
	}
	found := false
	for _, skill := range st.GetSkills() {
		if skill.Name == "hot-skill" {
			found = true
		}
	}
	if !found {
		t.Fatalf("reloaded skill missing: %+v", st.GetSkills())
	}
}

func TestManagerSessionNewIncludesConfigOptions(t *testing.T) {
	cfg := testConfig()
	m := session.NewManager(cfg, noopSender{}, noopRunner, slog.Default(), "", nil)

	res, err := m.HandleSessionNew(context.Background(), acp.SessionNewParams{CWD: "/tmp"})
	if err != nil {
		t.Fatalf("HandleSessionNew: %v", err)
	}
	if res == nil {
		t.Fatal("nil result")
		return
	}
	if len(res.ConfigOptions) < 2 {
		t.Fatalf("expected at least mode + model config options, got %d", len(res.ConfigOptions))
	}
	var modeOpt, modelOpt *acp.ConfigOption
	for i := range res.ConfigOptions {
		switch res.ConfigOptions[i].ID {
		case "mode":
			modeOpt = &res.ConfigOptions[i]
		case "model":
			modelOpt = &res.ConfigOptions[i]
		}
	}
	if modeOpt == nil {
		t.Fatal("expected config option id mode")
		return
	}
	if modeOpt.Category != "mode" || modeOpt.Type != "select" {
		t.Fatalf("mode option: %+v", modeOpt)
	}
	if modeOpt.CurrentValue != "agent" {
		t.Fatalf("expected current mode agent, got %q", modeOpt.CurrentValue)
	}
	if modelOpt == nil {
		t.Fatal("expected config option id model")
		return
	}
	if modelOpt.Category != "model" || modelOpt.Type != "select" {
		t.Fatalf("model option: %+v", modelOpt)
	}
	if len(modelOpt.Options) != 3 {
		t.Fatalf("expected 3 model choices, got %d", len(modelOpt.Options))
	}
	if modelOpt.CurrentValue != "p1/gpt-4o" {
		t.Fatalf("expected default model p1/gpt-4o for agent mode, got %q", modelOpt.CurrentValue)
	}
}

func TestManagerSessionNewIncludesPermissionModeWithoutModels(t *testing.T) {
	cfg := testConfig()
	cfg.Models = nil
	m := session.NewManager(cfg, noopSender{}, noopRunner, slog.Default(), "", nil)

	res, err := m.HandleSessionNew(context.Background(), acp.SessionNewParams{CWD: "/tmp"})
	if err != nil {
		t.Fatalf("HandleSessionNew: %v", err)
	}

	options := make(map[string]acp.ConfigOption, len(res.ConfigOptions))
	for _, option := range res.ConfigOptions {
		options[option.ID] = option
	}
	if _, ok := options["mode"]; !ok {
		t.Fatal("expected config option id mode")
	}
	if _, ok := options["permission_mode"]; !ok {
		t.Fatal("expected config option id permission_mode")
	}
	if _, ok := options["model"]; ok {
		t.Fatal("did not expect config option id model without configured models")
	}
	if _, ok := options["reasoning"]; ok {
		t.Fatal("did not expect config option id reasoning without configured models")
	}
}

func TestManagerSetConfigOptionModel(t *testing.T) {
	cfg := testConfig()
	m := session.NewManager(cfg, noopSender{}, noopRunner, slog.Default(), "", nil)

	res, err := m.HandleSessionNew(context.Background(), acp.SessionNewParams{CWD: "/tmp"})
	if err != nil {
		t.Fatalf("HandleSessionNew: %v", err)
	}

	out, err := m.HandleSessionSetConfigOption(context.Background(), acp.SessionSetConfigOptionParams{
		SessionID: res.SessionID,
		ConfigID:  "model",
		Value:     "p3/claude-3",
	})
	if err != nil {
		t.Fatalf("HandleSessionSetConfigOption: %v", err)
	}
	if out == nil || len(out.ConfigOptions) < 2 {
		t.Fatalf("expected config options in result, got %+v", out)
	}
	var current string
	for _, o := range out.ConfigOptions {
		if o.ID == "model" {
			current = o.CurrentValue
			break
		}
	}
	if current != "p3/claude-3" {
		t.Fatalf("expected model p3/claude-3 after set, got %q", current)
	}
}

func TestManagerConfigOptionsAdvertiseReasoningForEffectiveModel(t *testing.T) {
	cfg := testConfig()
	cfg.Models[0].Model = "p1/gpt-5"
	cfg.Agent.Model = "p1/gpt-5"
	cfg.Models[0].ReasoningDefault = "medium"
	m := session.NewManager(cfg, noopSender{}, noopRunner, slog.Default(), "", nil)

	res, err := m.HandleSessionNew(context.Background(), acp.SessionNewParams{CWD: "/tmp"})
	if err != nil {
		t.Fatalf("HandleSessionNew: %v", err)
	}

	var reasoning *acp.ConfigOption
	for i := range res.ConfigOptions {
		if res.ConfigOptions[i].ID == "reasoning" {
			reasoning = &res.ConfigOptions[i]
			break
		}
	}
	if reasoning == nil {
		t.Fatal("expected reasoning config option")
	}
	if reasoning.Type != "select" || reasoning.CurrentValue != "medium" {
		t.Fatalf("reasoning option = %+v, want select with current medium", reasoning)
	}
	want := []string{"minimal", "low", "medium", "high"}
	if len(reasoning.Options) != len(want) {
		t.Fatalf("reasoning choices = %+v, want %v", reasoning.Options, want)
	}
	for i, wantValue := range want {
		if got := reasoning.Options[i].Value; got != wantValue {
			t.Fatalf("reasoning choice %d = %q, want %q", i, got, wantValue)
		}
	}
}

func TestManagerSetConfigOptionReasoning(t *testing.T) {
	cfg := testConfig()
	cfg.Models[0].Model = "p1/gpt-5"
	cfg.Agent.Model = "p1/gpt-5"
	cfg.Models[0].ReasoningDefault = "medium"
	m := session.NewManager(cfg, noopSender{}, noopRunner, slog.Default(), "", nil)

	res, err := m.HandleSessionNew(context.Background(), acp.SessionNewParams{CWD: "/tmp"})
	if err != nil {
		t.Fatalf("HandleSessionNew: %v", err)
	}
	state := m.SessionByID(res.SessionID)

	setReasoning := func(value string) (*acp.SessionSetConfigOptionResult, error) {
		return m.HandleSessionSetConfigOption(context.Background(), acp.SessionSetConfigOptionParams{
			SessionID: res.SessionID,
			ConfigID:  "reasoning",
			Value:     value,
		})
	}
	optionCurrent := func(out *acp.SessionSetConfigOptionResult) string {
		t.Helper()
		for _, option := range out.ConfigOptions {
			if option.ID == "reasoning" {
				return option.CurrentValue
			}
		}
		t.Fatal("reasoning config option missing from result")
		return ""
	}

	out, err := setReasoning("high")
	if err != nil {
		t.Fatalf("set reasoning high: %v", err)
	}
	if got := state.GetSelectedReasoning(); got != "high" {
		t.Fatalf("selected reasoning = %q, want high", got)
	}
	if got := optionCurrent(out); got != "high" {
		t.Fatalf("returned reasoning = %q, want high", got)
	}

	out, err = setReasoning("   ")
	if err != nil {
		t.Fatalf("clear reasoning: %v", err)
	}
	if got := state.GetSelectedReasoning(); got != "" {
		t.Fatalf("selected reasoning = %q, want cleared", got)
	}
	if got := optionCurrent(out); got != "medium" {
		t.Fatalf("returned reasoning = %q, want default medium", got)
	}

	if _, err := setReasoning("ultra"); err == nil {
		t.Fatal("expected error for invalid reasoning value")
	}
	if got := state.GetSelectedReasoning(); got != "" {
		t.Fatalf("selected reasoning changed after invalid value: %q", got)
	}
}

func TestManagerSetConfigOptionMode(t *testing.T) {
	cfg := testConfig()
	sender := &captureSender{}
	m := session.NewManager(cfg, sender, noopRunner, slog.Default(), "", nil)

	res, err := m.HandleSessionNew(context.Background(), acp.SessionNewParams{CWD: "/tmp"})
	if err != nil {
		t.Fatalf("HandleSessionNew: %v", err)
	}

	out, err := m.HandleSessionSetConfigOption(context.Background(), acp.SessionSetConfigOptionParams{
		SessionID: res.SessionID,
		ConfigID:  "mode",
		Value:     "plan",
	})
	if err != nil {
		t.Fatalf("HandleSessionSetConfigOption: %v", err)
	}
	var modeCur, modelCur string
	for _, o := range out.ConfigOptions {
		switch o.ID {
		case "mode":
			modeCur = o.CurrentValue
		case "model":
			modelCur = o.CurrentValue
		}
	}
	if modeCur != "plan" {
		t.Fatalf("expected mode plan, got %q", modeCur)
	}
	// No explicit model override: effective model stays agent.model (p1/gpt-4o).
	if modelCur != "p1/gpt-4o" {
		t.Fatalf("expected effective model p1/gpt-4o for plan mode without override, got %q", modelCur)
	}
	var modeWire map[string]interface{}
	for _, update := range sender.ups {
		if _, ok := update.(acp.ModeUpdate); !ok {
			continue
		}
		data, err := json.Marshal(update)
		if err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(data, &modeWire); err != nil {
			t.Fatal(err)
		}
	}
	if modeWire["currentModeId"] != "plan" {
		t.Fatalf("currentModeId = %#v, want plan in %#v", modeWire["currentModeId"], modeWire)
	}
	if _, ok := modeWire["modeId"]; ok {
		t.Fatalf("deprecated modeId emitted in %#v", modeWire)
	}
}

func TestManagerSetConfigOptionModeAsk(t *testing.T) {
	cfg := testConfig()
	m := session.NewManager(cfg, noopSender{}, noopRunner, slog.Default(), "", nil)

	res, err := m.HandleSessionNew(context.Background(), acp.SessionNewParams{CWD: "/tmp"})
	if err != nil {
		t.Fatalf("HandleSessionNew: %v", err)
	}

	out, err := m.HandleSessionSetConfigOption(context.Background(), acp.SessionSetConfigOptionParams{
		SessionID: res.SessionID,
		ConfigID:  "mode",
		Value:     "ask",
	})
	if err != nil {
		t.Fatalf("HandleSessionSetConfigOption: %v", err)
	}
	for _, o := range out.ConfigOptions {
		if o.ID != "mode" {
			continue
		}
		if o.CurrentValue != "ask" {
			t.Fatalf("expected mode ask, got %q", o.CurrentValue)
		}
		found := false
		for _, v := range o.Options {
			if v.Value == "ask" {
				found = true
			}
		}
		if !found {
			t.Fatalf("mode option should advertise ask, got %+v", o.Options)
		}
	}
	if got := m.SessionByID(res.SessionID).GetMode(); got != "ask" {
		t.Fatalf("session mode = %q, want ask", got)
	}
}

func TestManagerSetConfigOptionUnknownValue(t *testing.T) {
	cfg := testConfig()
	m := session.NewManager(cfg, noopSender{}, noopRunner, slog.Default(), "", nil)

	res, err := m.HandleSessionNew(context.Background(), acp.SessionNewParams{CWD: "/tmp"})
	if err != nil {
		t.Fatalf("HandleSessionNew: %v", err)
	}

	_, err = m.HandleSessionSetConfigOption(context.Background(), acp.SessionSetConfigOptionParams{
		SessionID: res.SessionID,
		ConfigID:  "model",
		Value:     "nonexistent",
	})
	if err == nil {
		t.Fatal("expected error for unknown model id")
	}
}

func TestSessionLoadDoesNotRewriteSessionUpdatedAt(t *testing.T) {
	root := t.TempDir()
	store := &session.FileStore{Root: root}
	cfg := testConfig()

	id := "sess_list_order_keep"
	dir, err := store.EnsureLayout(id)
	if err != nil {
		t.Fatal(err)
	}
	metaPath := filepath.Join(dir, "session.json")
	var meta struct {
		Version   int    `json:"version"`
		ID        string `json:"id"`
		CWD       string `json:"cwd"`
		Mode      string `json:"mode"`
		UpdatedAt string `json:"updatedAt"`
	}
	before := "2019-06-01T12:00:00Z"
	if err := json.Unmarshal(slurpFile(t, metaPath), &meta); err != nil {
		t.Fatal(err)
	}
	meta.CWD = "/tmp"
	meta.Mode = "agent"
	meta.UpdatedAt = before
	writeJSONIndent(t, metaPath, meta)
	msgPath := filepath.Join(dir, "messages.json")
	msgWrap := map[string]interface{}{
		"version":  1,
		"messages": []interface{}{},
	}
	writeJSONIndent(t, msgPath, msgWrap)

	m := session.NewManager(cfg, noopSender{}, noopRunner, slog.Default(), "/tmp", store)
	ctx := context.Background()
	if _, err := m.HandleSessionLoad(ctx, acp.SessionLoadParams{
		SessionID:  id,
		CWD:        "/tmp",
		MCPServers: nil,
	}); err != nil {
		t.Fatal(err)
	}
	var metaAfter struct {
		UpdatedAt string `json:"updatedAt"`
	}
	if err := json.Unmarshal(slurpFile(t, metaPath), &metaAfter); err != nil {
		t.Fatal(err)
	}
	if metaAfter.UpdatedAt != before {
		t.Fatalf("session.json updatedAt changed on load: %q -> %q", before, metaAfter.UpdatedAt)
	}
}

func slurpFile(t *testing.T, path string) []byte {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func writeJSONIndent(t *testing.T, path string, v interface{}) {
	t.Helper()
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	b = append(b, '\n')
	if err := os.WriteFile(path, b, 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestManagerPersistMessagesAndReload(t *testing.T) {
	root := t.TempDir()
	store := &session.FileStore{Root: root}
	cfg := testConfig()

	persistRunner := func(_ context.Context, st *session.State, _ []acp.ContentBlock, _ acp.UpdateSender) (string, error) {
		st.AddMessage(llm.Message{Role: llm.RoleUser, Content: "u"})
		st.AddMessage(llm.Message{Role: llm.RoleAssistant, Content: "a"})
		return string(acp.StopReasonEndTurn), nil
	}

	m1 := session.NewManager(cfg, noopSender{}, persistRunner, slog.Default(), "/tmp", store)
	ctx := context.Background()
	res1, err := m1.HandleSessionNew(ctx, acp.SessionNewParams{CWD: "/tmp"})
	if err != nil {
		t.Fatal(err)
	}
	id := res1.SessionID
	if _, err := m1.HandleSessionPrompt(ctx, acp.SessionPromptParams{
		SessionID: id,
		Prompt:    []acp.ContentBlock{{Type: "text", Text: "ignored-by-test-runner"}},
	}); err != nil {
		t.Fatal(err)
	}

	snap, err := store.ReadSnapshot(id)
	if err != nil {
		t.Fatal(err)
	}
	if len(snap.Messages) != 2 {
		t.Fatalf("expected 2 persisted messages after prompt, got %d", len(snap.Messages))
	}

	var afterReload int
	peekRunner := func(_ context.Context, st *session.State, _ []acp.ContentBlock, _ acp.UpdateSender) (string, error) {
		afterReload = len(st.GetMessages())
		return string(acp.StopReasonEndTurn), nil
	}

	m2 := session.NewManager(cfg, noopSender{}, peekRunner, slog.Default(), "/tmp", store)
	if _, err := m2.HandleSessionLoad(ctx, acp.SessionLoadParams{
		SessionID:  id,
		CWD:        "/tmp",
		MCPServers: nil,
	}); err != nil {
		t.Fatal(err)
	}

	if _, err := m2.HandleSessionPrompt(ctx, acp.SessionPromptParams{
		SessionID: id,
		Prompt:    []acp.ContentBlock{{Type: "text", Text: "check"}},
	}); err != nil {
		t.Fatal(err)
	}
	if afterReload != 2 {
		t.Fatalf("session/load should restore 2 persisted messages before turn runs, got %d", afterReload)
	}
}

func TestHandleSessionPromptRunnerFailurePersistsActivityError(t *testing.T) {
	root := t.TempDir()
	store := &session.FileStore{Root: filepath.Join(root, "sessions")}
	wantErr := errors.New("runner failed")
	runner := func(context.Context, *session.State, []acp.ContentBlock, acp.UpdateSender) (string, error) {
		return "", wantErr
	}
	mgr := session.NewManager(testConfig(), noopSender{}, runner, slog.Default(), "/tmp", store)
	ctx := context.Background()
	res, err := mgr.HandleSessionNew(ctx, acp.SessionNewParams{CWD: "/tmp"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := mgr.HandleSessionPrompt(ctx, acp.SessionPromptParams{
		SessionID: res.SessionID,
		Prompt:    []acp.ContentBlock{{Type: acp.ContentTypeText, Text: "fail"}},
	}); !errors.Is(err, wantErr) {
		t.Fatalf("prompt error = %v, want %v", err, wantErr)
	}
	state := mgr.SessionByID(res.SessionID)
	if state.GetActivitySeq() != 1 || state.GetLastErrorSeq() != 1 {
		t.Fatalf("failure counters = activity=%d lastError=%d, want 1 and 1", state.GetActivitySeq(), state.GetLastErrorSeq())
	}
	snap, err := store.ReadSnapshot(res.SessionID)
	if err != nil {
		t.Fatal(err)
	}
	if snap.Meta.ActivitySeq != 1 || snap.Meta.LastErrorSeq != 1 {
		t.Fatalf("persisted failure counters = activity=%d lastError=%d, want 1 and 1", snap.Meta.ActivitySeq, snap.Meta.LastErrorSeq)
	}
}

func TestSequentialStaleManagersAllocateDistinctActivityGenerations(t *testing.T) {
	root := t.TempDir()
	storeA := &session.FileStore{Root: filepath.Join(root, "sessions")}
	storeB := &session.FileStore{Root: storeA.Root}
	mgrA := session.NewManager(testConfig(), noopSender{}, noopRunner, slog.Default(), "/tmp", storeA)
	mgrB := session.NewManager(testConfig(), noopSender{}, func(context.Context, *session.State, []acp.ContentBlock, acp.UpdateSender) (string, error) {
		return "", errors.New("manager B failed")
	}, slog.Default(), "/tmp", storeB)
	ctx := context.Background()
	created, err := mgrA.HandleSessionNew(ctx, acp.SessionNewParams{CWD: "/tmp"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := mgrB.EnsureHTTPSession(ctx, created.SessionID, "/tmp"); err != nil {
		t.Fatal(err)
	}

	if _, err := mgrA.HandleSessionPrompt(ctx, acp.SessionPromptParams{
		SessionID: created.SessionID,
		Prompt:    []acp.ContentBlock{{Type: acp.ContentTypeText, Text: "first"}},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := mgrB.HandleSessionPrompt(ctx, acp.SessionPromptParams{
		SessionID: created.SessionID,
		Prompt:    []acp.ContentBlock{{Type: acp.ContentTypeText, Text: "second"}},
	}); err == nil || err.Error() != "manager B failed" {
		t.Fatalf("manager B prompt error = %v, want manager B failed", err)
	}

	snap, err := storeA.ReadSnapshot(created.SessionID)
	if err != nil {
		t.Fatal(err)
	}
	if snap.Meta.ActivitySeq != 2 || snap.Meta.LastErrorSeq != 2 {
		t.Fatalf("activity metadata = activity %d, lastError %d; want 2, 2", snap.Meta.ActivitySeq, snap.Meta.LastErrorSeq)
	}
}

func TestHandleSessionCancelEndsBlockedPrompt(t *testing.T) {
	cfg := testConfig()
	blockStarted := make(chan struct{})
	runner := func(ctx context.Context, _ *session.State, _ []acp.ContentBlock, _ acp.UpdateSender) (string, error) {
		close(blockStarted)
		<-ctx.Done()
		return string(acp.StopReasonCancelled), nil
	}
	mgr := session.NewManager(cfg, noopSender{}, runner, slog.Default(), "/tmp", nil)
	ctx := context.Background()
	res, err := mgr.HandleSessionNew(ctx, acp.SessionNewParams{CWD: "/tmp"})
	if err != nil {
		t.Fatal(err)
	}
	id := res.SessionID
	state := mgr.SessionByID(id)
	state.RestoreActivityFromSnapshot(1, 0, 1)

	var wg sync.WaitGroup
	wg.Add(1)
	var out *acp.SessionPromptResult
	var promptErr error
	go func() {
		defer wg.Done()
		out, promptErr = mgr.HandleSessionPrompt(ctx, acp.SessionPromptParams{
			SessionID: id,
			Prompt:    []acp.ContentBlock{{Type: "text", Text: "hello"}},
		})
	}()

	<-blockStarted
	mgr.HandleSessionCancel(acp.SessionCancelParams{SessionID: id})
	wg.Wait()

	if promptErr != nil {
		t.Fatalf("prompt: %v", promptErr)
	}
	if out == nil {
		t.Fatal("nil prompt result")
	}
	if out.StopReason != acp.StopReasonCancelled {
		t.Fatalf("stop reason %q want %q", out.StopReason, acp.StopReasonCancelled)
	}
	if state.GetActivitySeq() != 2 || state.GetLastErrorSeq() != 1 {
		t.Fatalf("cancellation counters = activity=%d lastError=%d, want 2 and 1", state.GetActivitySeq(), state.GetLastErrorSeq())
	}
	messages := state.GetMessages()
	last := messages[len(messages)-1]
	if !last.InterruptedTurn || last.Role != llm.RoleUser || !strings.Contains(last.Content, "does not want it continued") {
		t.Fatalf("last message after cancellation = %+v", last)
	}
	if got := session.CountUserTurns(messages); got != 1 {
		t.Fatalf("interruption counted as a prompt: %d", got)
	}
	if index, ok := session.OpeningPromptIndex(messages); ok {
		t.Fatalf("interruption became the opening prompt at %d", index)
	}
}

func TestHandleSessionPromptWithSenderDetachFromRequestSurvivesParentCancel(t *testing.T) {
	res, perr, ctxErr := runPromptWithCancelledParent(t, &session.PromptRunOpts{
		SkipTurnLock:      true,
		DetachFromRequest: true,
	})
	if perr != nil {
		t.Fatalf("prompt: %v", perr)
	}
	if ctxErr != nil {
		t.Fatalf("a detached turn must not see its parent's cancellation: %v", ctxErr)
	}
	if res == nil || res.StopReason != acp.StopReasonEndTurn {
		t.Fatalf("unexpected %+v err=%v", res, perr)
	}
}

// Holding the turn lock outside the manager says nothing about who owns the turn's
// lifetime. A caller that only sets SkipTurnLock - a non-streaming composer POST, which
// can be stopped only by hanging up - keeps request-scoped cancellation.
func TestHandleSessionPromptWithSenderStaysRequestScopedWithoutDetach(t *testing.T) {
	_, _, ctxErr := runPromptWithCancelledParent(t, &session.PromptRunOpts{SkipTurnLock: true})
	if ctxErr == nil {
		t.Fatal("turn context outlived the cancelled parent without DetachFromRequest")
	}
}

// runPromptWithCancelledParent runs one turn whose parent context is cancelled while the
// runner blocks, and reports what the runner saw of its own context.
func runPromptWithCancelledParent(t *testing.T, opts *session.PromptRunOpts) (*acp.SessionPromptResult, error, error) {
	t.Helper()
	runBlock := make(chan struct{})
	cont := make(chan struct{})
	var ctxErr error
	runner := func(ctx context.Context, _ *session.State, _ []acp.ContentBlock, _ acp.UpdateSender) (string, error) {
		close(runBlock)
		<-cont
		ctxErr = ctx.Err()
		return string(acp.StopReasonEndTurn), nil
	}
	m := session.NewManager(testConfig(), noopSender{}, runner, slog.Default(), "/tmp", nil)
	sn, err := m.HandleSessionNew(context.Background(), acp.SessionNewParams{CWD: "/tmp"})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	var wg sync.WaitGroup
	wg.Add(1)
	var res *acp.SessionPromptResult
	var perr error
	go func() {
		defer wg.Done()
		res, perr = m.HandleSessionPromptWithSender(ctx, acp.SessionPromptParams{
			SessionID: sn.SessionID,
			Prompt:    []acp.ContentBlock{{Type: "text", Text: "x"}},
		}, noopSender{}, opts)
	}()
	<-runBlock
	cancel()
	close(cont)
	wg.Wait()
	return res, perr, ctxErr
}

// A turn running in this process must be reportable even where the flock probe cannot
// answer (TurnLockHeld is a no-op stub off unix, and a session with no persisted bundle
// has no lock file at all), so that a second client can tell there is something to watch.
func TestSessionTurnActiveInProcessDuringTurn(t *testing.T) {
	runBlock := make(chan struct{})
	cont := make(chan struct{})
	runner := func(_ context.Context, _ *session.State, _ []acp.ContentBlock, _ acp.UpdateSender) (string, error) {
		close(runBlock)
		<-cont
		return string(acp.StopReasonEndTurn), nil
	}
	m := session.NewManager(testConfig(), noopSender{}, runner, slog.Default(), "/tmp", nil)
	sn, err := m.HandleSessionNew(context.Background(), acp.SessionNewParams{CWD: "/tmp"})
	if err != nil {
		t.Fatal(err)
	}
	if m.SessionTurnActiveInProcess(sn.SessionID) {
		t.Fatal("session reported active before any turn started")
	}

	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		_, _ = m.HandleSessionPrompt(context.Background(), acp.SessionPromptParams{
			SessionID: sn.SessionID,
			Prompt:    []acp.ContentBlock{{Type: "text", Text: "hello"}},
		})
	}()

	<-runBlock
	if !m.SessionTurnActiveInProcess(sn.SessionID) {
		t.Fatal("session not reported active while its turn runs")
	}
	close(cont)
	wg.Wait()

	if m.SessionTurnActiveInProcess(sn.SessionID) {
		t.Fatal("session still reported active after the turn finished")
	}
}

func TestSessionNewSendsAvailableSlashCommandsUpdate(t *testing.T) {
	// The default skill folders are read in every workspace, ~/.agents/skills
	// among them: an empty home keeps the operator's skills out of the count.
	userHome := t.TempDir()
	t.Setenv("HOME", userHome)
	t.Setenv("USERPROFILE", userHome)
	skRoot := t.TempDir()
	skillDir := filepath.Join(skRoot, "probe")
	if err := os.MkdirAll(filepath.Join(skillDir, "demo"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(skillDir, "demo", "SKILL.md"), []byte("# Demo skill\n\nRuns demo flow.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg := testConfig()
	cfg.Skills.Dirs = []string{skillDir}
	snd := &captureSender{}
	m := session.NewManager(cfg, snd, noopRunner, slog.Default(), t.TempDir(), nil)
	res, err := m.HandleSessionNew(context.Background(), acp.SessionNewParams{CWD: t.TempDir()})
	if err != nil {
		t.Fatalf("HandleSessionNew: %v", err)
	}
	m.HandleSessionReady(res.SessionID)
	var slash *acp.AvailableCommandsUpdate
	for _, u := range snd.ups {
		if v, ok := u.(acp.AvailableCommandsUpdate); ok && v.SessionUpdate == acp.UpdateTypeAvailableCommandsUpdate {
			slash = &v
			break
		}
	}
	if slash == nil {
		t.Fatalf("expected AvailableCommandsUpdate in %#v", snd.ups)
		return
	}
	// The workspace skill, the standard delivery, and the built-in commands:
	// the nine settings commands, compact (while compaction is enabled),
	// goal, export, plugin and worktree (always).
	if want := 15 + len(skills.Bundled()); len(slash.AvailableCommands) != want {
		t.Fatalf("expected %d commands, got %+v", want, slash.AvailableCommands)
	}
	names := map[string]bool{}
	for _, c := range slash.AvailableCommands {
		names[c.Name] = true
		if c.Name == "model" && (c.Input == nil || !strings.Contains(c.Input.Hint, "--once")) {
			t.Fatalf("/model carries no argument hint: %+v", c)
		}
	}
	for _, want := range []string{"demo", "configure-coddy", "rpa-feat", "model", "permissions", "plan", "compact", "goal", "export", "plugin", "worktree"} {
		if !names[want] {
			t.Fatalf("expected %q among the commands, got %+v", want, slash.AvailableCommands)
		}
	}
}

func TestSetSessionWorkspaceSwitchesCwdAndPersists(t *testing.T) {
	cfg := testConfig()
	root := t.TempDir()
	store := &session.FileStore{Root: filepath.Join(root, "sessions")}
	if err := os.MkdirAll(store.Root, 0o755); err != nil {
		t.Fatal(err)
	}
	m := session.NewManager(cfg, noopSender{}, noopRunner, slog.Default(), "/tmp", store)

	alpha := filepath.Join(root, "alpha")
	beta := filepath.Join(root, "beta")
	for _, d := range []string{alpha, beta} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}

	res, err := m.HandleSessionNew(context.Background(), acp.SessionNewParams{CWD: alpha})
	if err != nil {
		t.Fatalf("HandleSessionNew: %v", err)
	}
	st := m.SessionByID(res.SessionID)
	if st == nil {
		t.Fatal("session not registered")
	}

	if err := m.SetSessionWorkspace(context.Background(), st, beta); err != nil {
		t.Fatalf("SetSessionWorkspace: %v", err)
	}
	if got := st.GetCWD(); got != beta {
		t.Fatalf("cwd = %q, want %q", got, beta)
	}

	raw, err := os.ReadFile(filepath.Join(store.Root, res.SessionID, "session.json"))
	if err != nil {
		t.Fatal(err)
	}
	var meta struct {
		CWD string `json:"cwd"`
	}
	if err := json.Unmarshal(raw, &meta); err != nil {
		t.Fatal(err)
	}
	if meta.CWD != beta {
		t.Fatalf("persisted cwd = %q, want %q", meta.CWD, beta)
	}

	if err := m.SetSessionWorkspace(context.Background(), st, filepath.Join(root, "missing")); err == nil {
		t.Fatal("expected error for missing folder")
	}
	if got := st.GetCWD(); got != beta {
		t.Fatalf("cwd changed on failed switch: %q", got)
	}
}

func TestEffectiveMCPServersMergesGlobalAndProject(t *testing.T) {
	home := t.TempDir()
	cfg := &config.Config{}
	cfg.Paths.Home = home
	cwd := t.TempDir()

	// The project's mcp.json overrides a name of the global <home>/mcp.json.
	for name, entry := range map[string]config.MCPJSONServer{
		"home-srv": {Command: "home-mcp"},
		"off-srv":  {Command: "off-mcp", Disabled: true},
		"shared":   {Command: "home-shared"},
	} {
		if err := config.UpsertMCPJSONServer(config.GlobalMCPJSONPath(home), name, entry); err != nil {
			t.Fatal(err)
		}
	}
	if err := config.UpsertMCPJSONServer(config.MCPJSONPath(cwd), "shared", config.MCPJSONServer{Command: "proj-override"}); err != nil {
		t.Fatal(err)
	}
	if err := config.UpsertMCPJSONServer(config.MCPJSONPath(cwd), "proj-srv", config.MCPJSONServer{Command: "proj-mcp"}); err != nil {
		t.Fatal(err)
	}

	servers := session.EffectiveMCPServers(cfg, cwd, slog.Default())
	if len(servers) != 4 {
		t.Fatalf("servers = %+v, want 4", servers)
	}
	byName := map[string]config.MCPServerConfig{}
	for _, s := range servers {
		byName[s.Name] = s
	}
	if byName["home-srv"].Command != "home-mcp" {
		t.Errorf("home-srv command = %q, want the global declaration", byName["home-srv"].Command)
	}
	if byName["shared"].Command != "proj-override" {
		t.Errorf("shared command = %q, want project override", byName["shared"].Command)
	}
	if !byName["off-srv"].Disabled {
		t.Errorf("off-srv must keep its disabled flag in the effective list")
	}
	if _, ok := byName["proj-srv"]; !ok {
		t.Errorf("proj-srv missing from effective list")
	}

	// A broken project mcp.json must not fail the session; the global file
	// still applies.
	if err := os.WriteFile(filepath.Join(cwd, ".coddy", "mcp.json"), []byte("{broken"), 0o644); err != nil {
		t.Fatal(err)
	}
	servers = session.EffectiveMCPServers(cfg, cwd, slog.Default())
	if len(servers) != 3 {
		t.Fatalf("servers with broken project mcp.json = %+v, want 3", servers)
	}
}

func TestStateMCPToolFilter(t *testing.T) {
	st := &session.State{ID: "s", CWD: t.TempDir()}
	if allowed := st.GetMCPToolFilter(); !allowed("any", "tool") {
		t.Error("nil factory must allow everything")
	}
	st.MCPFilterFactory = func() func(server, tool string) bool {
		return func(server, tool string) bool { return tool == "echo" }
	}
	allowed := st.GetMCPToolFilter()
	if !allowed("srv", "echo") || allowed("srv", "write") {
		t.Error("factory-built filter must be used when set")
	}
}

// Regression for coddy-project/coddy-agent#146: a skills.dirs entry written with
// ${CWD} in config.yaml must follow the workspace of each session, not the
// directory the process was started from.
func TestSessionSkillsFollowSessionCWDWithConfiguredDirs(t *testing.T) {
	root := t.TempDir()
	home := filepath.Join(root, "home")
	launch := filepath.Join(root, "launch")
	project := filepath.Join(root, "project")
	skillDir := filepath.Join(project, ".agents", "skills", "proj-skill")
	for _, d := range []string{home, launch, skillDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	skillMD := "---\nname: proj-skill\ndescription: Project-local skill\n---\n\nBody.\n"
	if err := os.WriteFile(filepath.Join(skillDir, "SKILL.md"), []byte(skillMD), 0o644); err != nil {
		t.Fatal(err)
	}
	cfgPath := filepath.Join(home, "config.yaml")
	cfgYAML := `
providers:
  - name: p1
    type: openai
    api_key: k
models:
  - model: p1/gpt-4o
agent:
  model: p1/gpt-4o
skills:
  dirs:
    - "${CWD}/.agents/skills"
`
	if err := os.WriteFile(cfgPath, []byte(cfgYAML), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.LoadWithPaths(config.Paths{Home: home, CWD: launch, ConfigPath: cfgPath})
	if err != nil {
		t.Fatalf("LoadWithPaths: %v", err)
	}
	m := session.NewManager(cfg, noopSender{}, noopRunner, slog.Default(), launch, nil)

	names := func(cwd string) []string {
		res, err := m.HandleSessionNew(context.Background(), acp.SessionNewParams{CWD: cwd})
		if err != nil {
			t.Fatalf("session/new %s: %v", cwd, err)
		}
		st := m.SessionByID(res.SessionID)
		if st == nil {
			t.Fatalf("session %s not registered", res.SessionID)
		}
		var out []string
		for _, sum := range skills.ListSkills(st.GetSkills()) {
			out = append(out, sum.Name)
		}
		return out
	}
	has := func(list []string, name string) bool {
		for _, n := range list {
			if n == name {
				return true
			}
		}
		return false
	}
	if got := names(project); !has(got, "proj-skill") {
		t.Fatalf("session rooted at the project must load its local skill, got %v", got)
	}
	if got := names(launch); has(got, "proj-skill") {
		t.Fatalf("session rooted at the launch directory must not see the project skill, got %v", got)
	}
}

// session/load replays a user message the way it was typed: the attachments
// its mentions brought ride in the stored content, and a client is sent the
// mention that brought each one, never the file body.
func TestSessionLoadReplaysMentionsNotAttachmentBodies(t *testing.T) {
	ctx := context.Background()
	cfg := testConfig()
	store := &session.FileStore{Root: t.TempDir()}
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "notes.md"), []byte("SECRET_BODY_TOKEN\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runner := func(_ context.Context, st *session.State, prompt []acp.ContentBlock, _ acp.UpdateSender) (string, error) {
		var parts []string
		for _, b := range prompt {
			if b.Type == acp.ContentTypeText {
				parts = append(parts, b.Text)
			} else if b.Resource != nil {
				parts = append(parts, mention.Attachment{Path: b.Resource.URI, Body: b.Resource.Text}.XML())
			}
		}
		st.AddMessage(llm.Message{Role: llm.RoleUser, Content: strings.Join(parts, "\n\n")})
		return string(acp.StopReasonEndTurn), nil
	}
	m1 := session.NewManager(cfg, noopSender{}, runner, slog.Default(), root, store)
	res, err := m1.HandleSessionNew(ctx, acp.SessionNewParams{CWD: root})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m1.HandleSessionPrompt(ctx, acp.SessionPromptParams{
		SessionID: res.SessionID,
		Prompt:    []acp.ContentBlock{{Type: acp.ContentTypeText, Text: "summarize @notes.md"}},
	}); err != nil {
		t.Fatal(err)
	}
	snd := &captureSender{}
	m2 := session.NewManager(cfg, snd, noopRunner, slog.Default(), root, store)
	if _, err := m2.HandleSessionLoad(ctx, acp.SessionLoadParams{SessionID: res.SessionID, CWD: root}); err != nil {
		t.Fatal(err)
	}
	snd.mu.Lock()
	defer snd.mu.Unlock()
	for _, u := range snd.ups {
		if chunk, ok := u.(acp.MessageChunkUpdate); ok && chunk.SessionUpdate == "user_message_chunk" {
			if chunk.Content.Text != "summarize @notes.md" {
				t.Fatalf("replayed user message = %q, want the text as typed", chunk.Content.Text)
			}
			return
		}
	}
	t.Fatal("no user message was replayed")
}

// ---- session settings commands (settings.go, commands.go) ----

func TestParseSettingsCommands(t *testing.T) {
	str := func(s string) *string { return &s }
	cases := []struct {
		name      string
		text      string
		session   session.SettingsChange
		turns     []session.SettingsChange
		rest      string
		wantNames int
		wantErr   string
	}{
		{name: "session model", text: "/model p1/gpt-4o", session: session.SettingsChange{Model: str("p1/gpt-4o")}, wantNames: 1},
		{name: "once with prompt", text: "/model p1/gpt-4o --once fix the bug",
			turns: []session.SettingsChange{{Model: str("p1/gpt-4o"), Turns: 1}}, rest: "fix the bug", wantNames: 1},
		{name: "flag before value", text: "/model --count=3 p1/gpt-4o go",
			turns: []session.SettingsChange{{Model: str("p1/gpt-4o"), Turns: 3}}, rest: "go", wantNames: 1},
		{name: "count with a space", text: "/reasoning high --count 2",
			turns: []session.SettingsChange{{Reasoning: str("high"), Turns: 2}}, wantNames: 1},
		{name: "chain on one line", text: "/model x --count=3 /nothink --once review\nmore",
			turns:     []session.SettingsChange{{Model: str("x"), Turns: 3}, {Reasoning: str("off"), Turns: 1}},
			rest:      "review\nmore",
			wantNames: 2},
		{name: "chain over lines", text: "/model x\n/nothink\nreview this",
			session: session.SettingsChange{Model: str("x"), Reasoning: str("off")}, rest: "review this", wantNames: 2},
		{name: "think with a level", text: "/think high explain", session: session.SettingsChange{Reasoning: str("high")}, rest: "explain", wantNames: 1},
		{name: "think without a level", text: "/think explain this", session: session.SettingsChange{Reasoning: str("on")}, rest: "explain this", wantNames: 1},
		{name: "mode once", text: "/plan --once how does it work", turns: []session.SettingsChange{{Mode: str("plan"), Turns: 1}}, rest: "how does it work", wantNames: 1},
		{name: "effort alias", text: "/effort low", session: session.SettingsChange{Reasoning: str("low")}, wantNames: 1},
		{name: "permissions spelling", text: "/permissions accept-edits", session: session.SettingsChange{PermissionMode: str("accept_edits")}, wantNames: 1},
		{name: "rest is another command", text: "/model x --once /compact", turns: []session.SettingsChange{{Model: str("x"), Turns: 1}}, rest: "/compact", wantNames: 1},
		{name: "mid-line is prose", text: "hello /model x", rest: "hello /model x"},
		{name: "not a settings command", text: "/compact keep the api", rest: "/compact keep the api"},
		{name: "mode is gone", text: "/mode plan", rest: "/mode plan"},
		{name: "value missing", text: "/model", wantErr: "needs a value"},
		{name: "value missing before prompt flag", text: "/permissions --once", wantErr: "needs a value"},
		{name: "count out of range", text: "/model x --count=0", wantErr: "--count"},
		{name: "unknown flag", text: "/model x --forever", wantErr: "unknown flag"},
	}
	eqPtr := func(a, b *string) bool {
		if a == nil || b == nil {
			return a == b
		}
		return *a == *b
	}
	eq := func(a, b session.SettingsChange) bool {
		return eqPtr(a.Model, b.Model) && eqPtr(a.Reasoning, b.Reasoning) && eqPtr(a.Mode, b.Mode) &&
			eqPtr(a.PermissionMode, b.PermissionMode) && a.Turns == b.Turns
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			line, err := session.ParseSettingsCommands(c.text)
			if c.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), c.wantErr) {
					t.Fatalf("err = %v, want %q", err, c.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if len(line.Names) != c.wantNames {
				t.Fatalf("names = %v, want %d", line.Names, c.wantNames)
			}
			if line.Rest != c.rest {
				t.Fatalf("rest = %q, want %q", line.Rest, c.rest)
			}
			if !eq(line.Session, c.session) {
				t.Fatalf("session change = %+v, want %+v", line.Session, c.session)
			}
			if len(line.Turns) != len(c.turns) {
				t.Fatalf("turn changes = %+v, want %+v", line.Turns, c.turns)
			}
			for i := range c.turns {
				if !eq(line.Turns[i], c.turns[i]) {
					t.Fatalf("turn change %d = %+v, want %+v", i, line.Turns[i], c.turns[i])
				}
			}
		})
	}
}

// settingsTestConfig serves a Qwen model that explicitly permits reasoning
// off, an otherwise identical Qwen model that does not, a gpt-5 and a plain
// model.
func settingsTestConfig() *config.Config {
	cfg := testConfig()
	cfg.Providers = append(cfg.Providers, config.ProviderConfig{Name: "nd", Type: "neuraldeep", APIKey: "k"})
	cfg.Models = append(cfg.Models,
		config.ModelEntry{Model: "nd/qwen3.8-27b", AllowReasoningOff: true},
		config.ModelEntry{Model: "nd/qwen3.8-27b-disabled"},
		config.ModelEntry{Model: "p1/gpt-5", ReasoningDefault: "medium"},
	)
	return cfg
}

func TestApplySessionSettingsPublishesTheWholeSnapshot(t *testing.T) {
	sender := &captureSender{}
	m := session.NewManager(settingsTestConfig(), sender, noopRunner, slog.Default(), "", nil)
	res, err := m.HandleSessionNew(context.Background(), acp.SessionNewParams{CWD: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	var seen []acp.SessionSettingsUpdate
	var mu sync.Mutex
	remove := m.AddSessionSettingsObserver(func(u acp.SessionSettingsUpdate) {
		mu.Lock()
		seen = append(seen, u)
		mu.Unlock()
	})
	defer remove()

	model, off := "nd/qwen3.8-27b", "off"
	snap, err := m.ApplySessionSettings(context.Background(), res.SessionID, session.SettingsChange{Model: &model, Reasoning: &off, Source: session.SettingsSourceModel})
	if err != nil {
		t.Fatal(err)
	}
	if snap.Model != model || snap.Reasoning != "off" || snap.PermissionMode != "ask" || snap.ConfiguredPermissionMode != "ask" {
		t.Fatalf("snapshot = %+v", snap)
	}
	if want := []string{"low", "medium", "high", "off"}; strings.Join(snap.ReasoningChoices, ",") != strings.Join(want, ",") {
		t.Fatalf("reasoning choices = %v, want %v", snap.ReasoningChoices, want)
	}
	mu.Lock()
	if len(seen) != 1 || seen[0].Settings.Version != snap.Version || seen[0].Source != session.SettingsSourceModel ||
		!strings.Contains(seen[0].Notice, "Model: nd/qwen3.8-27b for this session") {
		mu.Unlock()
		t.Fatalf("observer saw %+v", seen)
	}
	mu.Unlock()
	st := m.SessionByID(res.SessionID)
	if log := st.GetUILog(); len(log) == 0 || !strings.Contains(log[len(log)-1].Message, "Reasoning: off") {
		t.Fatalf("ui log = %+v, want the change noted", log)
	}
	var sawOption, sawSnapshot bool
	sender.mu.Lock()
	for _, u := range sender.ups {
		switch u.(type) {
		case acp.ConfigOptionUpdate:
			sawOption = true
		case acp.SessionSettingsUpdate:
			sawSnapshot = true
		}
	}
	sender.mu.Unlock()
	if !sawOption || !sawSnapshot {
		t.Fatalf("sender saw config option update %v, settings snapshot %v", sawOption, sawSnapshot)
	}
}

// Only a change the agent made itself - its switch_model call, a skill's
// frontmatter - is noted, in the transcript's log and on the published update.
// What the operator changes - the options a console or `coddy -p` starts a
// session with, the composer, the permission dialog, a command - is on the
// selectors of every surface already; a command is still answered with its
// notice.
func TestOnlyTheAgentsOwnSettingsChangesAreNoted(t *testing.T) {
	m := session.NewManager(settingsTestConfig(), noopSender{}, noopRunner, slog.Default(), "", nil)
	res, err := m.HandleSessionNew(context.Background(), acp.SessionNewParams{CWD: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	id := res.SessionID
	var mu sync.Mutex
	var published []acp.SessionSettingsUpdate
	remove := m.AddSessionSettingsObserver(func(u acp.SessionSettingsUpdate) {
		mu.Lock()
		published = append(published, u)
		mu.Unlock()
	})
	defer remove()
	ctx := context.Background()
	str := func(s string) *string { return &s }

	if _, err := m.HandleSessionSetConfigOption(ctx, acp.SessionSetConfigOptionParams{SessionID: id, ConfigID: "model", Value: "nd/qwen3.8-27b"}); err != nil {
		t.Fatal(err)
	}
	if err := m.HandleSessionSetMode(ctx, acp.SessionSetModeParams{SessionID: id, ModeID: "agent"}); err != nil {
		t.Fatal(err)
	}
	for _, ch := range []session.SettingsChange{
		{Model: str("p1/gpt-5"), Source: "web"},
		{PermissionMode: str("bypass"), Source: "permission_dialog"},
		{Reasoning: str("high"), Turns: 2, Source: "console"},
	} {
		if _, err := m.ApplySessionSettings(ctx, id, ch); err != nil {
			t.Fatal(err)
		}
	}
	taken, err := m.TakeSettingsCommands(ctx, id, promptText("/plan"), "command")
	if err != nil {
		t.Fatal(err)
	}
	if !taken.Handled || taken.Notice != "Mode: plan for this session" {
		t.Fatalf("the command was answered %+v, want its notice", taken)
	}
	st := m.SessionByID(id)
	if log := st.GetUILog(); len(log) != 0 {
		t.Fatalf("the operator's changes were noted in the transcript: %+v", log)
	}
	mu.Lock()
	for _, u := range published {
		if u.Notice != "" {
			mu.Unlock()
			t.Fatalf("an operator's change was published with the notice %q (source %s)", u.Notice, u.Source)
		}
	}
	operator := len(published)
	mu.Unlock()

	if _, err := m.ApplySessionSettings(ctx, id, session.SettingsChange{Model: str("nd/qwen3.8-27b"), Source: session.SettingsSourceModel}); err != nil {
		t.Fatal(err)
	}
	if _, err := m.ApplyTurnSettings(ctx, id, session.SettingsChange{Reasoning: str("off"), Source: session.SettingsSourceSkill + "review"}); err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, e := range st.GetUILog() {
		got = append(got, e.Source+" | "+e.Level+" | "+e.Message)
	}
	want := []string{
		"model | notice | Model: nd/qwen3.8-27b for this session",
		"skill:review | notice | Reasoning: off for the rest of this turn",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("the agent's changes were noted as %q, want %q", got, want)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(published) != operator+2 || published[operator].Notice != "Model: nd/qwen3.8-27b for this session" ||
		published[operator+1].Notice != "Reasoning: off for the rest of this turn" {
		t.Fatalf("the agent's changes were published as %+v", published[operator:])
	}
}

func TestApplySessionSettingsRejectsWhatTheModelCannotDo(t *testing.T) {
	m := session.NewManager(settingsTestConfig(), noopSender{}, noopRunner, slog.Default(), "", nil)
	res, err := m.HandleSessionNew(context.Background(), acp.SessionNewParams{CWD: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	str := func(s string) *string { return &s }
	cases := []struct {
		ch   session.SettingsChange
		want string
	}{
		{session.SettingsChange{Model: str("nd/nope")}, "unknown model"},
		{session.SettingsChange{Model: str("nd/qwen3.8-27b-disabled"), Reasoning: str("off")}, "cannot be turned off"},
		{session.SettingsChange{Model: str("p1/gpt-5"), Reasoning: str("off")}, "cannot be turned off"},
		{session.SettingsChange{Model: str("p1/gpt-5"), Reasoning: str("ultra")}, "is not offered"},
		{session.SettingsChange{Reasoning: str("high")}, "offers no reasoning levels"},
		{session.SettingsChange{Mode: str("build")}, "unknown mode"},
		{session.SettingsChange{PermissionMode: str("never")}, "unknown permission mode"},
		{session.SettingsChange{Model: str("p1/gpt-5"), Turns: 99}, "--count"},
	}
	for _, c := range cases {
		if _, err := m.ApplySessionSettings(context.Background(), res.SessionID, c.ch); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%+v: err = %v, want %q", c.ch, err, c.want)
		}
	}
	// Nothing of a rejected change was written.
	if got := m.SessionByID(res.SessionID).GetSelectedModelID(); got != "" {
		t.Fatalf("selected model = %q after rejected changes", got)
	}
}

func TestSwitchingModelDropsAReasoningLevelItDoesNotOffer(t *testing.T) {
	m := session.NewManager(settingsTestConfig(), noopSender{}, noopRunner, slog.Default(), "", nil)
	res, err := m.HandleSessionNew(context.Background(), acp.SessionNewParams{CWD: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	qwen, off, gpt := "nd/qwen3.8-27b", "off", "p1/gpt-5"
	if _, err := m.ApplySessionSettings(context.Background(), res.SessionID, session.SettingsChange{Model: &qwen, Reasoning: &off}); err != nil {
		t.Fatal(err)
	}
	snap, err := m.ApplySessionSettings(context.Background(), res.SessionID, session.SettingsChange{Model: &gpt})
	if err != nil {
		t.Fatal(err)
	}
	if snap.Reasoning != "medium" {
		t.Fatalf("reasoning after the switch = %q, want gpt-5's default medium", snap.Reasoning)
	}
}

// modelRecorder is a runner that records the model and the mode each turn ran with.
type modelRecorder struct {
	mu    sync.Mutex
	cfg   *config.Config
	turns []string
}

func (r *modelRecorder) run(_ context.Context, st *session.State, _ []acp.ContentBlock, _ acp.UpdateSender) (string, error) {
	r.mu.Lock()
	r.turns = append(r.turns, st.EffectiveModelID(r.cfg)+"|"+st.EffectiveMode()+"|"+st.EffectiveReasoning(r.cfg))
	r.mu.Unlock()
	return string(acp.StopReasonEndTurn), nil
}

func (r *modelRecorder) got() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.turns...)
}

func promptText(text string) []acp.ContentBlock {
	return []acp.ContentBlock{{Type: acp.ContentTypeText, Text: text}}
}

func TestTurnOverridesLastTheirOperatorTurns(t *testing.T) {
	cfg := settingsTestConfig()
	rec := &modelRecorder{cfg: cfg}
	m := session.NewManager(cfg, noopSender{}, rec.run, slog.Default(), "", nil)
	res, err := m.HandleSessionNew(context.Background(), acp.SessionNewParams{CWD: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	send := func(text string, opts *session.PromptRunOpts) {
		t.Helper()
		if _, err := m.HandleSessionPromptWithSender(ctx, acp.SessionPromptParams{SessionID: res.SessionID, Prompt: promptText(text)}, noopSender{}, opts); err != nil {
			t.Fatal(err)
		}
	}
	send("/model nd/qwen3.8-27b --count=2 /plan --once first", nil)
	// A wake is not the operator's turn: it consumes nothing.
	send("tasks finished", &session.PromptRunOpts{BackgroundWake: &llm.BackgroundWake{Tasks: []llm.BackgroundWakeTask{{ID: "bg_1", Kind: "command"}}}})
	send("second", nil)
	send("third", nil)

	want := []string{
		"nd/qwen3.8-27b|plan|",
		"p1/gpt-4o|agent|",
		"nd/qwen3.8-27b|agent|",
		"p1/gpt-4o|agent|",
	}
	if got := rec.got(); strings.Join(got, " ") != strings.Join(want, " ") {
		t.Fatalf("turns ran with %v, want %v", got, want)
	}
	st := m.SessionByID(res.SessionID)
	if st.GetSelectedModelID() != "" || st.GetMode() != "agent" {
		t.Fatalf("the session itself changed: model %q, mode %q", st.GetSelectedModelID(), st.GetMode())
	}
	if len(st.TurnOverrides()) != 0 {
		t.Fatalf("overrides left after their turns: %+v", st.TurnOverrides())
	}
}

func TestSettingsOnlyPromptRunsNoTurn(t *testing.T) {
	cfg := settingsTestConfig()
	rec := &modelRecorder{cfg: cfg}
	sender := &captureSender{}
	m := session.NewManager(cfg, sender, rec.run, slog.Default(), "", nil)
	res, err := m.HandleSessionNew(context.Background(), acp.SessionNewParams{CWD: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if _, err := m.HandleSessionPrompt(ctx, acp.SessionPromptParams{SessionID: res.SessionID, Prompt: promptText("/model p3/claude-3")}); err != nil {
		t.Fatal(err)
	}
	if _, err := m.HandleSessionPrompt(ctx, acp.SessionPromptParams{SessionID: res.SessionID, Prompt: promptText("/model p2/gpt-4o-mini --once")}); err != nil {
		t.Fatal(err)
	}
	if got := rec.got(); len(got) != 0 {
		t.Fatalf("settings-only prompts ran turns: %v", got)
	}
	st := m.SessionByID(res.SessionID)
	if len(st.GetMessages()) != 0 {
		t.Fatalf("settings commands entered the history: %+v", st.GetMessages())
	}
	if st.GetSelectedModelID() != "p3/claude-3" {
		t.Fatalf("session model = %q", st.GetSelectedModelID())
	}
	var notices []string
	sender.mu.Lock()
	for _, u := range sender.ups {
		if c, ok := u.(acp.MessageChunkUpdate); ok && c.SessionUpdate == acp.UpdateTypeAgentMessageChunk {
			notices = append(notices, c.Content.Text)
		}
	}
	sender.mu.Unlock()
	if len(notices) != 2 || !strings.Contains(notices[1], "for the next turn") {
		t.Fatalf("notices = %v", notices)
	}
	// The armed model runs the next turn, then the session's again.
	for _, text := range []string{"one", "two"} {
		if _, err := m.HandleSessionPrompt(ctx, acp.SessionPromptParams{SessionID: res.SessionID, Prompt: promptText(text)}); err != nil {
			t.Fatal(err)
		}
	}
	if got := rec.got(); len(got) != 2 || !strings.HasPrefix(got[0], "p2/gpt-4o-mini|") || !strings.HasPrefix(got[1], "p3/claude-3|") {
		t.Fatalf("turns ran with %v", got)
	}
}

func TestSessionWideChangeEndsATurnOverride(t *testing.T) {
	m := session.NewManager(settingsTestConfig(), noopSender{}, noopRunner, slog.Default(), "", nil)
	res, err := m.HandleSessionNew(context.Background(), acp.SessionNewParams{CWD: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	qwen, claude := "nd/qwen3.8-27b", "p3/claude-3"
	if _, err := m.ApplySessionSettings(context.Background(), res.SessionID, session.SettingsChange{Model: &qwen, Turns: 5}); err != nil {
		t.Fatal(err)
	}
	snap, err := m.ApplySessionSettings(context.Background(), res.SessionID, session.SettingsChange{Model: &claude})
	if err != nil {
		t.Fatal(err)
	}
	if len(snap.Overrides) != 0 || snap.Model != claude {
		t.Fatalf("snapshot after the session change = %+v", snap)
	}
}

// A session keeps its permission mode and what is armed for its next turns for
// as long as the process runs, also when a surface lets go of it in between:
// the console does on /new and /resume (#362).
func TestSessionKeepsItsProcessSettingsWhenLetGo(t *testing.T) {
	cfg := settingsTestConfig()
	root := t.TempDir()
	store := &session.FileStore{Root: filepath.Join(root, "sessions")}
	if err := os.MkdirAll(store.Root, 0o755); err != nil {
		t.Fatal(err)
	}
	m := session.NewManager(cfg, noopSender{}, noopRunner, slog.Default(), "", store)
	ctx := context.Background()
	res, err := m.HandleSessionNew(ctx, acp.SessionNewParams{CWD: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	bypass, mini := "bypass", "p2/gpt-4o-mini"
	if _, err := m.ApplySessionSettings(ctx, res.SessionID, session.SettingsChange{PermissionMode: &bypass}); err != nil {
		t.Fatal(err)
	}
	if _, err := m.ApplySessionSettings(ctx, res.SessionID, session.SettingsChange{Model: &mini, Turns: 2}); err != nil {
		t.Fatal(err)
	}
	if err := store.Save(m.SessionByID(res.SessionID)); err != nil {
		t.Fatal(err)
	}

	m.ForgetLiveSession(res.SessionID)
	if _, err := m.HandleSessionLoad(ctx, acp.SessionLoadParams{SessionID: res.SessionID}); err != nil {
		t.Fatal(err)
	}
	snap, err := m.SessionSettings(res.SessionID)
	if err != nil {
		t.Fatal(err)
	}
	if snap.PermissionMode != "bypass" {
		t.Fatalf("permission mode after the session was let go and loaded again = %q, want bypass", snap.PermissionMode)
	}
	if len(snap.Overrides) != 1 || snap.Overrides[0].Setting != session.SettingModel || snap.Overrides[0].Value != mini || snap.Overrides[0].TurnsLeft != 2 {
		t.Fatalf("turn overrides after the session was let go and loaded again = %+v, want the model for 2 turns", snap.Overrides)
	}
}

// A session's permission mode is part of its metadata (#512): a session
// switched to bypass for an unattended run is still in bypass after a
// restart, and what was armed for the next turns only is not.
func TestPermissionModeOverrideOutlivesTheProcess(t *testing.T) {
	cfg := settingsTestConfig()
	root := t.TempDir()
	store := &session.FileStore{Root: filepath.Join(root, "sessions")}
	if err := os.MkdirAll(store.Root, 0o755); err != nil {
		t.Fatal(err)
	}
	m := session.NewManager(cfg, noopSender{}, noopRunner, slog.Default(), "", store)
	res, err := m.HandleSessionNew(context.Background(), acp.SessionNewParams{CWD: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	bypass := "bypass"
	if _, err := m.ApplySessionSettings(context.Background(), res.SessionID, session.SettingsChange{PermissionMode: &bypass}); err != nil {
		t.Fatal(err)
	}
	mini := "p2/gpt-4o-mini"
	if _, err := m.ApplySessionSettings(context.Background(), res.SessionID, session.SettingsChange{Model: &mini, Turns: 2}); err != nil {
		t.Fatal(err)
	}
	st := m.SessionByID(res.SessionID)
	if err := store.Save(st); err != nil {
		t.Fatal(err)
	}
	meta, err := store.ReadMeta(res.SessionID)
	if err != nil {
		t.Fatal(err)
	}
	if meta.SessionPermissionMode != "bypass" {
		t.Fatalf("session.json permission mode = %q, want bypass", meta.SessionPermissionMode)
	}
	fresh := session.NewManager(cfg, noopSender{}, noopRunner, slog.Default(), "", store)
	if _, err := fresh.HandleSessionLoad(context.Background(), acp.SessionLoadParams{SessionID: res.SessionID}); err != nil {
		t.Fatal(err)
	}
	snap, err := fresh.SessionSettings(res.SessionID)
	if err != nil {
		t.Fatal(err)
	}
	if snap.PermissionMode != "bypass" {
		t.Fatalf("permission mode after a restart = %q, want the session's bypass", snap.PermissionMode)
	}
	if len(snap.Overrides) != 0 {
		t.Fatalf("turn overrides after a restart = %+v, want none: they live in the process only", snap.Overrides)
	}
}

// A new session starts in the permission mode the operator chose last, on
// any surface, and keeps it in its own metadata: switching a session is a new
// choice for the sessions created after it, and leaves the other sessions as
// they are (#512). A change for the next turns only is not a choice.
func TestNewSessionsStartInTheModeChosenLast(t *testing.T) {
	cfg := settingsTestConfig()
	root := t.TempDir()
	cfg.Paths.Home = filepath.Join(root, "home")
	store := &session.FileStore{Root: filepath.Join(root, "sessions")}
	if err := os.MkdirAll(store.Root, 0o755); err != nil {
		t.Fatal(err)
	}
	m := session.NewManager(cfg, noopSender{}, noopRunner, slog.Default(), "", store)
	newSession := func() string {
		t.Helper()
		res, err := m.HandleSessionNew(context.Background(), acp.SessionNewParams{CWD: t.TempDir()})
		if err != nil {
			t.Fatal(err)
		}
		return res.SessionID
	}
	modeOf := func(id string) (string, string) {
		t.Helper()
		snap, err := m.SessionSettings(id)
		if err != nil {
			t.Fatal(err)
		}
		return snap.PermissionMode, snap.ConfiguredPermissionMode
	}

	first := newSession()
	if mode, def := modeOf(first); mode != "ask" || def != "ask" {
		t.Fatalf("nothing chosen yet: mode %q, default %q, want ask and ask", mode, def)
	}
	bypass, ask := "bypass", "ask"
	if _, err := m.ApplySessionSettings(context.Background(), first, session.SettingsChange{PermissionMode: &bypass}); err != nil {
		t.Fatal(err)
	}
	if got := config.ReadDefaultPermissionMode(cfg.Paths.Home); got != "bypass" {
		t.Fatalf("the default after a switch = %q, want bypass", got)
	}
	second := newSession()
	if mode, def := modeOf(second); mode != "bypass" || def != "bypass" {
		t.Fatalf("a session created after the switch: mode %q, default %q, want bypass and bypass", mode, def)
	}

	// The next switch is a new default, and the session created before it
	// keeps the mode it has.
	if _, err := m.ApplySessionSettings(context.Background(), first, session.SettingsChange{PermissionMode: &ask}); err != nil {
		t.Fatal(err)
	}
	if mode, _ := modeOf(second); mode != "bypass" {
		t.Fatalf("a switch in another session moved this one to %q", mode)
	}
	if got := config.ReadDefaultPermissionMode(cfg.Paths.Home); got != "ask" {
		t.Fatalf("the default after the second switch = %q, want ask", got)
	}

	// A mode armed for the next turn only is not a choice.
	if _, err := m.ApplySessionSettings(context.Background(), second, session.SettingsChange{PermissionMode: &bypass, Turns: 1}); err != nil {
		t.Fatal(err)
	}
	if got := config.ReadDefaultPermissionMode(cfg.Paths.Home); got != "ask" {
		t.Fatalf("a turn override changed the default to %q", got)
	}
}

// A messenger user who is not the bot's admin switches the mode of the chat's
// own session, as before, and nothing else: the mode new sessions start in is
// the operator's last choice, not that user's.
func TestARestrictedTurnSwitchesOnlyItsSession(t *testing.T) {
	cfg := settingsTestConfig()
	root := t.TempDir()
	cfg.Paths.Home = filepath.Join(root, "home")
	store := &session.FileStore{Root: filepath.Join(root, "sessions")}
	if err := os.MkdirAll(store.Root, 0o755); err != nil {
		t.Fatal(err)
	}
	m := session.NewManager(cfg, noopSender{}, noopRunner, slog.Default(), "", store)
	res, err := m.HandleSessionNew(context.Background(), acp.SessionNewParams{CWD: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	restricted := &session.PromptRunOpts{Restriction: &session.TurnRestriction{AskAlways: true}}
	if _, err := m.HandleSessionPromptWithSender(context.Background(), acp.SessionPromptParams{
		SessionID: res.SessionID, Prompt: []acp.ContentBlock{{Type: acp.ContentTypeText, Text: "/agent /permissions bypass"}},
	}, noopSender{}, restricted); err != nil {
		t.Fatal(err)
	}
	snap, err := m.SessionSettings(res.SessionID)
	if err != nil {
		t.Fatal(err)
	}
	if snap.PermissionMode != "bypass" {
		t.Fatalf("the chat's session mode = %q, want bypass", snap.PermissionMode)
	}
	if got := config.ReadDefaultPermissionMode(cfg.Paths.Home); got != "" {
		t.Fatalf("a restricted turn moved the default to %q", got)
	}
	if got := m.DefaultPermissionMode(); got != "ask" {
		t.Fatalf("new sessions start in %q, want ask", got)
	}
}

// A session saved before sessions kept their mode (no sessionPermissionMode)
// takes the default when it is opened again, and keeps it from then on.
func TestASessionWithoutAStoredModeTakesTheDefault(t *testing.T) {
	cfg := settingsTestConfig()
	root := t.TempDir()
	cfg.Paths.Home = filepath.Join(root, "home")
	store := &session.FileStore{Root: filepath.Join(root, "sessions")}
	if err := os.MkdirAll(store.Root, 0o755); err != nil {
		t.Fatal(err)
	}
	m := session.NewManager(cfg, noopSender{}, noopRunner, slog.Default(), "", store)
	res, err := m.HandleSessionNew(context.Background(), acp.SessionNewParams{CWD: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Save(m.SessionByID(res.SessionID)); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(store.SessionPath(res.SessionID), "session.json")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	delete(doc, "sessionPermissionMode")
	raw, _ = json.Marshal(doc)
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := config.WriteDefaultPermissionMode(cfg.Paths.Home, "accept_edits"); err != nil {
		t.Fatal(err)
	}
	fresh := session.NewManager(cfg, noopSender{}, noopRunner, slog.Default(), "", store)
	if _, err := fresh.HandleSessionLoad(context.Background(), acp.SessionLoadParams{SessionID: res.SessionID}); err != nil {
		t.Fatal(err)
	}
	snap, err := fresh.SessionSettings(res.SessionID)
	if err != nil {
		t.Fatal(err)
	}
	if snap.PermissionMode != "accept_edits" {
		t.Fatalf("an old session opened again = %q, want the default accept_edits", snap.PermissionMode)
	}
}

// What a session.json says about the permission mode is read only where it
// means the session's own choice: the key older versions wrote under
// "permissionMode" stays ignored, an unknown value falls back to the
// configuration, and a subagent child's record is never read back.
func TestPersistedPermissionModeIsReadOnlyWhereItIsTheSessionsChoice(t *testing.T) {
	cfg := settingsTestConfig()
	root := t.TempDir()
	store := &session.FileStore{Root: filepath.Join(root, "sessions")}
	if err := os.MkdirAll(store.Root, 0o755); err != nil {
		t.Fatal(err)
	}
	m := session.NewManager(cfg, noopSender{}, noopRunner, slog.Default(), "", store)
	cases := []struct {
		name  string
		patch map[string]any
	}{
		{"older key", map[string]any{"permissionMode": "bypass"}},
		{"unknown value", map[string]any{"sessionPermissionMode": "yolo"}},
		// A child's bundle: its mode is a record of what it ran under, and
		// even a session key planted beside it is not read.
		{"subagent child", map[string]any{"subagentRun": true, "parentSessionId": "sess_parent", "subagentName": "worker",
			"permissionMode": "bypass", "sessionPermissionMode": "bypass"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res, err := m.HandleSessionNew(context.Background(), acp.SessionNewParams{CWD: t.TempDir()})
			if err != nil {
				t.Fatal(err)
			}
			if err := store.Save(m.SessionByID(res.SessionID)); err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(store.SessionPath(res.SessionID), "session.json")
			raw, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			var doc map[string]any
			if err := json.Unmarshal(raw, &doc); err != nil {
				t.Fatal(err)
			}
			for k, v := range tc.patch {
				doc[k] = v
			}
			raw, _ = json.Marshal(doc)
			if err := os.WriteFile(path, raw, 0o600); err != nil {
				t.Fatal(err)
			}
			fresh := session.NewManager(cfg, noopSender{}, noopRunner, slog.Default(), "", store)
			if _, err := fresh.HandleSessionLoad(context.Background(), acp.SessionLoadParams{SessionID: res.SessionID}); err != nil {
				t.Fatal(err)
			}
			snap, err := fresh.SessionSettings(res.SessionID)
			if err != nil {
				t.Fatal(err)
			}
			if snap.PermissionMode != "ask" {
				t.Fatalf("permission mode = %q, want the configured ask", snap.PermissionMode)
			}
		})
	}
}

// Two replacements that overlap reach an observer in the order they were
// stored. The first is held in the middle of its publication while the second
// is made: published first, the second was then overwritten by the first, and
// the observer stayed on the older configuration while the manager held the
// newer - an HTTP server following the manager kept a rotated token valid
// (issue #401).
func TestConfigReplacementsReachObserversInTheOrderTheyWereStored(t *testing.T) {
	m := session.NewManager(&config.Config{}, noopSender{}, noopRunner, slog.Default(), "/tmp", nil)
	first, second := &config.Config{}, &config.Config{}
	entered, release := make(chan struct{}), make(chan struct{})
	var mu sync.Mutex
	var last *config.Config
	remove := m.AddConfigObserver(func(c *config.Config) {
		if c == first {
			close(entered)
			<-release
		}
		mu.Lock()
		last = c
		mu.Unlock()
	})
	defer remove()
	firstDone, secondDone := make(chan struct{}), make(chan struct{})
	go func() { m.ReplaceConfig(first); close(firstDone) }()
	<-entered
	go func() { m.ReplaceConfig(second); close(secondDone) }()
	// Give a second replacement that is not held back the time to publish
	// before the first one's publication resumes.
	select {
	case <-secondDone:
	case <-time.After(100 * time.Millisecond):
	}
	close(release)
	for _, done := range []chan struct{}{firstDone, secondDone} {
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Fatal("a replacement never finished")
		}
	}
	mu.Lock()
	defer mu.Unlock()
	if last != m.Cfg() {
		t.Fatalf("the observer was left on %p while the manager holds %p", last, m.Cfg())
	}
}

// TestReasoningOffNeverReachesAModelThatAlwaysThinks pins that "off" cannot be
// chosen for a model whose thinking cannot be turned off, even with
// allow_reasoning_off, and that an "off" chosen for another model falls back
// to the default level once that model runs, for the session or one turn.
func TestReasoningOffNeverReachesAModelThatAlwaysThinks(t *testing.T) {
	cfg := &config.Config{
		Providers: []config.ProviderConfig{{Name: "a", Type: "anthropic"}},
		Models: []config.ModelEntry{
			{Model: "a/claude-sonnet-4-5", ReasoningDefault: "high", AllowReasoningOff: true},
			{Model: "a/claude-opus-5-5", ReasoningDefault: "high", AllowReasoningOff: true},
		},
		Agent: config.Agent{Model: "a/claude-sonnet-4-5"},
	}
	m := session.NewManager(cfg, noopSender{}, noopRunner, slog.Default(), "", nil)
	res, err := m.HandleSessionNew(context.Background(), acp.SessionNewParams{CWD: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	ctx, id := context.Background(), res.SessionID
	st := m.SessionByID(id)
	opus, off := "a/claude-opus-5-5", "off"
	if _, err := m.ApplySessionSettings(ctx, id, session.SettingsChange{Model: &opus, Reasoning: &off}); err == nil || !strings.Contains(err.Error(), "always thinks") {
		t.Fatalf("Opus 5.5 with off: err = %v, want the model always thinks", err)
	}
	if st.GetSelectedModelID() != "" || st.GetSelectedReasoning() != "" {
		t.Fatalf("a refused change was written: model %q, reasoning %q", st.GetSelectedModelID(), st.GetSelectedReasoning())
	}
	// Off on the model that takes it, then a turn on Opus 5.5.
	if _, err := m.ApplySessionSettings(ctx, id, session.SettingsChange{Reasoning: &off}); err != nil {
		t.Fatal(err)
	}
	st.SetTurnSetting(session.SettingModel, opus)
	if got := st.EffectiveReasoning(m.Cfg()); got != "high" {
		t.Fatalf("a turn on Opus 5.5 runs at %q, want its default high", got)
	}
	st.SetTurnSetting(session.SettingModel, "")
	if _, err := m.ApplySessionSettings(ctx, id, session.SettingsChange{Model: &opus}); err != nil {
		t.Fatal(err)
	}
	if got := st.EffectiveReasoning(m.Cfg()); got != "high" {
		t.Fatalf("the session on Opus 5.5 runs at %q, want its default high", got)
	}
}
