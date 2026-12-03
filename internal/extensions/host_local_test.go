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
	if _, err := host.Call(context.Background(), HostRequest{Extension: "demo", Operation: "workspace.write", Data: json.RawMessage(write)}); err == nil {
		t.Fatal("workspace write ran without an installed extension")
	}
	installWorkspaceGrant(t, home, `["docs/**"]`)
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

// installWorkspaceGrant installs and enables a demo extension that declares the
// workspace.write scope with the given raw JSON glob array.
func installWorkspaceGrant(t *testing.T, home, globs string) {
	t.Helper()
	manifest := `{"api":2,"id":"demo","name":"Demo","version":"1","permissions":["workspace.write"],"grants":{"workspace.write":{"globs":` + globs + `}}}`
	store := NewStore(home)
	row, err := store.Install(archive(t, map[string]string{"manifest.json": manifest}))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.SetEnabled(row.ID, row.SHA256, true); err != nil {
		t.Fatal(err)
	}
}

func TestLocalHostWorkspaceWriteGrants(t *testing.T) {
	write := func(host *LocalHost, path string) error {
		body := `{"path":"` + path + `","base64":"` + base64.StdEncoding.EncodeToString([]byte("data")) + `"}`
		_, err := host.Call(context.Background(), HostRequest{Extension: "demo", Operation: "workspace.write", Data: json.RawMessage(body)})
		return err
	}

	// A disabled extension is refused like one that is gone: an entry that
	// vanishes while a call is in flight stops the follow-up write.
	home := t.TempDir()
	store := NewStore(home)
	manifest := `{"api":2,"id":"demo","name":"Demo","version":"1","permissions":["workspace.write"],"grants":{"workspace.write":{"globs":["docs/**"]}}}`
	row, err := store.Install(archive(t, map[string]string{"manifest.json": manifest}))
	if err != nil {
		t.Fatal(err)
	}
	host := &LocalHost{Home: home, CWD: t.TempDir()}
	if err := write(host, "docs/readme.md"); err == nil {
		t.Fatal("write from a disabled extension was accepted")
	}
	if _, err := store.SetEnabled(row.ID, row.SHA256, true); err != nil {
		t.Fatal(err)
	}

	// With globs the write is limited to the matching paths.
	if err := write(host, "docs/readme.md"); err != nil {
		t.Fatal(err)
	}
	if err := write(host, "notes.txt"); err == nil {
		t.Fatal("write outside the grant globs was accepted")
	}

	// An allowlist with no globs writes nothing - a grant never silently means
	// the whole workspace - and a manifest that declares the scope without a
	// glob is refused at install.
	bare := t.TempDir()
	bareStore := NewStore(bare)
	bareRow, err := bareStore.Install(archive(t, map[string]string{"manifest.json": `{"api":2,"id":"demo","name":"Demo","version":"1","permissions":["kv"]}`}))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := bareStore.SetEnabled(bareRow.ID, bareRow.SHA256, true); err != nil {
		t.Fatal(err)
	}
	bareHost := &LocalHost{Home: bare, CWD: t.TempDir()}
	if err := write(bareHost, "docs/readme.md"); err == nil {
		t.Fatal("write with an empty glob allowlist was accepted")
	}
	if _, err := NewStore(t.TempDir()).Install(archive(t, map[string]string{"manifest.json": `{"api":2,"id":"demo","name":"Demo","version":"1","permissions":["workspace.write"]}`})); err == nil {
		t.Fatal("workspace.write without any glob was accepted")
	}
}
