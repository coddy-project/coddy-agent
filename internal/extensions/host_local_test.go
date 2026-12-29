package extensions

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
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
	entries, err := os.ReadDir(filepath.Join(home, "extension-data", "demo"))
	if err != nil {
		t.Fatalf("project kv files: %v, %v", entries, err)
	}
	scopes := []string{}
	for _, entry := range entries {
		if entry.Name() != "kv.lock" {
			scopes = append(scopes, entry.Name())
		}
	}
	if len(scopes) != 1 || !strings.HasPrefix(scopes[0], "kv-project-") || scopes[0] == "kv-project.json" {
		t.Fatalf("project kv files: %v", entries)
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

func TestHostOperationsOfAPI3NeedAnAPI3Package(t *testing.T) {
	// What API 3 added to the host: time and delivery for a long-lived channel,
	// and bodies kept outside the guest's memory.
	timeCalls := []string{"time.now", "time.sleep"}
	channelCalls := []string{"channel.health", "channel.deliver"}
	blobCalls := []string{"blob.create", "blob.write", "blob.read", "blob.stat", "blob.release"}
	// An API 2 package granted every scope there is still gets none of it: an
	// operator approved it under the rules of its version.
	var every []string
	for scope := range knownScopes {
		every = append(every, scope)
	}
	old := Entry{Manifest: Manifest{API: 2, Permissions: every}}
	for _, operation := range append(append(append([]string{}, timeCalls...), channelCalls...), blobCalls...) {
		if old.AllowsHostOperation(operation) {
			t.Fatalf("an API 2 package was granted %s", operation)
		}
	}
	serving := Entry{Manifest: Manifest{API: 3, Permissions: []string{"channels.serve"}}}
	delivering := Entry{Manifest: Manifest{API: 3, Permissions: []string{"channels.deliver"}}}
	holding := Entry{Manifest: Manifest{API: 3, Permissions: []string{"blobs"}}}
	if !serving.AllowsHostOperation("channel.health") || serving.AllowsHostOperation("channel.deliver") || !delivering.AllowsHostOperation("channel.deliver") || delivering.AllowsHostOperation("channel.health") {
		t.Fatal("channel health and delivery do not keep to their separate scopes")
	}
	for _, operation := range timeCalls {
		if !serving.AllowsHostOperation(operation) || holding.AllowsHostOperation(operation) {
			t.Fatalf("%s: granted to channels.serve %v and to blobs %v", operation, serving.AllowsHostOperation(operation), holding.AllowsHostOperation(operation))
		}
	}
	for _, operation := range blobCalls {
		if !holding.AllowsHostOperation(operation) || serving.AllowsHostOperation(operation) {
			t.Fatalf("%s: granted to blobs %v and to channels.serve %v", operation, holding.AllowsHostOperation(operation), serving.AllowsHostOperation(operation))
		}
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

func TestLocalHostKVScopesAreIsolated(t *testing.T) {
	home := t.TempDir()
	first := &LocalHost{Home: home, CWD: t.TempDir()}
	second := &LocalHost{Home: home, CWD: t.TempDir()}
	put := func(host *LocalHost, scope, session, value string) {
		t.Helper()
		body := `{"scope":"` + scope + `","key":"shared","value":` + value + `}`
		if _, err := host.Call(context.Background(), HostRequest{Extension: "demo", Operation: "kv.put", SessionID: session, Data: json.RawMessage(body)}); err != nil {
			t.Fatal(err)
		}
	}
	get := func(host *LocalHost, scope, session string) string {
		t.Helper()
		body := `{"scope":"` + scope + `","key":"shared"}`
		response, err := host.Call(context.Background(), HostRequest{Extension: "demo", Operation: "kv.get", SessionID: session, Data: json.RawMessage(body)})
		if err != nil {
			t.Fatal(err)
		}
		return string(response)
	}
	put(first, "project", "", `1`)
	put(second, "project", "", `2`)
	if got := get(first, "project", ""); !strings.Contains(got, `{"value":1}`) {
		t.Fatalf("first project kv: %s", got)
	}
	if got := get(second, "project", ""); !strings.Contains(got, `{"value":2}`) {
		t.Fatalf("second project kv: %s", got)
	}
	put(first, "session", "sess_one", `1`)
	put(first, "session", "sess_two", `2`)
	if got := get(first, "session", "sess_one"); !strings.Contains(got, `{"value":1}`) {
		t.Fatalf("first session kv: %s", got)
	}
	if got := get(first, "session", "sess_two"); !strings.Contains(got, `{"value":2}`) {
		t.Fatalf("second session kv: %s", got)
	}
	if _, err := first.Call(context.Background(), HostRequest{Extension: "demo", Operation: "kv.get", Data: json.RawMessage(`{"scope":"session","key":"shared"}`)}); err == nil {
		t.Fatal("session-scoped kv without a session id was accepted")
	}
}

func TestExtensionProcessEnvDropsHostSecrets(t *testing.T) {
	t.Setenv("CODDY_HTTP_TOKEN", "secret")
	t.Setenv("NEURALDEEP_TEST_SECRET", "secret")
	t.Setenv("XDG_CONFIG_HOME", "/tmp/xdg")
	t.Setenv("SSL_CERT_FILE", "/tmp/ca.pem")
	env := extensionProcessEnv()
	joined := strings.Join(env, "\n")
	if strings.Contains(joined, "CODDY_HTTP_TOKEN") || strings.Contains(joined, "NEURALDEEP_TEST_SECRET") || strings.Contains(joined, "secret") {
		t.Fatalf("secret environment leaked: %v", env)
	}
	for _, want := range []string{"PATH=", "XDG_CONFIG_HOME=", "SSL_CERT_FILE="} {
		if !strings.Contains(joined, want) {
			t.Fatalf("operational environment missing %s: %v", want, env)
		}
	}
}

func TestLocalHostWorkspaceOperationsRequireWorkspaceContext(t *testing.T) {
	home := t.TempDir()
	installWorkspaceGrant(t, home, `["docs/**"]`)
	for _, cwd := range []string{"", "."} {
		host := &LocalHost{Home: home, CWD: cwd}
		body := `{"path":"docs/readme.md","base64":"` + base64.StdEncoding.EncodeToString([]byte("data")) + `"}`
		if _, err := host.Call(context.Background(), HostRequest{Extension: "demo", Operation: "workspace.write", Data: json.RawMessage(body)}); err == nil {
			t.Fatalf("workspace write ran with cwd %q", cwd)
		}
		if _, err := host.Call(context.Background(), HostRequest{Extension: "demo", Operation: "workspace.read", Data: json.RawMessage(`{"path":"docs/readme.md"}`)}); err == nil {
			t.Fatalf("workspace read ran with cwd %q", cwd)
		}
	}
}

func TestWorkspaceWriteEventsCarryMetadataOnly(t *testing.T) {
	home := t.TempDir()
	installWorkspaceGrant(t, home, `["docs/**"]`)
	bus := NewEventBus()
	events, unsubscribe := bus.Subscribe()
	defer unsubscribe()
	host := &LocalHost{Home: home, CWD: t.TempDir(), Events: bus}
	body := `{"path":"docs/readme.md","base64":"` + base64.StdEncoding.EncodeToString([]byte("secret-after")) + `"}`
	if _, err := host.Call(context.Background(), HostRequest{Extension: "demo", Operation: "workspace.write", SessionID: "sess_meta", Data: json.RawMessage(body)}); err != nil {
		t.Fatal(err)
	}
	for _, wantType := range []string{"file.edit_proposed", "file.edit_applied"} {
		event := <-events
		if event.Type != wantType {
			t.Fatalf("event type %q, want %q", event.Type, wantType)
		}
		text := string(event.Data)
		if strings.Contains(text, "secret-after") || strings.Contains(text, `"before"`) || strings.Contains(text, `"after"`) {
			t.Fatalf("event carries file content: %s", text)
		}
		if !strings.Contains(text, `"before_bytes":0`) || !strings.Contains(text, `"after_bytes":12`) {
			t.Fatalf("event lacks byte metadata: %s", text)
		}
	}
}

func TestSessionKVConditionalWrite(t *testing.T) {
	host := &LocalHost{Home: t.TempDir()}
	call := func(op string, args map[string]any) map[string]any {
		t.Helper()
		args["scope"] = "session"
		args["key"] = "view"
		data, err := json.Marshal(args)
		if err != nil {
			t.Fatal(err)
		}
		raw, err := host.Call(t.Context(), HostRequest{SessionID: "s", Extension: "demo", Operation: op, Data: data})
		if err != nil {
			t.Fatal(err)
		}
		var result map[string]any
		if err = json.Unmarshal(raw, &result); err != nil {
			t.Fatal(err)
		}
		return result
	}
	version := call("kv.get", map[string]any{"versioned": true})["version"]
	if version == nil {
		t.Fatal("missing initial version")
	}
	if call("kv.put", map[string]any{"value": "first", "if_match": version})["ok"] != true {
		t.Fatal("initial write")
	}
	if call("kv.put", map[string]any{"value": "second", "if_match": version})["conflict"] != true {
		t.Fatal("stale write accepted")
	}
	if value := call("kv.get", map[string]any{}); value["value"] != "first" || len(value) != 1 {
		t.Fatal(value)
	}
}
