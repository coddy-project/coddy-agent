package agent

import (
	"archive/zip"
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/extensions"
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
