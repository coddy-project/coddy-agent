package config

import (
	"bytes"
	"encoding/json"
	"testing"

	"github.com/santhosh-tekuri/jsonschema/v6"
	"gopkg.in/yaml.v3"
)

func TestHostCredentialReferencesSchema(t *testing.T) {
	const source = `providers:
  - name: test
    type: openai
    api_key_ref: 0123456789abcdef0123456789abcdef
httpserver:
  remotes:
    - name: test
      url: https://example.com
      token_ref: 0123456789abcdef0123456789abcdef
`
	var doc yaml.Node
	if err := yaml.Unmarshal([]byte(source), &doc); err != nil {
		t.Fatal(err)
	}
	findings, err := validateAgainstSchema(doc.Content[0])
	if err != nil {
		t.Fatal(err)
	}
	if len(findings) != 0 {
		t.Fatalf("valid references rejected: %+v", findings)
	}
	ui, err := UISchemaJSON()
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"api_key_ref", "token_ref"} {
		if bytes.Contains(ui, []byte(key)) {
			t.Errorf("settings editor exposes %s", key)
		}
	}
}

func TestHostCredentialReferencesJSONSchema(t *testing.T) {
	var document any
	if err := json.Unmarshal(ConfigSchemaJSON(), &document); err != nil {
		t.Fatal(err)
	}
	compiler := jsonschema.NewCompiler()
	const location = "https://coddy.invalid/config.schema.json"
	if err := compiler.AddResource(location, document); err != nil {
		t.Fatal(err)
	}
	schema, err := compiler.Compile(location)
	if err != nil {
		t.Fatal(err)
	}
	const ref = "0123456789abcdef0123456789abcdef"
	for _, tc := range []struct {
		name     string
		provider map[string]any
		remote   map[string]any
		valid    bool
	}{
		{"references", map[string]any{"api_key_ref": ref}, map[string]any{"token_ref": ref}, true},
		{"provider key conflict", map[string]any{"api_key_ref": ref, "api_key": "key"}, nil, false},
		{"provider command conflict", map[string]any{"api_key_ref": ref, "api_key_command": "command"}, nil, false},
		{"remote token conflict", nil, map[string]any{"token_ref": ref, "token": "token"}, false},
		{"uppercase provider reference", map[string]any{"api_key_ref": "ABCDEF0123456789abcdef0123456789"}, nil, false},
		{"short remote reference", nil, map[string]any{"token_ref": "abc"}, false},
		{"ordinary credentials", map[string]any{"api_key": "key", "api_key_command": "command"}, map[string]any{"token": "token"}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			provider := map[string]any{"name": "test", "type": "openai"}
			for k, v := range tc.provider {
				provider[k] = v
			}
			remote := map[string]any{"name": "test", "url": "https://example.com"}
			for k, v := range tc.remote {
				remote[k] = v
			}
			input := map[string]any{"providers": []any{provider}, "httpserver": map[string]any{"remotes": []any{remote}}}
			err := schema.Validate(input)
			if (err == nil) != tc.valid {
				t.Errorf("validation error = %v, want valid = %v", err, tc.valid)
			}
		})
	}
}
