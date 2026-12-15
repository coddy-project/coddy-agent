package extensions

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/llm"
	"github.com/EvilFreelancer/coddy-agent/internal/tooling"
)

func wasmFixture(t *testing.T) string {
	t.Helper()
	body, err := os.ReadFile(filepath.Join("testdata", "echo.wasm"))
	if err != nil {
		t.Fatal(err)
	}
	return string(body)
}

func wasmPackage(t *testing.T, home string) Entry {
	t.Helper()
	manifest := `{"api":2,"id":"demo","name":"Demo WASM","version":"1","backend":{"type":"wazero","entry":"backend.wasm","abi":1},"contributes":{"tools":[{"name":"demo_echo","description":"Return the fixture response","input_schema":{"type":"object"},"requires_permission":false}]}}`
	store := NewStore(home)
	row, err := store.Install(archive(t, map[string]string{"manifest.json": manifest, "backend.wasm": wasmFixture(t)}))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.SetEnabled(row.ID, row.SHA256, true); err != nil {
		t.Fatal(err)
	}
	return row
}

func TestWazeroBackendInvocation(t *testing.T) {
	home := t.TempDir()
	row := wasmPackage(t, home)
	runtime, err := NewRuntime(home)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = runtime.Close(context.Background()) }()
	for range 2 {
		response, err := runtime.Invoke(context.Background(), row, "tool.call", map[string]any{"tool": "demo_echo"}, nil)
		if err != nil {
			t.Fatal(err)
		}
		var result struct {
			Content string          `json:"content"`
			Data    json.RawMessage `json:"data"`
		}
		if err := json.Unmarshal(response, &result); err != nil {
			t.Fatal(err)
		}
		if result.Content != "hello from wasm" || string(result.Data) != `{"ok":true}` {
			t.Fatalf("response: %s", response)
		}
	}
	if _, err := os.Stat(filepath.Join(home, "extensions", ".wazero-cache")); err != nil {
		t.Fatalf("compilation cache: %v", err)
	}
}

func TestExtensionToolUsesOrdinaryRegistryAndStructuredResult(t *testing.T) {
	home := t.TempDir()
	wasmPackage(t, home)
	registry := tooling.NewRegistry()
	count, err := RegisterTools(registry, home, nil)
	if err != nil || count != 1 {
		t.Fatalf("register: count=%d err=%v", count, err)
	}
	tool, ok := registry.Get("demo_echo")
	if !ok || !tool.ReadOnly || tool.Source != "extension:demo" || tool.RequiresPermission {
		t.Fatalf("tool: %#v", tool)
	}
	var display, data json.RawMessage
	env := &tooling.Env{SessionID: "sess_1", CWD: t.TempDir(), AttachResultDisplay: func(d, v json.RawMessage) error {
		display, data = d, v
		return nil
	}}
	result, err := registry.Execute(context.Background(), "demo_echo", `{}`, env)
	if err != nil || result != "hello from wasm" {
		t.Fatalf("execute: %q, %v", result, err)
	}
	if len(display) != 0 || string(data) != `{"ok":true}` {
		t.Fatalf("display=%s data=%s", display, data)
	}
}

func TestWazeroHostCallUsesCapabilities(t *testing.T) {
	for _, allowed := range []bool{true, false} {
		t.Run(fmt.Sprintf("allowed_%t", allowed), func(t *testing.T) {
			home := t.TempDir()
			permissions := ""
			if allowed {
				permissions = `,"permissions":["kv"]`
			}
			manifest := `{"api":2,"id":"demo","name":"Demo","version":"1"` + permissions + `,"backend":{"type":"wazero","entry":"backend.wasm","abi":1}}`
			wasm, err := os.ReadFile(filepath.Join("testdata", "host.wasm"))
			if err != nil {
				t.Fatal(err)
			}
			store := NewStore(home)
			row, err := store.Install(archive(t, map[string]string{"manifest.json": manifest, "backend.wasm": string(wasm)}))
			if err != nil {
				t.Fatal(err)
			}
			if _, err := store.SetEnabled(row.ID, row.SHA256, true); err != nil {
				t.Fatal(err)
			}
			runtime, err := NewRuntime(home)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = runtime.Close(context.Background()) }()
			var warnings bytes.Buffer
			runtime.SetLogger(slog.New(slog.NewTextHandler(&warnings, nil)))
			called := false
			response, err := runtime.Invoke(context.Background(), row, "test", nil, HostFunc(func(_ context.Context, request HostRequest) (json.RawMessage, error) {
				called = true
				if request.Operation != "kv.get" {
					t.Fatalf("operation: %s", request.Operation)
				}
				return json.RawMessage(`{"answer":42}`), nil
			}))
			if err != nil {
				t.Fatal(err)
			}
			if allowed && warnings.Len() != 0 {
				t.Fatalf("allowed call logged %s", warnings.String())
			}
			if !allowed {
				for _, want := range []string{"level=WARN", "extension=demo", "operation=kv.get"} {
					if !strings.Contains(warnings.String(), want) {
						t.Fatalf("missing %s in %q", want, warnings.String())
					}
				}
			}
			if allowed && (!called || !bytes.Contains(response, []byte(`"answer":42`))) {
				t.Fatalf("host response: %s", response)
			}
			if !allowed && (called || !bytes.Contains(response, []byte("permission_denied"))) {
				t.Fatalf("unapproved host call: %s", response)
			}
		})
	}
}

func TestWazeroBackendRejectsMissingABIExports(t *testing.T) {
	home := t.TempDir()
	manifest := `{"api":2,"id":"demo","name":"Demo","version":"1","backend":{"type":"wazero","entry":"backend.wasm","abi":1}}`
	row, err := NewStore(home).Install(archive(t, map[string]string{"manifest.json": manifest, "backend.wasm": "\x00asm\x01\x00\x00\x00"}))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := NewStore(home).SetEnabled(row.ID, row.SHA256, true); err != nil {
		t.Fatal(err)
	}
	runtime, err := NewRuntime(home)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = runtime.Close(context.Background()) }()
	if _, err := runtime.Invoke(context.Background(), row, "test", nil, nil); err == nil {
		t.Fatal("module without the ABI exports executed")
	}
}

func TestWazeroBackendRequiresCurrentApproval(t *testing.T) {
	home := t.TempDir()
	row := wasmPackage(t, home)
	runtime, err := NewRuntime(home)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = runtime.Close(context.Background()) }()
	if _, err := NewStore(home).SetEnabled(row.ID, row.SHA256, false); err != nil {
		t.Fatal(err)
	}
	if _, err := runtime.Invoke(context.Background(), row, "tool.call", nil, nil); err == nil {
		t.Fatal("disabled backend executed")
	}
}

func TestRegisterToolsIsAtomicOnCollision(t *testing.T) {
	home := t.TempDir()
	manifest := `{"api":2,"id":"demo","name":"Demo","version":"1","backend":{"type":"wazero","entry":"backend.wasm","abi":1},"contributes":{"tools":[{"name":"demo_one","description":"One","input_schema":{"type":"object"}},{"name":"demo_two","description":"Two","input_schema":{"type":"object"}}]}}`
	row, err := NewStore(home).Install(archive(t, map[string]string{"manifest.json": manifest, "backend.wasm": wasmFixture(t)}))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := NewStore(home).SetEnabled(row.ID, row.SHA256, true); err != nil {
		t.Fatal(err)
	}
	registry := tooling.NewRegistry()
	registry.Register(&tooling.Tool{Definition: llm.ToolDefinition{Name: "demo_two"}})
	count, err := RegisterTools(registry, home, nil)
	if err == nil || count != 0 {
		t.Fatalf("collision: count=%d err=%v", count, err)
	}
	if _, exists := registry.Get("demo_one"); exists {
		t.Fatal("a partial extension tool survived the failed registration")
	}
}

func TestExtensionToolValidatesImagesBeforeSessionSideEffects(t *testing.T) {
	home := t.TempDir()
	const original = `{"content":"hello from wasm","data":{"ok":true}}`
	response := `{"images":[{"data":"!"}]}`
	if len(response) > len(original) {
		t.Fatal("fixture response exceeds patch space")
	}
	wasm := bytes.Replace([]byte(wasmFixture(t)), []byte(original), []byte(response+strings.Repeat(" ", len(original)-len(response))), 1)
	manifest := `{"api":2,"id":"demo","name":"Demo","version":"1","backend":{"type":"wazero","entry":"backend.wasm","abi":1},"contributes":{"tools":[{"name":"demo_echo","description":"Echo","input_schema":{"type":"object"}}]}}`
	row, err := NewStore(home).Install(archive(t, map[string]string{"manifest.json": manifest, "backend.wasm": string(wasm)}))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := NewStore(home).SetEnabled(row.ID, row.SHA256, true); err != nil {
		t.Fatal(err)
	}
	registry := tooling.NewRegistry()
	if _, err := RegisterTools(registry, home, nil); err != nil {
		t.Fatal(err)
	}
	displayAttached := false
	_, err = registry.Execute(context.Background(), "demo_echo", `{}`, &tooling.Env{
		SessionID: "sess_images", CWD: t.TempDir(),
		AttachResultDisplay: func(json.RawMessage, json.RawMessage) error { displayAttached = true; return nil },
		AttachImage:         func(string, string, []byte) error { return nil },
	})
	if err == nil {
		t.Fatal("invalid image was accepted")
	}
	if displayAttached {
		t.Fatal("display metadata attached before the result validated")
	}
}

func TestRunningWASMHostLosesAuthorityOnStoreMutation(t *testing.T) {
	home := t.TempDir()
	runtime, err := NewRuntime(home)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = runtime.Close(context.Background()) })
	wasm, err := goGuestWASM()
	if err != nil {
		t.Fatal(err)
	}
	store := NewStore(home)
	old, err := store.Install(archive(t, map[string]string{
		"manifest.json": goGuestManifest, "backend.wasm": string(wasm),
	}))
	if err != nil {
		t.Fatal(err)
	}
	old, err = store.SetEnabled(old.ID, old.SHA256, true)
	if err != nil {
		t.Fatal(err)
	}
	for _, mutation := range []struct {
		name  string
		apply func() error
	}{
		{"disable-and-reenable", func() error {
			if _, err := store.SetEnabled(old.ID, old.SHA256, false); err != nil {
				return err
			}
			_, err := store.SetEnabled(old.ID, old.SHA256, true)
			return err
		}},
		{"replace", func() error {
			if err := store.Remove(old.ID); err != nil {
				return err
			}
			current, err := store.Install(archive(t, map[string]string{
				"manifest.json": strings.Replace(goGuestManifest, `"version":"1"`, `"version":"2"`, 1), "backend.wasm": string(wasm),
			}))
			if err != nil {
				return err
			}
			_, err = store.SetEnabled(current.ID, current.SHA256, true)
			return err
		}},
	} {
		t.Run(mutation.name, func(t *testing.T) {
			calls := 0
			result := callGoGuest(t, context.Background(), runtime, old, "test.host", map[string]any{"calls": []map[string]string{
				{"operation": "time.now"}, {"operation": "time.now"},
			}}, HostFunc(func(context.Context, HostRequest) (json.RawMessage, error) {
				calls++
				if calls == 1 {
					if err := mutation.apply(); err != nil {
						return nil, err
					}
				}
				return json.RawMessage(`{"ok":true}`), nil
			}))
			if calls != 1 || len(result.Results) != 2 || result.Results[0].code() != "" || result.Results[1].code() != "permission_denied" {
				t.Fatalf("host admitted %d calls; guest got %+v", calls, result.Results)
			}
		})
	}
}
