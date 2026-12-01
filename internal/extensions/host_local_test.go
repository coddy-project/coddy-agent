package extensions

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestLocalHostWorkspaceAndKV(t *testing.T) {
	home, cwd := t.TempDir(), t.TempDir()
	host := &LocalHost{Home: home, CWD: cwd}
	write := `{"path":"docs/readme.md","base64":"` + base64.StdEncoding.EncodeToString([]byte("hello")) + `"}`
	if _, err := host.Call(context.Background(), HostRequest{Extension: "demo", Operation: "workspace.write", Data: json.RawMessage(write)}); err != nil {
		t.Fatal(err)
	}
	response, err := host.Call(context.Background(), HostRequest{Extension: "demo", Operation: "workspace.read", Data: json.RawMessage(`{"path":"docs/readme.md"}`)})
	if err != nil {
		t.Fatal(err)
	}
	var read struct {
		Base64 string `json:"base64"`
	}
	if err := json.Unmarshal(response, &read); err != nil {
		t.Fatal(err)
	}
	content, err := base64.StdEncoding.DecodeString(read.Base64)
	if err != nil || string(content) != "hello" {
		t.Fatalf("content: %q, %v", content, err)
	}
	if _, err := host.Call(context.Background(), HostRequest{Extension: "demo", Operation: "workspace.read", Data: json.RawMessage(`{"path":"../outside"}`)}); err == nil {
		t.Fatal("workspace escape was accepted")
	}
	if _, err := host.Call(context.Background(), HostRequest{Extension: "demo", Operation: "kv.put", Data: json.RawMessage(`{"scope":"project","key":"last","value":{"id":7}}`)}); err != nil {
		t.Fatal(err)
	}
	response, err = host.Call(context.Background(), HostRequest{Extension: "demo", Operation: "kv.get", Data: json.RawMessage(`{"scope":"project","key":"last"}`)})
	if err != nil || !json.Valid(response) {
		t.Fatalf("kv.get: %s, %v", response, err)
	}
	if _, err := os.Stat(filepath.Join(home, "extension-data", "demo", "kv-project.json")); err != nil {
		t.Fatal(err)
	}
}

func TestLocalHostProcessAllowlist(t *testing.T) {
	home := t.TempDir()
	manifest := `{"api":2,"id":"demo","name":"Demo","version":"1","permissions":["process.exec"],"grants":{"process.exec":{"programs":["go"]}}}`
	store := NewStore(home)
	row, err := store.Install(archive(t, map[string]string{"manifest.json": manifest}))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.SetEnabled(row.ID, row.SHA256, true); err != nil {
		t.Fatal(err)
	}
	host := &LocalHost{Home: home, CWD: t.TempDir()}
	response, err := host.Call(context.Background(), HostRequest{Extension: "demo", Operation: "process.exec", Data: json.RawMessage(`{"program":"go","args":["version"]}`)})
	if err != nil {
		t.Fatal(err)
	}
	var result struct {
		Success bool   `json:"success"`
		Stdout  string `json:"stdout_base64"`
	}
	if err := json.Unmarshal(response, &result); err != nil || !result.Success || result.Stdout == "" {
		t.Fatalf("process result: %s, %v", response, err)
	}
	if _, err := host.Call(context.Background(), HostRequest{Extension: "demo", Operation: "process.exec", Data: json.RawMessage(`{"program":"cmd","args":["/c","echo","no"]}`)}); err == nil {
		t.Fatal("program outside the allowlist ran")
	}
}

func TestHostOperationPermissions(t *testing.T) {
	entry := Entry{Manifest: Manifest{Permissions: []string{"kv"}}}
	if !entry.AllowsHostOperation("kv.get") || entry.AllowsHostOperation("process.exec") || entry.AllowsHostOperation("unknown") {
		t.Fatal("host operation permissions do not match the manifest")
	}
	if operationInUses("workspace.write", nil) || operationInUses("process.exec", []string{"workspace.read"}) || !operationInUses("process.exec", []string{"process.exec"}) {
		t.Fatal("per-tool capability narrowing is incorrect")
	}
}
