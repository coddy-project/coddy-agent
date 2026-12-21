package extensions

import (
	"strings"
	"testing"
)

func TestPermissionDecisionScope(t *testing.T) {
	for _, event := range []string{"PrePermissionDecision", "PostPermissionDecision"} {
		var m Manifest
		m.API = 4
		m.Backend.Entry = "main.wasm"
		m.Contributes.Hooks = []HookManifest{{Handler: "check", Event: event}}
		m.Permissions = []string{"hooks.run"}
		if validateV4(m) == nil {
			t.Fatal("missing permission", event)
		}
		m.Permissions = append(m.Permissions, "permissions.decide")
		if err := validateV4(m); err != nil {
			t.Fatal(err)
		}
		m.API = 3
		if validateV4(m) == nil {
			t.Fatal("legacy scope")
		}
	}
}

func TestExtensionV4Grants(t *testing.T) {
	valid := `{"api":4,"id":"ide","name":"IDE","version":"1","ui":{"entry":"main.js"},"permissions":["tools.execute"],"contributes":{"tool_executors":[{"id":"native","handler":"editor","tools":["edit"]}]}}`
	for _, pair := range [][2]string{{"api\":4", "api\":3"}, {"tools.execute", "ide.actions"}, {"edit\"", "run_command\""}, {"editor", "backend"}} {
		raw := strings.Replace(valid, pair[0], pair[1], 1)
		if _, err := parse(archive(t, map[string]string{"manifest.json": raw, "main.js": "export {}"})); err == nil {
			t.Fatal(raw)
		}
	}
	if _, err := parse(archive(t, map[string]string{"manifest.json": valid, "main.js": "export {}"})); err != nil {
		t.Fatal(err)
	}
}

func TestExtensionV4APIMethods(t *testing.T) {
	const valid = `{"api":4,"id":"demo","name":"Demo","version":"1","permissions":["api.publish","kv"],"backend":{"type":"wazero","entry":"backend.wasm","abi":1},"contributes":{"api_methods":[{"name":"demo.echo","uses":["kv"]}]}}`
	for _, pair := range [][2]string{{`"api":4`, `"api":3`}, {"api.publish", "ui.page"}, {"demo.echo", "bad method"}, {`"kv"`, `"workspace.read"`}, {`"uses":["kv"]`, `"uses":[]},{"name":"demo.echo"`}, {`"backend"`, `"other"`}, {"", ""}} {
		raw := strings.Replace(valid, pair[0], pair[1], 1)
		_, err := parse(archive(t, map[string]string{"manifest.json": raw, "backend.wasm": wasmFixture(t)}))
		if (err == nil) != (raw == valid) {
			t.Errorf("manifest %s: %v", raw, err)
		}
	}
}

// The same cached module serves successive methods with different grants.
// A missing uses list must still restrict a package that has broader scopes.
func TestNamespaceMethodHostUses(t *testing.T) {
	runtime, entry, home := goGuestRuntime(t)
	host := &LocalHost{Home: home}
	payload := map[string]any{"calls": []map[string]any{{"operation": "time.now"}}}
	for _, tc := range []struct {
		uses []string
		code string
	}{{nil, "permission_denied"}, {[]string{"channels.serve"}, ""}, {[]string{"kv"}, "permission_denied"}} {
		result := callGoGuest(t, WithHostUses(t.Context(), tc.uses), runtime, entry, "test.host", payload, host)
		if len(result.Results) != 1 || result.Results[0].code() != tc.code {
			t.Fatalf("uses %v: %+v", tc.uses, result)
		}
	}
}
