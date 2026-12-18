package mcp

import (
	"encoding/json"
	"testing"
)

func schemaJSON(t *testing.T, s string) any {
	t.Helper()
	var v any
	if err := json.Unmarshal([]byte(s), &v); err != nil {
		t.Fatal(err)
	}
	return v
}

func TestToolSchemaHeaders(t *testing.T) {
	input := schemaJSON(t, `{"type":"object","properties":{"nested":{"type":"object","properties":{"s":{"type":"string","x-mcp-header":"Text"},"i":{"type":"integer","x-mcp-header":"Count"}}}}}`)
	s, err := validateToolSchema(input, nil, true)
	if err != nil {
		t.Fatal(err)
	}
	h, err := s.paramHeaders(json.RawMessage(`{"nested":{"s":"line\nhello","i":42}}`))
	if err != nil {
		t.Fatal(err)
	}
	if h.Get("Mcp-Param-Text") != "=?base64?bGluZQpoZWxsbw==?=" || h.Get("Mcp-Param-Count") != "42" {
		t.Fatalf("headers: %v", h)
	}
	if _, err := s.paramHeaders(json.RawMessage(`{"nested":{"i":9007199254740992}}`)); err == nil {
		t.Fatal("unsafe integer accepted")
	}
	if got := encodeMCPHeader("=?base64?literal?="); got != "=?base64?PT9iYXNlNjQ/bGl0ZXJhbD89?=" {
		t.Fatal(got)
	}
}

func TestToolSchemaNullHeaderOmitted(t *testing.T) {
	s, err := validateToolSchema(schemaJSON(t, `{"type":"object","properties":{"a":{"type":"string","x-mcp-header":"A"}}}`), nil, true)
	if err != nil {
		t.Fatal(err)
	}
	h, err := s.paramHeaders(json.RawMessage(`{"a":null}`))
	if err != nil || len(h) != 0 {
		t.Fatalf("null should omit header, got %v, %v", h, err)
	}
}

func TestToolSchemaAnnotationLocations(t *testing.T) {
	valid := `{"type":"object","default":{"x-mcp-header":"not an annotation"},"examples":[{"x-mcp-header":"data"}],"properties":{"x-mcp-header":{"type":"string","x-mcp-header":"Actual"},"value":{"type":"string","default":{"x-mcp-header":"data"}}}}`
	s, err := validateToolSchema(schemaJSON(t, valid), nil, true)
	if err != nil {
		t.Fatal(err)
	}
	h, err := s.paramHeaders(json.RawMessage(`{"x-mcp-header":"yes"}`))
	if err != nil || h.Get("Mcp-Param-Actual") != "yes" {
		t.Fatalf("property header: %v, %v", h, err)
	}
	for _, schema := range []string{
		`{"type":"object","properties":{"a":{"items":{"type":"string","x-mcp-header":"A"}}}}`,
		`{"type":"object","oneOf":[{"properties":{"a":{"type":"string","x-mcp-header":"A"}}}]}`,
		`{"type":"object","$defs":{"a":{"type":"string","x-mcp-header":"A"}},"properties":{"a":{"$ref":"#/$defs/a"}}}`,
	} {
		if _, err := validateToolSchema(schemaJSON(t, schema), nil, true); err == nil {
			t.Errorf("accepted non-static annotation: %s", schema)
		}
	}
}

func TestToolSchemaValidation(t *testing.T) {
	for _, input := range []string{
		`{"type":"object","properties":{"a":{"type":"number","x-mcp-header":"A"}}}`,
		`{"type":"object","properties":{"a":{"type":"string","x-mcp-header":"A"},"b":{"type":"boolean","x-mcp-header":"a"}}}`,
		`{"type":"object","allOf":[{"properties":{"a":{"type":"string","x-mcp-header":"A"}}}]}`,
		`{"type":"object","properties":{"a":{"type":"invalid"}}}`,
		`{"type":"object","$schema":"https://invalid.example/schema"}`,
		`{"type":"object","properties":{"a":{"$ref":"https://example.com/schema"}}}`,
	} {
		if _, err := validateToolSchema(schemaJSON(t, input), nil, true); err == nil {
			t.Errorf("accepted %s", input)
		}
	}
	s, err := validateToolSchema(schemaJSON(t, `{"type":"object"}`), schemaJSON(t, `{"type":"object","required":["ok"],"properties":{"ok":{"type":"boolean"}}}`), true)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.validateOutput(json.RawMessage(`{"ok":true}`)); err != nil {
		t.Fatal(err)
	}
	if err := s.validateOutput(json.RawMessage(`{"ok":"yes"}`)); err == nil {
		t.Fatal("invalid output accepted")
	}
	if err := s.validateOutput(nil); err != nil {
		t.Fatal(err)
	}
}

func TestToolSchemaEdgeCases(t *testing.T) {
	for _, s := range []string{
		`{"type":"object","properties":{"p":{"type":"string","x-mcp-header":"bad name"}}}`,
		`{"type":"object","properties":{"p":{"type":"string","x-mcp-header":""}}}`,
		`{"type":"object","properties":{"p":{"type":["string","null"],"x-mcp-header":"P"}}}`,
		`{"type":"object","properties":{"p":{"type":"array","items":{"type":"string","x-mcp-header":"P"}}}}`,
	} {
		if _, err := validateToolSchema(schemaJSON(t, s), nil, true); err == nil {
			t.Errorf("accepted %s", s)
		}
		if _, err := validateToolSchema(schemaJSON(t, s), nil, false); err != nil {
			t.Errorf("stdio %s: %v", s, err)
		}
	}
	input := schemaJSON(t, `{"$schema":"http://json-schema.org/draft-07/schema#","type":"object","definitions":{"x":{"type":"string"}},"properties":{"a":{"$ref":"#/definitions/x"},"b":{"type":"integer","x-mcp-header":"B"}}}`)
	s, err := validateToolSchema(input, nil, true)
	if err != nil {
		t.Fatal(err)
	}
	for _, raw := range []string{`{"b":1.5}`, `{"b":"1"}`, `[]`, `{} {}`} {
		if _, err := s.paramHeaders(json.RawMessage(raw)); err == nil {
			t.Errorf("accepted %s", raw)
		}
	}
	h, err := s.paramHeaders(json.RawMessage(`{"b":1e2}`))
	if err != nil || h.Get("Mcp-Param-B") != "100" {
		t.Fatalf("%v %v", h, err)
	}
}

func TestMCPHeaderEncoding(t *testing.T) {
	cases := map[string]string{"simple": "simple", "a b": "a b", "a\tb": "a\tb", " a": "=?base64?IGE=?=", "é": "=?base64?w6k=?=", "a\rb": "=?base64?YQ1i?="}
	for in, want := range cases {
		if got := encodeMCPHeader(in); got != want {
			t.Errorf("%q: %q != %q", in, got, want)
		}
	}
}
