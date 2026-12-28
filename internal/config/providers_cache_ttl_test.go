package config_test

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/config"
)

func TestProviderCacheTTLValidation(t *testing.T) {
	for _, tc := range []struct {
		provider string
		ttl      string
		valid    bool
	}{
		{"anthropic", "", true},
		{"anthropic", "5m", true},
		{"anthropic", "1h", true},
		{"anthropic", "30m", false},
		{"openai", "", true},
		{"openai", "5m", false},
		{"kimi", "1h", false},
	} {
		t.Run(tc.provider+"/"+tc.ttl, func(t *testing.T) {
			body := fmt.Appendf(nil, `{"providers":[{"name":"backend","type":%q,"cache_ttl":%q}],"models":[{"model":"backend/model"}],"agent":{"model":"backend/model"}}`, tc.provider, tc.ttl)
			_, err := config.ParseAndValidateConfigJSON(body, config.Paths{})
			if tc.valid && err != nil {
				t.Fatalf("valid config rejected: %v", err)
			}
			if !tc.valid && (err == nil || !strings.Contains(err.Error(), "providers[backend].cache_ttl")) {
				t.Fatalf("expected error at providers[backend].cache_ttl, got %v", err)
			}
		})
	}
}

func TestProviderCacheTTLRoundTrip(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	paths := config.Paths{Home: dir, CWD: dir, ConfigPath: path}
	const source = `providers:
  - name: backend
    type: anthropic
    cache_ttl: 1h
models:
  - model: backend/model
agent:
  model: backend/model
`
	if err := os.WriteFile(path, []byte(source), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.LoadWithPaths(paths)
	if err != nil {
		t.Fatal(err)
	}
	body, err := json.Marshal(config.ConfigToJSONDTO(cfg))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(body), `"cache_ttl":"1h"`) {
		t.Error("Settings JSON lost cache_ttl: 1h")
	}
	cfg, err = config.ParseAndValidateConfigJSON(body, paths)
	if err != nil {
		t.Fatal(err)
	}
	resolved, err := cfg.ResolveLLM("backend/model")
	if err != nil {
		t.Fatal(err)
	}
	if got := resolved.CacheTTL; got != "1h" {
		t.Errorf("resolved CacheTTL = %q, want 1h", got)
	}
	saved, err := config.MarshalConfigYAML(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(saved), "cache_ttl: 1h") {
		t.Error("saved YAML lost cache_ttl: 1h")
	}
}

func TestProviderCacheTTLSchemas(t *testing.T) {
	settings, err := config.UISchemaJSON()
	if err != nil {
		t.Fatal(err)
	}
	for name, data := range map[string][]byte{"config": config.ConfigSchemaJSON(), "settings": settings} {
		t.Run(name, func(t *testing.T) {
			var schema map[string]any
			if err := json.Unmarshal(data, &schema); err != nil {
				t.Fatal(err)
			}
			prop := schemaAt(t, schema, "properties", "providers", "items", "properties", "cache_ttl")
			if want := []any{"", "5m", "1h"}; prop["type"] != "string" || !reflect.DeepEqual(prop["enum"], want) {
				t.Errorf("cache_ttl must be a string with enum %v, got %v", want, prop)
			}
		})
	}
}
