package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/EvilFreelancer/coddy-agent/internal/acp"
	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/extensions"
	"github.com/EvilFreelancer/coddy-agent/internal/llm"
	"github.com/EvilFreelancer/coddy-agent/internal/session"
	"github.com/EvilFreelancer/coddy-agent/internal/tools"
)

func commandFixture(window int) (*Agent, []llm.Message) {
	cfg := &config.Config{Models: []config.ModelEntry{{Model: "fake/model", MaxContextTokens: window}}, Agent: config.Agent{Model: "fake/model"}}
	a := NewAgent(cfg, &session.State{ID: "sess_shell", Mode: session.ModeAgent}, nil, nil)
	a.evictionTransport = &llmTransport{model: "fake/model", evictionWindow: window, commandRecovery: true}
	a.cfg.Compaction.ResultEviction.CommandPreview = true
	var history []llm.Message
	for i := range 12 {
		tc := llm.ToolCall{ID: fmt.Sprintf("cmd%d", i), Name: "run_command", InputJSON: `{}`}
		text := strings.Repeat(string(rune('a'+i)), 16<<10)
		history = append(history, llm.Message{Role: llm.RoleAssistant, ToolCalls: []llm.ToolCall{tc}}, a.callResultMessage(tc, text, nil, ""))
	}
	return a, history
}

func TestPromptCacheCommandEviction(t *testing.T) {
	for _, window := range []int{40000, 1000000} {
		a, history := commandFixture(window)
		changes := 0
		var prev []llm.Message
		for n := 2; n <= len(history); n += 2 {
			out := a.prunedForLLM(history[:n])
			for i := range prev {
				if prev[i].Content != out[i].Content {
					changes++
					break
				}
			}
			prev = out
		}
		bytes := 0
		for _, m := range prev {
			bytes += len(m.Content)
		}
		t.Logf("window=%d final command bytes=%d prefix changes=%d/11", window, bytes, changes)
		if changes != 0 || bytes > 30000 {
			t.Error("expected command previews from the first send with no rewritten history")
		}
	}
}

func TestCommandPreviewEligibility(t *testing.T) {
	a, _ := commandFixture(40000)
	opts := &a.cfg.Compaction.ResultEviction
	tc := llm.ToolCall{ID: "id", Name: "run_command"}
	text := strings.Repeat("x", 8192)
	off := false
	limit := len(text)
	for _, tt := range []struct {
		name  string
		setup func()
		want  bool
	}{
		{"default", func() { *opts = config.ResultEviction{} }, false},
		{"disabled", func() { opts.Enabled = &off }, false},
		{"unavailable", func() { a.evictionTransport.commandRecovery = false }, false},
		{"minimum", func() { opts.MinResultBytes = &limit }, false},
		{"image", func() { a.callImages = []llm.ImagePart{{Name: "a.png"}} }, false},
		{"too small", func() { text = text[:8191] }, false},
		{"exactly 8192", func() {}, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			*opts = config.ResultEviction{CommandPreview: true}
			a.evictionTransport.commandRecovery = true
			text = strings.Repeat("x", 8192)
			tt.setup()
			m := a.callResultMessage(tc, text, nil, "")
			if (m.CommandPreviewID != "") != tt.want {
				t.Fatalf("unexpected preview selection for %s", tt.name)
			}
		})
	}
}

func TestPromptCacheCommandPreviewSurvivesSettingsChanges(t *testing.T) {
	a, h := commandFixture(40000)
	h[1].Content = strings.Repeat("界", 3500)
	h[3].CommandPreviewID = "" // Full output sent before opting in.
	sent := a.prunedForLLM(h)
	if !utf8.ValidString(sent[1].Content) || len(sent[1].Content) > 2400 || sent[3].Content != h[3].Content || sent[1].CommandPreviewID != "" || h[1].CommandPreviewID == "" {
		t.Fatal("bad UTF-8 preview, leaked metadata or changed legacy result")
	}
	off := false
	a.cfg.Compaction.ResultEviction = config.ResultEviction{Enabled: &off}
	a.evictionTransport = nil
	if !reflect.DeepEqual(sent, a.projectToolResults(h, nil, &session.TurnSend{})) {
		t.Fatal("replay changed after disabling previews and removing keep_result")
	}
}

func TestKeepCommandUsesOnlyActiveSession(t *testing.T) {
	a, h := commandFixture(40000)
	h[2].ToolCalls[0].ID = h[0].ToolCalls[0].ID
	h[3].ToolCallID = h[1].ToolCallID
	h[3].Content = h[1].Content
	out := a.prunedForLLM(h)
	if out[1].Content == h[1].Content || out[1].Content == out[3].Content {
		t.Fatal("reused call IDs need distinct references")
	}
	_, rest, _ := strings.Cut(out[1].Content, `"command_id":"`)
	ref, _, _ := strings.Cut(rest, `"`)
	pin := llm.ToolCall{ID: "pin", Name: "keep_result", InputJSON: fmt.Sprintf(`{"command_id":%q}`, ref)}
	call := func(tc llm.ToolCall) (string, error) {
		return a.executeToolCall(t.Context(), tc, a.buildToolEnv("agent", ""), "agent", a.state.GetID(), false)
	}
	if _, err := call(pin); err == nil {
		t.Fatal("foreign reference accepted")
	}
	raw, err := json.Marshal(h)
	if err != nil {
		t.Fatal(err)
	}
	var restored []llm.Message
	if err = json.Unmarshal(raw, &restored); err != nil {
		t.Fatal(err)
	}
	for _, m := range restored {
		a.state.AddMessage(m)
	}
	for _, args := range []string{`{"command_id":""}`, `{"command_id":"../bad"}`, fmt.Sprintf(`{"command_id":%q,"path":"secret"}`, ref)} {
		bad := pin
		bad.InputJSON = args
		if _, err := call(bad); err == nil {
			t.Fatalf("accepted %s", args)
		}
	}
	a.state.AddMessage(llm.Message{Role: llm.RoleAssistant, ToolCalls: []llm.ToolCall{pin}})
	a.offer = &toolOffer{toolset: &config.Toolset{Name: "blocked", DisallowedTools: []string{"keep_result"}}}
	denied, err := call(pin)
	if err != nil || denied != fmt.Sprintf(session.ToolResultToolsetFormat, "keep_result", "blocked") {
		t.Fatalf("expected a toolset refusal, got %.80q, %v", denied, err)
	}
	a.offer = nil
	result, err := call(pin)
	if err != nil {
		t.Fatal(err)
	}
	a.state.AddMessage(a.callResultMessage(pin, result, nil, ""))
	got := a.prunedForLLM(a.state.GetMessages())
	if result != h[1].Content || !reflect.DeepEqual(got[:len(out)], out) || got[len(got)-1].Content != h[1].Content {
		t.Fatal("did not restore exactly one result")
	}
	a.state.AddMessage(session.NewCompactionSummaryMessage("folded", "fake/model"))
	if _, err := call(pin); err == nil {
		t.Fatal("folded reference accepted")
	}
}

func TestKeepCommandNullAllowsFileSelectors(t *testing.T) {
	a, _ := commandFixture(40000)
	for key, call := range map[string]llm.Message{"path": asstRead("src", "needle", 0, 0, false), "pattern": asstGrep("src", "needle", "", false)} {
		t.Run(key, func(t *testing.T) {
			pin := asstKeepResult("pin", map[string]any{key: "needle", "command_id": nil})
			result, err := a.registry.Execute(t.Context(), "keep_result", pin.ToolCalls[0].InputJSON, nil)
			if err != nil {
				t.Fatal(err)
			}
			h := []llm.Message{call, toolResult("src", bigBody("source")), pin, toolResult("pin", result)}
			opt := defaultOpts()
			opt.KeepRecent = 0
			if evicted(pruneToolResults(h, opt)[1].Content) {
				t.Fatalf("pin acknowledged but ignored: %s", result)
			}
		})
	}
}

func TestKeepCommandRefusesDelegatedCalls(t *testing.T) {
	a, h := commandFixture(40000)
	a.cfg.Paths.Home = t.TempDir()
	for _, m := range h {
		a.state.AddMessage(m)
	}
	args := fmt.Sprintf(`{"command_id":%q}`, h[1].CommandPreviewID)
	check := func(err error) {
		t.Helper()
		if err == nil || !strings.Contains(err.Error(), "command recovery unavailable") || a.prunedForLLM(a.state.GetMessages())[1].Content == h[1].Content {
			t.Fatalf("delegation did not refuse command recovery: %v", err)
		}
	}
	script := `return await tools.call('keep_result', ` + args + `)`
	_, err := a.evalRunner("agent", a.buildToolEnv("agent", ""))(t.Context(), script, 10)
	check(err)
	wasm, err := os.ReadFile(filepath.Join("..", "extensions", "testdata", "call_tool.wasm"))
	if err != nil {
		t.Fatal(err)
	}
	manifest := `{"api":2,"id":"caller","name":"Caller","version":"1","permissions":["tools.call"],"grants":{"tools":{"allow":["keep_result"]}},"backend":{"type":"wazero","entry":"backend.wasm","abi":1}}`
	store := extensions.NewStore(a.cfg.Paths.Home)
	entry, err := store.Install(extensionTestArchive(t, map[string]string{"manifest.json": manifest, "backend.wasm": string(wasm)}))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.SetEnabled(entry.ID, entry.SHA256, true); err != nil {
		t.Fatal(err)
	}
	_, err = a.CallExtensionTool(t.Context(), entry.ID, "keep_result", json.RawMessage(args))
	check(err)
}

func TestCommandPreviewAfterPermission(t *testing.T) {
	a, st, home := resumeRewriteFixture(t, "echo shown-and-approved")
	if err := os.Remove(filepath.Join(home, "hooks.json")); err != nil {
		t.Fatal(err)
	}
	a.cfg.Compaction.ResultEviction.CommandPreview = true
	p := &evScriptProvider{}
	a.providerFactory = func(llm.ProviderInput) (llm.Provider, error) { return p, nil }
	tool, _ := a.registry.Get("run_command")
	body := strings.Repeat("q", 9000)
	tool.Execute = func(context.Context, string, *tools.Env) (string, error) { return body, nil }
	if _, err := a.ResumeAfterPermission(t.Context(), "call_rewrite", &acp.PermissionResult{Outcome: "selected", OptionID: "allow"}); err != nil {
		t.Fatal(err)
	}
	if len(p.streamSeen) == 0 || !strings.Contains(requestToolContent(p.streamSeen[0], "call_rewrite"), `"command_id":`) || resumedToolResult(st) != body {
		t.Error("resumed command did not send a preview and retain its output")
	}
}

func TestCommandPreviewPreservesHookContext(t *testing.T) {
	a, _ := commandFixture(40000)
	tc := llm.ToolCall{ID: "with-hook", Name: "run_command", InputJSON: `{"command":"echo test"}`}
	hook := preToolUseOutcome{context: []string{"important " + strings.Repeat("h", 2048)}}
	body, err := a.completeToolCall(t.Context(), "", a.state.GetID(), tc, hook, "agent", strings.Repeat("x", 9000), nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	msg := a.callResultMessage(tc, body, nil, "")
	if !strings.Contains(a.prunedForLLM([]llm.Message{msg})[0].Content, hookContextText(hook.context)) {
		t.Fatal("command preview cut off hook context")
	}
}
