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
