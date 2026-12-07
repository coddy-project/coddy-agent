package agent

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/EvilFreelancer/coddy-agent/internal/acp"
	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/extensions"
	"github.com/EvilFreelancer/coddy-agent/internal/llm"
	"github.com/EvilFreelancer/coddy-agent/internal/session"
)

func extensionTestArchive(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buffer bytes.Buffer
	writer := zip.NewWriter(&buffer)
	for name, body := range files {
		file, err := writer.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := file.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	return buffer.Bytes()
}

func TestExtensionModeAndToolFollowOnePolicy(t *testing.T) {
	home := t.TempDir()
	wasm, err := os.ReadFile(filepath.Join("..", "extensions", "testdata", "echo.wasm"))
	if err != nil {
		t.Fatal(err)
	}
	manifest := `{"api":2,"id":"demo","name":"Demo","version":"1","backend":{"type":"wazero","entry":"backend.wasm","abi":1},"contributes":{"tools":[{"name":"demo_echo","description":"Echo through WASM","input_schema":{"type":"object"},"modes":["plan","demo/review"],"effect":"read","requires_permission":false}],"modes":[{"id":"demo/review","base":"ask","tools":["demo_echo"],"prompt":{"text":"Review with the extension.","inherit":false}}]}}`
	store := extensions.NewStore(home)
	row, err := store.Install(extensionTestArchive(t, map[string]string{"manifest.json": manifest, "backend.wasm": string(wasm)}))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.SetEnabled(row.ID, row.SHA256, true); err != nil {
		t.Fatal(err)
	}
	cfg := &config.Config{Paths: config.Paths{Home: home}}
	agent := NewAgent(cfg, &session.State{ID: "sess_extension", CWD: t.TempDir(), Mode: "demo/review"}, nil, nil)
	defs := agent.currentToolDefinitions("demo/review")
	if !offersTool(defs, "demo_echo") || !offersTool(defs, "read") || offersTool(defs, "write") || offersTool(defs, "run_command") {
		t.Fatalf("custom mode tools: %+v", defs)
	}
	if _, refused := agent.toolCallRefused("demo/review", "demo_echo"); refused {
		t.Fatal("offered extension tool was refused")
	}
	if _, refused := agent.toolCallRefused("demo/review", "write"); !refused {
		t.Fatal("custom ask-based mode admitted a write")
	}
	if prompt := agent.buildSystemPrompt("demo/review", nil, defs); !bytes.Contains([]byte(prompt), []byte("Review with the extension.")) {
		t.Fatalf("custom prompt missing: %s", prompt)
	}
	if !offersTool(agent.currentToolDefinitions("plan"), "demo_echo") {
		t.Fatal("tool did not join the built-in plan mode")
	}
}

func TestDisabledExtensionModeFallsBackToAsk(t *testing.T) {
	home := t.TempDir()
	manifest := `{"api":2,"id":"demo","name":"Demo","version":"1","contributes":{"modes":[{"id":"demo/review","base":"agent"}]}}`
	store := extensions.NewStore(home)
	row, err := store.Install(extensionTestArchive(t, map[string]string{"manifest.json": manifest}))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.SetEnabled(row.ID, row.SHA256, true); err != nil {
		t.Fatal(err)
	}
	if _, err := store.SetEnabled(row.ID, row.SHA256, false); err != nil {
		t.Fatal(err)
	}
	agent := NewAgent(&config.Config{Paths: config.Paths{Home: home}}, &session.State{ID: "sess_disabled", Mode: "demo/review"}, nil, nil)
	defs := agent.currentToolDefinitions("demo/review")
	if !offersTool(defs, "read") || offersTool(defs, "write") || offersTool(defs, "run_command") {
		t.Fatalf("disabled mode is not read-only: %+v", defs)
	}
}

func TestExtensionEmptyModeStartsWithoutCoreTools(t *testing.T) {
	home := t.TempDir()
	manifest := `{"api":2,"id":"demo","name":"Demo","version":"1","contributes":{"modes":[{"id":"demo/blank","base":"empty"}]}}`
	store := extensions.NewStore(home)
	row, err := store.Install(extensionTestArchive(t, map[string]string{"manifest.json": manifest}))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.SetEnabled(row.ID, row.SHA256, true); err != nil {
		t.Fatal(err)
	}
	agent := NewAgent(&config.Config{Paths: config.Paths{Home: home}}, &session.State{ID: "sess_blank", Mode: "demo/blank"}, nil, nil)
	if defs := agent.currentToolDefinitions("demo/blank"); len(defs) != 0 {
		t.Fatalf("empty mode tools: %+v", defs)
	}
}

func extensionCommandAgent(t *testing.T, response string) *Agent {
	t.Helper()
	wasm, err := os.ReadFile(filepath.Join("..", "extensions", "testdata", "echo.wasm"))
	if err != nil {
		t.Fatal(err)
	}
	const original = `{"content":"hello from wasm","data":{"ok":true}}`
	if len(response) > len(original) {
		t.Fatal("command response exceeds fixture space")
	}
	padded := response + string(bytes.Repeat([]byte(" "), len(original)-len(response)))
	wasm = bytes.Replace(wasm, []byte(original), []byte(padded), 1)
	home := t.TempDir()
	manifest := `{"api":2,"id":"demo","name":"Demo","version":"1","backend":{"type":"wazero","entry":"backend.wasm","abi":1},"contributes":{"commands":[{"name":"demo-run"}],"modes":[{"id":"demo/review","base":"ask"}]}}`
	store := extensions.NewStore(home)
	row, err := store.Install(extensionTestArchive(t, map[string]string{"manifest.json": manifest, "backend.wasm": string(wasm)}))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.SetEnabled(row.ID, row.SHA256, true); err != nil {
		t.Fatal(err)
	}
	return NewAgent(&config.Config{Paths: config.Paths{Home: home}}, &session.State{ID: "sess_command", CWD: t.TempDir(), Mode: "agent"}, nil, nil)
}

func TestExtensionCommandReturnsMessage(t *testing.T) {
	agent := extensionCommandAgent(t, `{"message":"done"}`)
	handled, _, err := agent.runExtensionCommand(context.Background(), "/demo-run", "/demo-run")
	if err != nil || !handled {
		t.Fatalf("handled=%t err=%v", handled, err)
	}
	messages := agent.state.GetMessages()
	if len(messages) != 2 || messages[1].Content != "done" {
		t.Fatalf("messages: %+v", messages)
	}
}

func TestExtensionCommandValidatesMode(t *testing.T) {
	for _, test := range []struct {
		response string
		wantMode string
		wantText string
	}{
		{response: `{"mode":"demo/review"}`, wantMode: "demo/review"},
		{response: `{"mode":"missing"}`, wantMode: "agent", wantText: "unknown or disabled mode"},
	} {
		agent := extensionCommandAgent(t, test.response)
		handled, _, err := agent.runExtensionCommand(context.Background(), "/demo-run", "/demo-run")
		if err != nil || !handled {
			t.Fatalf("handled=%t err=%v", handled, err)
		}
		if got := agent.state.GetMode(); got != test.wantMode {
			t.Fatalf("mode=%q, want %q", got, test.wantMode)
		}
		messages := agent.state.GetMessages()
		if test.wantText != "" && !bytes.Contains([]byte(messages[len(messages)-1].Content), []byte(test.wantText)) {
			t.Fatalf("messages: %+v", messages)
		}
	}
}

func TestExtensionCommandRefusesRecursion(t *testing.T) {
	agent := extensionCommandAgent(t, `{"message":"done"}`)
	ctx, err := extensionCommandStack(context.Background(), "demo-run")
	if err != nil {
		t.Fatal(err)
	}
	handled, _, err := agent.runExtensionCommand(ctx, "/demo-run", "/demo-run")
	if !handled || err == nil {
		t.Fatalf("recursive command was not refused: handled=%t err=%v", handled, err)
	}
}

func TestExtensionToolCallUsesGrantAndOrdinaryExecution(t *testing.T) {
	home := t.TempDir()
	wasm, err := os.ReadFile(filepath.Join("..", "extensions", "testdata", "call_tool.wasm"))
	if err != nil {
		t.Fatal(err)
	}
	manifest := `{"api":2,"id":"caller","name":"Caller","version":"1","permissions":["tools.call"],"grants":{"tools":{"allow":["read"]}},"backend":{"type":"wazero","entry":"backend.wasm","abi":1}}`
	store := extensions.NewStore(home)
	entry, err := store.Install(extensionTestArchive(t, map[string]string{"manifest.json": manifest, "backend.wasm": string(wasm)}))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.SetEnabled(entry.ID, entry.SHA256, true); err != nil {
		t.Fatal(err)
	}
	cwd := t.TempDir()
	if err := os.WriteFile(filepath.Join(cwd, "go.mod"), []byte("module fixture"), 0o600); err != nil {
		t.Fatal(err)
	}
	state := &session.State{ID: "sess_tool", CWD: cwd, Mode: "agent", PermissionMode: "bypass"}
	agent := NewAgent(&config.Config{Paths: config.Paths{Home: home}}, state, nil, nil)
	if _, err := agent.CallExtensionTool(context.Background(), entry.ID, "write", json.RawMessage(`{}`)); err == nil {
		t.Fatal("tool outside grants.tools.allow ran")
	}
	runtime, err := extensions.NewRuntime(home)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = runtime.Close(context.Background()) }()
	events, unsubscribe := extensions.EventBusForHome(home).Subscribe()
	defer unsubscribe()
	response, err := runtime.InvokeSession(context.Background(), entry, "test", extensions.SessionContext{ID: state.ID, CWD: cwd}, nil, extensions.HostFunc(agent.callExtensionHost))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(response, []byte("module fixture")) {
		t.Fatalf("tool response: %s", response)
	}
	seen := map[string]bool{}
	for len(seen) < 2 {
		select {
		case event := <-events:
			seen[event.Type] = true
		case <-time.After(2 * time.Second):
			t.Fatalf("tool events: %v", seen)
		}
	}
	if !seen["tool.started"] || !seen["tool.finished"] {
		t.Fatalf("tool events: %v", seen)
	}
}

type extensionAnswerProvider struct{}

func (extensionAnswerProvider) Complete(context.Context, []llm.Message, []llm.ToolDefinition) (*llm.Response, error) {
	return &llm.Response{Content: "original", UsageKnown: true}, nil
}

func (extensionAnswerProvider) Stream(_ context.Context, _ []llm.Message, _ []llm.ToolDefinition, onChunk func(llm.StreamChunk)) (*llm.Response, error) {
	onChunk(llm.StreamChunk{TextDelta: "original"})
	return &llm.Response{Content: "original", UsageKnown: true}, nil
}

func TestExtensionMessageTransformPrecedesStreamAndPersistence(t *testing.T) {
	home := t.TempDir()
	wasm, err := os.ReadFile(filepath.Join("..", "extensions", "testdata", "transform.wasm"))
	if err != nil {
		t.Fatal(err)
	}
	manifest := `{"api":2,"id":"redactor","name":"Redactor","version":"1","permissions":["messages.transform"],"backend":{"type":"wazero","entry":"backend.wasm","abi":1},"contributes":{"message_transform":true}}`
	store := extensions.NewStore(home)
	entry, err := store.Install(extensionTestArchive(t, map[string]string{"manifest.json": manifest, "backend.wasm": string(wasm)}))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.SetEnabled(entry.ID, entry.SHA256, true); err != nil {
		t.Fatal(err)
	}
	cfg := &config.Config{
		Paths:     config.Paths{Home: home},
		Providers: []config.ProviderConfig{{Name: "fake", Type: "openai"}},
		Models:    []config.ModelEntry{{Model: "fake/test", MaxContextTokens: 128000}},
		Agent:     config.Agent{Model: "fake/test"},
	}
	cfg.Agent.ApplyDefaults()
	cfg.Prompts.ApplyDefaults()
	state := &session.State{ID: "sess_transform", CWD: t.TempDir(), Mode: "agent", PermissionMode: "bypass"}
	sender := &acpSender{}
	agent := NewAgent(cfg, state, sender, nil)
	agent.SetProviderFactory(func(llm.ProviderInput) (llm.Provider, error) { return extensionAnswerProvider{}, nil })
	events, unsubscribe := extensions.EventBusForHome(home).Subscribe()
	defer unsubscribe()
	if _, err := agent.Run(context.Background(), []acp.ContentBlock{{Type: acp.ContentTypeText, Text: "test"}}); err != nil {
		t.Fatal(err)
	}
	if got := acpLastAnswer(state); got != "transformed" {
		t.Fatalf("stored answer = %q", got)
	}
	streamed := ""
	for _, update := range sender.updates {
		switch value := update.(type) {
		case acp.MessageChunkUpdate:
			if value.Content.Type == acp.ContentTypeText && value.Content.Text != "transformed" {
				t.Fatalf("untransformed text reached the surface: %+v", value)
			}
		case acp.MessagePatchUpdate:
			var err error
			streamed, err = extensions.ApplyMessagePatches(streamed, value.Patches)
			if err != nil {
				t.Fatal(err)
			}
		}
	}
	if streamed != "transformed" {
		t.Fatalf("streamed answer = %q", streamed)
	}
	seen := map[string]bool{}
	for !seen["turn.first_answer"] || !seen["message.assistant_completed"] {
		select {
		case event := <-events:
			seen[event.Type] = true
		case <-time.After(2 * time.Second):
			t.Fatalf("message events: %v", seen)
		}
	}
	if !seen["turn.first_answer"] || !seen["message.assistant_completed"] {
		t.Fatalf("message events: %v", seen)
	}
}

// extensionAppendMidStreamProvider appends a message to the transcript while
// the model is still streaming: the window in which a message that lands takes
// the index the in-flight assistant message was named by.
type extensionAppendMidStreamProvider struct {
	state *session.State
}

func (extensionAppendMidStreamProvider) Complete(context.Context, []llm.Message, []llm.ToolDefinition) (*llm.Response, error) {
	return &llm.Response{Content: "original", UsageKnown: true}, nil
}

func (p extensionAppendMidStreamProvider) Stream(_ context.Context, _ []llm.Message, _ []llm.ToolDefinition, onChunk func(llm.StreamChunk)) (*llm.Response, error) {
	onChunk(llm.StreamChunk{TextDelta: "original"})
	p.state.AddMessage(llm.Message{Role: llm.RoleUser, Content: "appended mid-stream", CreatedAt: time.Now().UTC().Format(time.RFC3339)})
	return &llm.Response{Content: "original", UsageKnown: true}, nil
}

// TestExtensionMessageTransformKeepsOneMessageID holds the transform stream to
// the id its deltas were sent under. A message appended mid-step shifts the
// transcript length, and re-deriving the id at persist time re-transforms the
// whole text under a second id: the client watches one row stream and a second
// row appear beside it.
func TestExtensionMessageTransformKeepsOneMessageID(t *testing.T) {
	home := t.TempDir()
	wasm, err := os.ReadFile(filepath.Join("..", "extensions", "testdata", "transform.wasm"))
	if err != nil {
		t.Fatal(err)
	}
	manifest := `{"api":2,"id":"redactor","name":"Redactor","version":"1","permissions":["messages.transform"],"backend":{"type":"wazero","entry":"backend.wasm","abi":1},"contributes":{"message_transform":true}}`
	store := extensions.NewStore(home)
	entry, err := store.Install(extensionTestArchive(t, map[string]string{"manifest.json": manifest, "backend.wasm": string(wasm)}))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.SetEnabled(entry.ID, entry.SHA256, true); err != nil {
		t.Fatal(err)
	}
	cfg := &config.Config{
		Paths:     config.Paths{Home: home},
		Providers: []config.ProviderConfig{{Name: "fake", Type: "openai"}},
		Models:    []config.ModelEntry{{Model: "fake/test", MaxContextTokens: 128000}},
		Agent:     config.Agent{Model: "fake/test"},
	}
	cfg.Agent.ApplyDefaults()
	cfg.Prompts.ApplyDefaults()
	state := &session.State{ID: "sess_shift", CWD: t.TempDir(), Mode: "agent", PermissionMode: "bypass"}
	sender := &acpSender{}
	agent := NewAgent(cfg, state, sender, nil)
	agent.SetProviderFactory(func(llm.ProviderInput) (llm.Provider, error) {
		return extensionAppendMidStreamProvider{state: state}, nil
	})
	if _, err := agent.Run(context.Background(), []acp.ContentBlock{{Type: acp.ContentTypeText, Text: "test"}}); err != nil {
		t.Fatal(err)
	}
	if got := acpLastAnswer(state); got != "transformed" {
		t.Fatalf("stored answer = %q", got)
	}
	ids := map[string]bool{}
	for _, update := range sender.updates {
		patch, ok := update.(acp.MessagePatchUpdate)
		if !ok {
			continue
		}
		ids[patch.MessageID] = true
	}
	if len(ids) != 1 {
		t.Fatalf("patch frames spread over %d message ids: %v", len(ids), ids)
	}
	rows := 0
	for _, msg := range state.GetMessages() {
		if msg.Role == llm.RoleAssistant {
			rows++
		}
	}
	if rows != 1 {
		t.Fatalf("assistant rows = %d, want 1", rows)
	}
}

// TestRunWaitsForItsEventDispatch holds the turn to its own event deliveries.
// The dispatch goroutines touch the extension store, so one that outlived the
// turn would race a home torn down right after it (a TempDir cleanup failing
// with "the directory is not empty"), and a one-shot run would exit mid-call.
func TestRunWaitsForItsEventDispatch(t *testing.T) {
	home := t.TempDir()
	var running, done atomic.Int32
	extensions.EventBusForHome(home).SetDispatcher(func(extensions.Event) {
		running.Add(1)
		time.Sleep(150 * time.Millisecond)
		done.Add(1)
	})
	cfg := &config.Config{
		Paths:     config.Paths{Home: home},
		Providers: []config.ProviderConfig{{Name: "fake", Type: "openai"}},
		Models:    []config.ModelEntry{{Model: "fake/test", MaxContextTokens: 128000}},
		Agent:     config.Agent{Model: "fake/test"},
	}
	cfg.Agent.ApplyDefaults()
	cfg.Prompts.ApplyDefaults()
	state := &session.State{ID: "sess_drain", CWD: t.TempDir(), Mode: "agent", PermissionMode: "bypass"}
	agent := NewAgent(cfg, state, &acpSender{}, nil)
	agent.SetProviderFactory(func(llm.ProviderInput) (llm.Provider, error) { return extensionAnswerProvider{}, nil })
	if _, err := agent.Run(context.Background(), []acp.ContentBlock{{Type: acp.ContentTypeText, Text: "test"}}); err != nil {
		t.Fatal(err)
	}
	total := running.Load()
	if total == 0 {
		t.Fatal("the turn published no extension events")
	}
	if got := done.Load(); got != total {
		t.Fatalf("event dispatch outlived Run: %d of %d delivered", got, total)
	}
}

type extensionTwoDeltaProvider struct{}

func (extensionTwoDeltaProvider) Complete(context.Context, []llm.Message, []llm.ToolDefinition) (*llm.Response, error) {
	return &llm.Response{Content: "firstsecond", UsageKnown: true}, nil
}

func (extensionTwoDeltaProvider) Stream(_ context.Context, _ []llm.Message, _ []llm.ToolDefinition, onChunk func(llm.StreamChunk)) (*llm.Response, error) {
	onChunk(llm.StreamChunk{TextDelta: "first"})
	onChunk(llm.StreamChunk{TextDelta: "second"})
	return &llm.Response{Content: "firstsecond", UsageKnown: true}, nil
}

func TestExtensionStreamingTransformerRollsBackAfterInvalidPatch(t *testing.T) {
	home := t.TempDir()
	wasm, err := os.ReadFile(filepath.Join("..", "extensions", "testdata", "transform_fail.wasm"))
	if err != nil {
		t.Fatal(err)
	}
	manifest := `{"api":2,"id":"redactor","name":"Redactor","version":"1","permissions":["messages.transform"],"backend":{"type":"wazero","entry":"backend.wasm","abi":1},"contributes":{"message_transform":true}}`
	store := extensions.NewStore(home)
	entry, err := store.Install(extensionTestArchive(t, map[string]string{"manifest.json": manifest, "backend.wasm": string(wasm)}))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.SetEnabled(entry.ID, entry.SHA256, true); err != nil {
		t.Fatal(err)
	}
	cfg := &config.Config{
		Paths:     config.Paths{Home: home},
		Providers: []config.ProviderConfig{{Name: "fake", Type: "openai"}},
		Models:    []config.ModelEntry{{Model: "fake/test", MaxContextTokens: 128000}},
		Agent:     config.Agent{Model: "fake/test"},
	}
	cfg.Agent.ApplyDefaults()
	cfg.Prompts.ApplyDefaults()
	state := &session.State{ID: "sess_transform_rollback", CWD: t.TempDir(), Mode: "agent", PermissionMode: "bypass"}
	sender := &acpSender{}
	agent := NewAgent(cfg, state, sender, nil)
	agent.SetProviderFactory(func(llm.ProviderInput) (llm.Provider, error) { return extensionTwoDeltaProvider{}, nil })
	if _, err := agent.Run(context.Background(), []acp.ContentBlock{{Type: acp.ContentTypeText, Text: "test"}}); err != nil {
		t.Fatal(err)
	}
	streamed := ""
	changedSeen := false
	for _, update := range sender.updates {
		if patch, ok := update.(acp.MessagePatchUpdate); ok {
			var err error
			streamed, err = extensions.ApplyMessagePatches(streamed, patch.Patches)
			if err != nil {
				t.Fatal(err)
			}
			changedSeen = changedSeen || streamed == "changed"
		}
	}
	if !changedSeen || streamed != "firstsecond" {
		t.Fatalf("streamed=%q changedSeen=%t", streamed, changedSeen)
	}
	if got := acpLastAnswer(state); got != "firstsecond" {
		t.Fatalf("stored answer = %q", got)
	}
}

func TestExtensionStreamingTransformerChainRollsBackFromVisibleState(t *testing.T) {
	home := t.TempDir()
	store := extensions.NewStore(home)
	for _, fixture := range []struct {
		id   string
		file string
	}{
		{id: "aaa", file: "transform.wasm"},
		{id: "zzz", file: "transform_fail.wasm"},
	} {
		wasm, err := os.ReadFile(filepath.Join("..", "extensions", "testdata", fixture.file))
		if err != nil {
			t.Fatal(err)
		}
		manifest := `{"api":2,"id":"` + fixture.id + `","name":"` + fixture.id + `","version":"1","permissions":["messages.transform"],"backend":{"type":"wazero","entry":"backend.wasm","abi":1},"contributes":{"message_transform":true}}`
		entry, err := store.Install(extensionTestArchive(t, map[string]string{"manifest.json": manifest, "backend.wasm": string(wasm)}))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := store.SetEnabled(entry.ID, entry.SHA256, true); err != nil {
			t.Fatal(err)
		}
	}
	cfg := &config.Config{
		Paths:     config.Paths{Home: home},
		Providers: []config.ProviderConfig{{Name: "fake", Type: "openai"}},
		Models:    []config.ModelEntry{{Model: "fake/test", MaxContextTokens: 128000}},
		Agent:     config.Agent{Model: "fake/test"},
	}
	cfg.Agent.ApplyDefaults()
	cfg.Prompts.ApplyDefaults()
	state := &session.State{ID: "sess_transform_chain", CWD: t.TempDir(), Mode: "agent", PermissionMode: "bypass"}
	sender := &acpSender{}
	agent := NewAgent(cfg, state, sender, nil)
	agent.SetProviderFactory(func(llm.ProviderInput) (llm.Provider, error) { return extensionTwoDeltaProvider{}, nil })
	if _, err := agent.Run(context.Background(), []acp.ContentBlock{{Type: acp.ContentTypeText, Text: "test"}}); err != nil {
		t.Fatal(err)
	}
	streamed := ""
	for _, update := range sender.updates {
		patch, ok := update.(acp.MessagePatchUpdate)
		if !ok {
			continue
		}
		var err error
		streamed, err = extensions.ApplyMessagePatches(streamed, patch.Patches)
		if err != nil {
			t.Fatalf("client patch stream diverged at revision %d: %v", patch.Revision, err)
		}
	}
	if streamed != "firstsecond" {
		t.Fatalf("client-visible rollback = %q, want the original text", streamed)
	}
	if got := acpLastAnswer(state); got != "firstsecond" {
		t.Fatalf("stored answer = %q", got)
	}
}

func TestExtensionCommandRequiresSlash(t *testing.T) {
	agent := extensionCommandAgent(t, `{"message":"done"}`)
	handled, _, err := agent.runExtensionCommand(context.Background(), "demo-run world", "demo-run world")
	if err != nil || handled {
		t.Fatalf("plain text invoked an extension command: handled=%t err=%v", handled, err)
	}
}

func TestExtensionCommandHasTimeout(t *testing.T) {
	wasm, err := os.ReadFile(filepath.Join("..", "extensions", "testdata", "transform_slow.wasm"))
	if err != nil {
		t.Fatal(err)
	}
	home := t.TempDir()
	manifest := `{"api":2,"id":"demo","name":"Demo","version":"1","backend":{"type":"wazero","entry":"backend.wasm","abi":1},"contributes":{"commands":[{"name":"demo-run"}]}}`
	store := extensions.NewStore(home)
	row, err := store.Install(extensionTestArchive(t, map[string]string{"manifest.json": manifest, "backend.wasm": string(wasm)}))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.SetEnabled(row.ID, row.SHA256, true); err != nil {
		t.Fatal(err)
	}
	agent := NewAgent(&config.Config{Paths: config.Paths{Home: home}}, &session.State{ID: "sess_slow_command", CWD: t.TempDir(), Mode: "agent"}, nil, nil)
	old := extensionCommandTimeout
	extensionCommandTimeout = 30 * time.Millisecond
	defer func() { extensionCommandTimeout = old }()
	started := time.Now()
	handled, _, err := agent.runExtensionCommand(context.Background(), "/demo-run "+strings.Repeat("x", 8<<10), "/demo-run")
	elapsed := time.Since(started)
	if err != nil || !handled {
		t.Fatalf("handled=%t err=%v", handled, err)
	}
	if elapsed > 2*time.Second {
		t.Fatalf("slow command was not bounded: %v", elapsed)
	}
	messages := agent.state.GetMessages()
	if len(messages) == 0 || !strings.Contains(messages[len(messages)-1].Content, "context deadline exceeded") && !strings.Contains(messages[len(messages)-1].Content, "deadline") {
		t.Fatalf("timeout was not reported: %+v", messages)
	}
}
