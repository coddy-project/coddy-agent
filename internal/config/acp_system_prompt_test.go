package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestACPSystemPromptConfigRoundTrip(t *testing.T) {
	for _, providerType := range []string{"acp", CursorProviderType} {
		t.Run(providerType, func(t *testing.T) {
			assertACPSystemPromptConfigRoundTrip(t, providerType)
		})
	}
}

func assertACPSystemPromptConfigRoundTrip(t *testing.T, providerType string) {
	t.Helper()
	const want = "  $ACP_PROMPT_TEST $$ ${CODDY_HOME} ${CWD}\nsecond line\n"
	t.Setenv("ACP_PROMPT_TEST", "would expand")
	dir := t.TempDir()
	paths := Paths{Home: dir, CWD: dir, ConfigPath: filepath.Join(dir, "config.yaml")}
	disk := "providers:\n  - name: acptest\n    type: " + providerType + "\n    acp:\n      command: fake-agent\n      system_prompt: |2\n          $$ACP_PROMPT_TEST $$$$ $${CODDY_HOME} $${CWD}\n        second line\n"
	if err := os.WriteFile(paths.ConfigPath, []byte(disk), 0600); err != nil {
		t.Fatal(err)
	}
	cfg, err := LoadWithPaths(paths)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		dto, err := json.Marshal(ConfigToJSONDTO(cfg))
		if err != nil {
			t.Fatal(err)
		}
		var fields struct {
			Providers []struct{ ACP map[string]any }
		}
		if err := json.Unmarshal(dto, &fields); err != nil {
			t.Fatal(err)
		}
		if got := fields.Providers[0].ACP["system_prompt"]; got != want {
			t.Fatalf("got %v, want %q", got, want)
		}
		cfg, err = ParseAndValidateConfigJSON(dto, paths)
		if err != nil {
			t.Fatal(err)
		}
		saved, err := MarshalConfigYAMLForFile(cfg, paths.ConfigPath)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(paths.ConfigPath, saved, 0600); err != nil {
			t.Fatal(err)
		}
		cfg, err = LoadWithPaths(paths)
		if err != nil {
			t.Fatal(err)
		}
	}
	const edited = "new line with $ACP_PROMPT_TEST and $$\n"
	payload := map[string]any{"providers": []any{map[string]any{
		"name": "acptest", "type": providerType, "acp": map[string]any{"command": "fake-agent", "system_prompt": edited},
	}}}
	raw, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	next, err := ParseAndValidateConfigJSON(raw, paths)
	if err != nil {
		t.Fatal(err)
	}
	saved, err := MarshalConfigYAMLForEdit(next, cfg, cfg, paths.ConfigPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(saved), "$$ACP_PROMPT_TEST and $$$$") {
		t.Fatalf("save did not escape the literal dollars: %s", saved)
	}
	if err := os.WriteFile(paths.ConfigPath, saved, 0600); err != nil {
		t.Fatal(err)
	}
	cfg, err = LoadWithPaths(paths)
	if err != nil {
		t.Fatal(err)
	}
	if got := cfg.Providers[0].ACP.SystemPrompt; got != edited {
		t.Fatalf("edited prompt = %q, want %q", got, edited)
	}
}

func TestACPSystemPromptConfigSchema(t *testing.T) {
	root, err := loadSchema()
	if err != nil {
		t.Fatal(err)
	}
	field := root.Properties["providers"].Items.Properties["acp"].Properties["system_prompt"]
	if field == nil || field.Type.main() != "string" || !strings.Contains(field.Description, "append") {
		t.Fatalf("missing documented string field: %+v", field)
	}
	const row = "\nproviders:\n  - name: acptest\n    type: acp\n    acp:\n      command: fake-agent\n      system_prompt: "
	for _, tc := range []struct {
		value   string
		wantErr bool
	}{
		{`"use $$HOME literally"`, false},
		{"[one, two]", true},
	} {
		findings := checkConfigBytes([]byte(SchemaModeline()+row+tc.value+"\n"), Paths{})
		hasErr := false
		for _, finding := range findings {
			if finding.Severity == SeverityError && strings.Contains(finding.Path, "system_prompt") {
				hasErr = true
			}
		}
		if hasErr != tc.wantErr {
			t.Fatalf("system_prompt: %s: findings = %+v, want error %t", tc.value, findings, tc.wantErr)
		}
	}
	raw, err := json.Marshal(ConfigToJSONDTO(&Config{Providers: []ProviderConfig{{Type: CursorProviderType, ACP: CursorACPConfig(nil)}}}))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "system_prompt") {
		t.Fatal("Cursor enables the prompt by default")
	}
}
