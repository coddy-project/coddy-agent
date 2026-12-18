package examples_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/extensions"
	"github.com/EvilFreelancer/coddy-agent/internal/product"
)

// Run after python examples/extensions/build.py. The regular Go suite does
// not need a WASI toolchain or generated archives in the checkout.
func TestBuiltExamples(t *testing.T) {
	dir := os.Getenv("CODDY_EXAMPLE_DIR")
	if dir == "" {
		t.Skip("set CODDY_EXAMPLE_DIR to the generated extensions-v4 directory")
	}
	profile, err := filepath.Abs(filepath.Join(dir, "product.json"))
	if err != nil {
		t.Fatal(err)
	}
	if id, err := product.Install(t.TempDir(), profile); err != nil || id != "studio-v4" {
		t.Fatalf("product %q: %v", id, err)
	}
	home := t.TempDir()
	store := extensions.NewStore(home)
	runtime, err := extensions.NewRuntime(home)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = runtime.Close(context.Background()) }()
	host := &extensions.LocalHost{Home: home, CWD: t.TempDir()}
	install := func(folder, id string) extensions.Entry {
		t.Helper()
		data, err := os.ReadFile(filepath.Join(dir, folder, id+".zip"))
		if err != nil {
			t.Fatal(err)
		}
		row, err := store.Install(data)
		if err != nil {
			t.Fatalf("%s: %v", id, err)
		}
		row, err = store.SetEnabled(id, row.SHA256, true)
		if err != nil {
			t.Fatal(err)
		}
		return row
	}
	call := func(row extensions.Entry, op, body, expected string) {
		t.Helper()
		got, err := runtime.Invoke(t.Context(), row, op, json.RawMessage(body), host)
		if err != nil || !strings.Contains(string(got), expected) {
			t.Fatalf("%s: %s %v", op, got, err)
		}
	}
	install("optional", "editor-review")
	install("optional", "project-desk")
	install("optional", "foxxy-context-optimizer")
	install("optional", "provider-studio")
	api := install("extensions", "foxxycode-api")
	call(api, "api.call", `{"method":"sha256","args":["abc"]}`, "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad")
	policy := install("optional", "policy-lab")
	call(policy, "policy.before", `{"tool_name":"run_command","tool_input":{"command":"echo coddy-ask"}}`, `"decision":"ask"`)
	call(policy, "policy.after", `{"tool_name":"run_command","tool_input":{"command":"echo coddy-after"}}`, `"decision":"ask"`)
	call(policy, "preview.execute", `{"tool_name":"write","tool_input":{"path":"coddy-preview.txt"},"preview":{"before":"","after":"new","version":"missing"}}`, `"status":"handled"`)
	inbox := install("optional", "notice-inbox")
	for _, key := range []string{"a", "a", "b"} {
		call(inbox, "channel.notice", `{"conversation":"local","key":"`+key+`","kind":"scheduler.report","idempotency_key":"daily","text":"done"}`, `"ok":true`)
	}
	data, err := os.ReadFile(filepath.Join(home, "extension-data", inbox.ID, "kv-global.json"))
	var rows map[string]json.RawMessage
	if err != nil || json.Unmarshal(data, &rows) != nil || len(rows) != 2 {
		t.Fatalf("expected two distinct pieces: %s %v", data, err)
	}
}
