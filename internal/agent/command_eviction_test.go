package agent

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/extensions"
	"github.com/EvilFreelancer/coddy-agent/internal/llm"
	"github.com/EvilFreelancer/coddy-agent/internal/session"
)

func commandFixture(window int) (*Agent, []llm.Message) {
	cfg := &config.Config{Models: []config.ModelEntry{{Model: "fake/model", MaxContextTokens: window}}, Agent: config.Agent{Model: "fake/model"}}
	a := NewAgent(cfg, &session.State{ID: "sess_shell", Mode: session.ModeAgent}, nil, nil)
	a.evictionTransport = &llmTransport{model: "fake/model", evictionWindow: window, commandRecovery: true}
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
		if window == 40000 && (changes != 2 || bytes > 70000) {
			t.Error("expected two batches of four evicted command steps")
		}
		if window == 1000000 && (changes != 0 || bytes != 12*16384) {
			t.Error("changed below the gate")
		}
	}
}

func TestCommandEvictionBoundaries(t *testing.T) {
	a, h := commandFixture(40000)
	for _, tc := range []struct {
		name   string
		change func(*llm.Message)
	}{
		{"small", func(m *llm.Message) { m.Content = strings.Repeat("x", 8191) }},
		{"picture", func(m *llm.Message) { m.ImageParts = []llm.ImagePart{{Name: "a.png"}} }},
		{"legacy", func(m *llm.Message) { *m = toolResult(m.ToolCallID, m.Content) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			copyH := append([]llm.Message(nil), h...)
			tc.change(&copyH[1])
			out := a.prunedForLLM(copyH)
			if out[1].Content != copyH[1].Content || !evicted(out[3].Content) {
				t.Error("ineligible result was changed or the next eligible one stayed whole")
			}
		})
	}
	// Fan-out is one step, even with more calls than the batch size.
	parallel := append([]llm.Message(nil), h[:8]...)
	step := llm.Message{Role: llm.RoleAssistant}
	for i := 8; i < 22; i += 2 {
		step.ToolCalls = append(step.ToolCalls, h[i].ToolCalls...)
	}
	parallel = append(parallel, step)
	for i := 9; i < 22; i += 2 {
		parallel = append(parallel, h[i])
	}
	parallel = append(parallel, h[22:]...)
	out := a.prunedForLLM(parallel)
	for i, m := range parallel {
		if m.Role == llm.RoleTool && evicted(out[i].Content) != (i < 8) {
			t.Fatalf("wrong eviction for %s", m.ToolCallID)
		}
	}
}

func TestCommandEvictionRequiresRecoveryOffer(t *testing.T) {
	a, h := commandFixture(40000)
	a.evictionTransport.commandRecovery = false
	if got := a.prunedForLLM(h); got[1].Content != h[1].Content {
		t.Fatal("evicted without keep_result")
	}
	replay := &session.TurnSend{Tools: []llm.ToolDefinition{{Name: "keep_result"}}}
	if got := a.projectToolResults(h, nil, replay); !evicted(got[1].Content) {
		t.Fatal("replay ignored its own offer")
	}
	if got := withToolRules(h); got[1].CommandResultID != "" || h[1].CommandResultID == "" {
		t.Fatal("reference metadata leaked or original lost")
	}
	off := false
	a.cfg.Compaction.ResultEviction.Enabled = &off
	if got := a.projectToolResults(h, nil, replay); got[1].Content != h[1].Content {
		t.Fatal("evicted with eviction disabled")
	}
}

func TestKeepCommandUsesOnlyActiveSession(t *testing.T) {
	a, h := commandFixture(40000)
	h[2].ToolCalls[0].ID = h[0].ToolCalls[0].ID
	h[3].ToolCallID = h[1].ToolCallID
	h[3].Content = h[1].Content
	out := a.prunedForLLM(h)
	if !evicted(out[1].Content) || out[1].Content == out[3].Content {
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
	denied := append(a.state.GetMessages(), toolResult(pin.ID, "permission denied"))
	if !evicted(a.prunedForLLM(denied)[1].Content) {
		t.Fatal("arguments alone must not pin a command result")
	}
	result, err := call(pin)
	if err != nil {
		t.Fatal(err)
	}
	a.state.AddMessage(a.callResultMessage(pin, result, nil, ""))
	got := a.prunedForLLM(a.state.GetMessages())
	if got[1].Content != h[1].Content || !evicted(got[3].Content) {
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
	args := fmt.Sprintf(`{"command_id":%q}`, h[1].CommandResultID)
	check := func(err error) {
		t.Helper()
		if err == nil || !strings.Contains(err.Error(), "command recovery unavailable") || a.callCommandPin != "" || !evicted(a.prunedForLLM(a.state.GetMessages())[1].Content) {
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
