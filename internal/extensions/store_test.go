package extensions

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func archive(t testing.TB, files map[string]string) []byte {
	t.Helper()
	var b bytes.Buffer
	w := zip.NewWriter(&b)
	for name, body := range files {
		f, err := w.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = f.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func fixture(t *testing.T) []byte {
	return archive(t, map[string]string{"manifest.json": `{"api":1,"id":"demo","name":"Demo","version":"1.0","ui":{"entry":"main.js","styles":["style.css"]}}`, "main.js": "export function activate(coddy) {}", "style.css": ".demo {}"})
}

func TestManifestAPICompatibility(t *testing.T) {
	for _, tc := range []struct {
		api  int
		ok   bool
		want string
	}{
		{api: 1, ok: true},
		{api: 2, ok: true},
		{api: 3, ok: true},
		{api: 4, ok: true},
		{api: 5, ok: true},
		{api: 6, want: "extension api 6 is not supported"},
		{api: 40, want: "extension api 40 is not supported"},
		{api: 0, want: "expected api 1 to 5"},
		{api: -1, want: "expected api 1 to 5"},
	} {
		t.Run(fmt.Sprintf("api_%d", tc.api), func(t *testing.T) {
			manifest := fmt.Sprintf(`{"api":%d,"id":"demo","name":"Demo","version":"1","ui":{"entry":"main.js"}}`, tc.api)
			_, err := NewStore(t.TempDir()).Install(archive(t, map[string]string{"manifest.json": manifest, "main.js": "export {}"}))
			if tc.ok && err != nil {
				t.Fatal(err)
			}
			if !tc.ok && (err == nil || !strings.Contains(err.Error(), tc.want)) {
				t.Fatalf("error = %v, want substring %q", err, tc.want)
			}
		})
	}
}

func TestLifecycle(t *testing.T) {
	home := t.TempDir()
	s := NewStore(home)
	row, err := s.Install(fixture(t))
	if err != nil {
		t.Fatal(err)
	}
	if row.Enabled {
		t.Fatal("installation executed code")
	}
	if _, err := s.Asset("demo", row.SHA256, "main.js"); err == nil {
		t.Fatal("disabled asset served")
	}
	if _, err := s.SetEnabled("demo", "stale", true); err == nil {
		t.Fatal("stale approval accepted")
	}
	if _, err := s.SetEnabled("demo", row.SHA256, true); err != nil {
		t.Fatal(err)
	}
	if _, err := NewStore(home).Asset("demo", row.SHA256, "main.js"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Install(fixture(t)); err == nil {
		t.Fatal("existing package overwritten")
	}
	if _, err := s.SetEnabled("demo", row.SHA256, false); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Asset("demo", row.SHA256, "main.js"); err == nil {
		t.Fatal("disabled asset served")
	}
	if err := s.Remove("demo"); err != nil {
		t.Fatal(err)
	}
	rows, err := s.List()
	if err != nil || len(rows) != 0 {
		t.Fatalf("list: %v %v", rows, err)
	}
}

func TestStoreListDoesNotCreateMissingDirectory(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "missing", "extensions")
	rows, err := NewStore(dir).List()
	if err != nil || len(rows) != 0 {
		t.Fatalf("list missing store: rows=%v err=%v", rows, err)
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatalf("read-only List created the extension directory: %v", err)
	}
}

func TestArchiveValidation(t *testing.T) {
	for _, name := range []string{"..", "../escape.js", "/absolute.js", `a\b.js`, "A.js", "a.js"} {
		t.Run(name, func(t *testing.T) {
			files := map[string]string{"manifest.json": `{"api":1,"id":"demo","name":"Demo","version":"1","ui":{"entry":"main.js"}}`, "main.js": "export {}", name: "payload", "a.JS": "duplicate"}
			if _, err := NewStore(t.TempDir()).Install(archive(t, files)); err == nil {
				t.Fatal("unsafe archive accepted")
			}
		})
	}
}

func TestManifestPermissions(t *testing.T) {
	all := `"ui.page","ui.alter","sessions.read","sessions.assets.write","sessions.title","sessions.prompt","workspace.switch","events.publish","kv","config.read","llm.complete"`
	tooMany := "[" + strings.Repeat(`"kv",`, 32) + `"kv"` + "]"
	overlong := "[" + strings.Repeat("a", 65) + "]"
	for _, tc := range []struct {
		name  string
		array string // raw JSON array, empty for an absent key
		ok    bool
	}{
		{name: "every known scope", array: "[" + all + "]", ok: true},
		{name: "absent", ok: true},
		{name: "empty", array: "[]", ok: true},
		{name: "unknown scope", array: `["sessions.delete"]`},
		{name: "malformed scope", array: `["sessions..read"]`},
		{name: "uppercase scope", array: `["UI.Page"]`},
		{name: "empty scope", array: `[""]`},
		{name: "scope over 64 characters", array: overlong},
		{name: "more than 32 scopes", array: tooMany},
	} {
		t.Run(tc.name, func(t *testing.T) {
			manifest := `{"api":1,"id":"demo","name":"Demo","version":"1","ui":{"entry":"main.js"}}`
			if tc.array != "" {
				manifest = `{"api":1,"id":"demo","name":"Demo","version":"1","permissions":` + tc.array + `,"ui":{"entry":"main.js"}}`
			}
			files := map[string]string{"manifest.json": manifest, "main.js": "export {}"}
			_, err := NewStore(t.TempDir()).Install(archive(t, files))
			if tc.ok && err != nil {
				t.Fatal(err)
			}
			if !tc.ok && err == nil {
				t.Fatal("invalid permissions accepted")
			}
		})
	}
}

func TestManifestCompatibilityDeclarations(t *testing.T) {
	for _, tc := range []struct {
		name     string
		features string
		engines  string
		ok       bool
	}{
		{name: "feature list and range", features: `["composer.controls","stream.text"]`, engines: `{"coddy":">=1.4.0 <2.0.0"}`, ok: true},
		{name: "absent declarations", ok: true},
		{name: "unknown feature syntax", features: `["future.feature"]`, ok: true},
		{name: "bad feature syntax", features: `["Composer Controls"]`},
		{name: "too many features", features: `["a","a","a","a","a","a","a","a","a","a","a","a","a","a","a","a","a","a","a","a","a","a","a","a","a","a","a","a","a","a","a","a","a"]`},
		{name: "bad engine range", engines: `{"coddy":"latest"}`},
		{name: "unknown engine", engines: `{"vscode":">=1.0.0"}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			manifest := `{"api":1,"id":"demo","name":"Demo","version":"1","ui":{"entry":"main.js"}}`
			if tc.features != "" {
				manifest = `{"api":1,"id":"demo","name":"Demo","version":"1","required_features":` + tc.features + `,"ui":{"entry":"main.js"}}`
			}
			if tc.engines != "" {
				manifest = strings.Replace(manifest, `,"ui":`, `,"engines":`+tc.engines+`,"ui":`, 1)
			}
			row, err := NewStore(t.TempDir()).Install(archive(t, map[string]string{"manifest.json": manifest, "main.js": "export {}"}))
			if tc.ok && err != nil {
				t.Fatal(err)
			}
			if !tc.ok && err == nil {
				t.Fatal("invalid compatibility declaration accepted")
			}
			if tc.name == "feature list and range" && strings.Join(row.RequiredFeatures, ",") != "composer.controls,stream.text" {
				t.Fatalf("features: %v", row.RequiredFeatures)
			}
			if tc.ok && tc.engines != "" && row.Engines.Coddy != ">=1.4.0 <2.0.0" {
				t.Fatalf("engines: %#v", row.Engines)
			}
		})
	}
}

func TestManifestStyles(t *testing.T) {
	for _, tc := range []struct {
		name  string
		field string
		array string
		ok    bool
	}{
		{name: "styles of the archive", field: "styles", array: `["style.css"]`, ok: true},
		{name: "compat_styles of the archive", field: "compat_styles", array: `["legacy.css"]`, ok: true},
		{name: "missing style", field: "styles", array: `["missing.css"]`},
		{name: "missing compat style", field: "compat_styles", array: `["missing.css"]`},
		{name: "non-CSS style", field: "styles", array: `["main.js"]`},
		{name: "non-CSS compat style", field: "compat_styles", array: `["main.js"]`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			manifest := `{"api":1,"id":"demo","name":"Demo","version":"1","ui":{"entry":"main.js","` + tc.field + `":` + tc.array + `}}`
			files := map[string]string{"manifest.json": manifest, "main.js": "export {}", "style.css": ".demo {}", "legacy.css": ".legacy {}"}
			_, err := NewStore(t.TempDir()).Install(archive(t, files))
			if tc.ok && err != nil {
				t.Fatal(err)
			}
			if !tc.ok && err == nil {
				t.Fatal("invalid stylesheet accepted")
			}
		})
	}
}
func TestEntryJSONRoundTrip(t *testing.T) {
	home := t.TempDir()
	s := NewStore(home)
	files := map[string]string{
		"manifest.json": `{"api":1,"id":"demo","name":"Demo","version":"1","permissions":["ui.page","sessions.read"],"ui":{"entry":"main.js","styles":["style.css"],"compat_styles":["legacy.css"]}}`,
		"main.js":       "export {}", "style.css": ".demo {}", "legacy.css": ".legacy {}",
	}
	row, err := s.Install(archive(t, files))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(row.Permissions, ",") != "ui.page,sessions.read" {
		t.Fatalf("permissions: %v", row.Permissions)
	}
	if strings.Join(row.UI.CompatStyles, ",") != "legacy.css" {
		t.Fatalf("compat styles: %v", row.UI.CompatStyles)
	}
	// The declaration is stored with the package record: a fresh store lists it
	// again, beside ui.
	rows, err := NewStore(home).List()
	if err != nil || len(rows) != 1 {
		t.Fatalf("list: %v %v", rows, err)
	}
	if strings.Join(rows[0].Permissions, ",") != "ui.page,sessions.read" || strings.Join(rows[0].UI.CompatStyles, ",") != "legacy.css" {
		t.Fatalf("listed: %#v", rows[0])
	}
	// The JSON the HTTP API returns round-trips through the entry struct.
	data, err := json.Marshal(row)
	if err != nil {
		t.Fatal(err)
	}
	for _, field := range []string{`"permissions":["ui.page","sessions.read"]`, `"compat_styles":["legacy.css"]`} {
		if !strings.Contains(string(data), field) {
			t.Fatalf("wire shape: %s", data)
		}
	}
	var back Entry
	if err := json.Unmarshal(data, &back); err != nil {
		t.Fatal(err)
	}
	if strings.Join(back.Permissions, ",") != "ui.page,sessions.read" || strings.Join(back.UI.CompatStyles, ",") != "legacy.css" {
		t.Fatalf("round trip: %#v", back)
	}
}

func TestChangedBytesNeedApproval(t *testing.T) {
	home := t.TempDir()
	s := NewStore(home)
	row, err := s.Install(fixture(t))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.SetEnabled("demo", row.SHA256, true); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(home, "extensions", "demo.json")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	data = bytes.Replace(data, []byte(row.SHA256), []byte("invalid"), 1)
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Asset("demo", row.SHA256, "main.js"); err == nil {
		t.Fatal("changed package served")
	}
}

func TestListSkipsUnreadableRecords(t *testing.T) {
	home := t.TempDir()
	s := NewStore(home)
	row, err := s.Install(fixture(t))
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(home, "extensions")
	for name, body := range map[string]string{
		"notes.json":    "not a record",
		"half.json":     "{",
		"mismatch.json": `{"archive":null,"sha256":"x","enabled":false}`,
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	rows, err := s.List()
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || rows[0].ID != row.ID {
		t.Fatalf("list: %v", rows)
	}
}

func TestReadIsNotServedFromAStaleCache(t *testing.T) {
	home := t.TempDir()
	s := NewStore(home)
	row, err := s.Install(fixture(t))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.SetEnabled("demo", row.SHA256, true); err != nil {
		t.Fatal(err)
	}
	// This read fills the derived cache. The enabled flag still has to come
	// from the record rather than from what the cache holds.
	if _, err := s.Asset("demo", row.SHA256, "main.js"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SetEnabled("demo", row.SHA256, false); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Asset("demo", row.SHA256, "main.js"); err == nil {
		t.Fatal("a cached bundle kept serving after it was disabled")
	}
	// A record rewritten behind the store's back is picked up at once: the
	// cache is keyed by the archive bytes, never by the id alone.
	next := archive(t, map[string]string{"manifest.json": `{"api":1,"id":"demo","name":"Demo","version":"1.0","ui":{"entry":"main.js"}}`, "main.js": "export function activate(coddy) { return 1 }"})
	stored, err := json.Marshal(record{Archive: next, SHA256: digest(next), Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, "extensions", "demo.json"), stored, 0600); err != nil {
		t.Fatal(err)
	}
	body, err := s.Asset("demo", digest(next), "main.js")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(body), "return 1") {
		t.Fatalf("served the cached bytes: %q", body)
	}
	// The flag of that same record is honoured just as at once.
	stored, err = json.Marshal(record{Archive: next, SHA256: digest(next), Enabled: false})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, "extensions", "demo.json"), stored, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Asset("demo", digest(next), "main.js"); err == nil {
		t.Fatal("a cached bundle kept serving after the record disabled it")
	}
}

func TestManifestV2DefaultsSurviveInstall(t *testing.T) {
	manifest := `{"api":2,"id":"demo","name":"Demo","version":"1","backend":{"type":"wazero","entry":"backend.wasm","abi":1},"permissions":["schedules.run"],"contributes":{"tools":[{"name":"demo_echo","description":"Echo","input_schema":{"type":"object"}}],"modes":[{"id":"demo/review","base":"ask","prompt":{"file":"prompt.md"}}],"schedules":[{"id":"tick","interval_seconds":60}]}}`
	entry, err := NewStore(t.TempDir()).Install(archive(t, map[string]string{
		"manifest.json": manifest,
		"backend.wasm":  "wasm",
		"prompt.md":     "Review carefully.",
	}))
	if err != nil {
		t.Fatal(err)
	}
	if got := entry.Contributes.Tools[0].Effect; got != "read" {
		t.Fatalf("tool effect default = %q", got)
	}
	if got := entry.Contributes.Tools[0].TimeoutSeconds; got != 120 {
		t.Fatalf("tool timeout default = %d", got)
	}
	if got := entry.Contributes.Modes[0].Prompt.Text; got != "Review carefully." {
		t.Fatalf("mode prompt file text = %q", got)
	}
	if got := entry.Contributes.Schedules[0].TimeoutSeconds; got != 30 {
		t.Fatalf("schedule timeout default = %d", got)
	}
}

func TestManifestV2ModeBaseMustBeBuiltin(t *testing.T) {
	manifest := `{"api":2,"id":"demo","name":"Demo","version":"1","contributes":{"modes":[{"id":"demo/inner","base":"ask"},{"id":"demo/outer","base":"demo/inner"}]}}`
	if _, err := NewStore(t.TempDir()).Install(archive(t, map[string]string{"manifest.json": manifest})); err == nil {
		t.Fatal("a mode based on another extension mode was accepted")
	}
}

func TestManifestV2RestrictedModeToolCannotBypassPermission(t *testing.T) {
	manifest := `{"api":2,"id":"demo","name":"Demo","version":"1","backend":{"type":"wazero","entry":"backend.wasm","abi":1},"contributes":{"tools":[{"name":"demo_write","description":"Write","input_schema":{"type":"object"},"modes":["ask"],"effect":"write","requires_permission":false}]}}`
	if _, err := NewStore(t.TempDir()).Install(archive(t, map[string]string{"manifest.json": manifest, "backend.wasm": "wasm"})); err == nil {
		t.Fatal("a write tool bypassing permission in ask mode was accepted")
	}
	manifest = `{"api":2,"id":"demo","name":"Demo","version":"1","backend":{"type":"wazero","entry":"backend.wasm","abi":1},"contributes":{"tools":[{"name":"demo_write","description":"Write","input_schema":{"type":"object"},"modes":["ask"],"effect":"write"}]}}`
	if _, err := NewStore(t.TempDir()).Install(archive(t, map[string]string{"manifest.json": manifest, "backend.wasm": "wasm"})); err != nil {
		t.Fatalf("a write tool keeping the permission prompt was rejected: %v", err)
	}
}

func TestManifestV2RestrictedCustomModeToolCannotBypassPermission(t *testing.T) {
	for _, tc := range []struct {
		name     string
		toolMode string
		modeTool string
	}{
		{name: "tool names custom mode", toolMode: `,"modes":["demo/review"]`},
		{name: "mode names tool", modeTool: `,"tools":["demo_write"]`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			manifest := `{"api":2,"id":"demo","name":"Demo","version":"1","backend":{"type":"wazero","entry":"backend.wasm","abi":1},"contributes":{"tools":[{"name":"demo_write","description":"Write","input_schema":{"type":"object"}` + tc.toolMode + `,"effect":"write","requires_permission":false}],"modes":[{"id":"demo/review","base":"ask"` + tc.modeTool + `}]}}`
			if _, err := NewStore(t.TempDir()).Install(archive(t, map[string]string{"manifest.json": manifest, "backend.wasm": "wasm"})); err == nil {
				t.Fatal("a write tool bypassing permission in an ask-based custom mode was accepted")
			}
		})
	}
}

func TestCheckEnabledRevalidatesReplacementWithSameSizeAndModTime(t *testing.T) {
	home := t.TempDir()
	store := NewStore(home)
	entry, err := store.Install(fixture(t))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.SetEnabled(entry.ID, entry.SHA256, true); err != nil {
		t.Fatal(err)
	}
	if err := store.CheckEnabled(entry.ID, entry.SHA256); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(store.dir, entry.ID+".json")
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	updated := bytes.Replace(data, []byte(`"enabled":true`), []byte(`"enabled":null`), 1)
	if bytes.Equal(updated, data) || len(updated) != len(data) {
		t.Fatal("fixture did not change the enabled flag at the same size")
	}
	temp := filepath.Join(store.dir, "external.tmp")
	if err := os.WriteFile(temp, updated, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(temp, info.ModTime(), info.ModTime()); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(temp, path); err != nil {
		t.Fatal(err)
	}
	if err := store.CheckEnabled(entry.ID, entry.SHA256); !errors.Is(err, ErrUnavailable) {
		t.Fatal("replacement with the same size and mtime was admitted")
	}
}

func BenchmarkExtensionAuthorization(b *testing.B) {
	store := NewStore(b.TempDir())
	asset := make([]byte, 4<<20)
	random := rand.NewChaCha8([32]byte{})
	_, _ = random.Read(asset)
	entry, err := store.Install(archive(b, map[string]string{
		"manifest.json": `{"api":1,"id":"bench","name":"Bench","version":"1","ui":{"entry":"main.js"}}`,
		"main.js":       "export {}", "data.bin": string(asset),
	}))
	if err != nil {
		b.Fatal(err)
	}
	if _, err := store.SetEnabled(entry.ID, entry.SHA256, true); err != nil {
		b.Fatal(err)
	}
	if err := store.CheckEnabled(entry.ID, entry.SHA256); err != nil {
		b.Fatal(err)
	}
	b.Run("unchanged", func(b *testing.B) {
		for b.Loop() {
			if err := store.CheckEnabled(entry.ID, entry.SHA256); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("revalidate", func(b *testing.B) {
		root, err := os.OpenRoot(store.dir)
		if err != nil {
			b.Fatal(err)
		}
		defer func() { _ = root.Close() }()
		for b.Loop() {
			if _, err := store.readEnabled(root, entry.ID, entry.SHA256); err != nil {
				b.Fatal(err)
			}
		}
	})
}
