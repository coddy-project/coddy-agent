package mcp

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"strconv"
	"strings"

	"github.com/santhosh-tekuri/jsonschema/v6"
	"golang.org/x/net/http/httpguts"
)

type toolHeader struct {
	path       []string
	name, kind string
}
type toolSchema struct {
	output  *jsonschema.Schema
	headers []toolHeader
}

type noSchemaLoader struct{}

func (noSchemaLoader) Load(url string) (any, error) {
	return nil, fmt.Errorf("external schema loading disabled: %s", url)
}

func compileToolSchema(v any) (*jsonschema.Schema, error) {
	if _, ok := v.(map[string]any); !ok {
		return nil, fmt.Errorf("schema must be an object")
	}
	c := jsonschema.NewCompiler()
	c.DefaultDraft(jsonschema.Draft2020)
	c.UseLoader(noSchemaLoader{})
	const location = "https://coddy.invalid/tool-schema"
	if err := c.AddResource(location, v); err != nil {
		return nil, err
	}
	return c.Compile(location)
}

var (
	errInputSchema  = errors.New("invalid input schema")
	errOutputSchema = errors.New("invalid output schema")
)

func validateToolSchema(input, output any, streamable bool) (*toolSchema, error) {
	m, ok := input.(map[string]any)
	if !ok || m["type"] != "object" {
		return nil, fmt.Errorf("%w: expected type object", errInputSchema)
	}
	if _, err := compileToolSchema(input); err != nil {
		return nil, fmt.Errorf("%w: %w", errInputSchema, err)
	}
	s := &toolSchema{}
	if output != nil {
		var err error
		s.output, err = compileToolSchema(output)
		if err != nil {
			return nil, fmt.Errorf("%w: %w", errOutputSchema, err)
		}
	}
	if streamable {
		if err := scanToolHeaders(input, nil, true, map[string]bool{}, &s.headers); err != nil {
			return nil, err
		}
	}
	return s, nil
}

func scanToolHeaders(v any, path []string, static bool, seen map[string]bool, headers *[]toolHeader) error {
	switch v := v.(type) {
	case map[string]any:
		if raw, exists := v["x-mcp-header"]; exists {
			name, ok := raw.(string)
			kind, typeOK := v["type"].(string)
			if !static || len(path) == 0 || !ok || !httpguts.ValidHeaderFieldName(name) || !typeOK || (kind != "string" && kind != "integer" && kind != "boolean") {
				return fmt.Errorf("invalid x-mcp-header at %v", path)
			}
			key := strings.ToLower(name)
			if seen[key] {
				return fmt.Errorf("duplicate x-mcp-header %q", name)
			}
			seen[key] = true
			*headers = append(*headers, toolHeader{append([]string(nil), path...), name, kind})
		}
		for key, child := range v {
			switch key {
			case "properties", "patternProperties", "$defs", "definitions", "dependentSchemas", "dependencies":
				props, _ := child.(map[string]any)
				for name, prop := range props {
					next := path
					reachable := key == "properties" && static
					if reachable {
						next = append(append([]string(nil), path...), name)
					}
					if err := scanToolHeaders(prop, next, reachable, seen, headers); err != nil {
						return err
					}
				}
			case "items", "additionalItems", "contains", "additionalProperties", "unevaluatedProperties", "unevaluatedItems", "propertyNames", "not", "if", "then", "else", "allOf", "anyOf", "oneOf", "prefixItems", "contentSchema":
				if err := scanToolHeaders(child, path, false, seen, headers); err != nil {
					return err
				}
			}
		}
	case []any:
		for _, child := range v {
			if err := scanToolHeaders(child, path, false, seen, headers); err != nil {
				return err
			}
		}
	}
	return nil
}

func (s *toolSchema) paramHeaders(args json.RawMessage) (http.Header, error) {
	var obj map[string]any
	dec := json.NewDecoder(bytes.NewReader(args))
	dec.UseNumber()
	if err := dec.Decode(&obj); err != nil || obj == nil {
		return nil, fmt.Errorf("arguments must be a JSON object")
	}
	if err := dec.Decode(new(any)); err != io.EOF {
		return nil, fmt.Errorf("invalid arguments JSON")
	}
	result := make(http.Header)
	for _, h := range s.headers {
		var v any = obj
		found := true
		for _, key := range h.path {
			m, ok := v.(map[string]any)
			if !ok {
				found = false
				break
			}
			v, ok = m[key]
			if !ok {
				found = false
				break
			}
		}
		if !found || v == nil {
			continue
		}
		var text string
		switch h.kind {
		case "string":
			x, ok := v.(string)
			if !ok {
				return nil, fmt.Errorf("header %s requires string", h.name)
			}
			text = x
		case "boolean":
			x, ok := v.(bool)
			if !ok {
				return nil, fmt.Errorf("header %s requires boolean", h.name)
			}
			text = strconv.FormatBool(x)
		case "integer":
			x, ok := v.(json.Number)
			if !ok {
				return nil, fmt.Errorf("header %s requires integer", h.name)
			}
			num := string(x)
			if len(num) > 1024 {
				return nil, fmt.Errorf("header integer %s too long", h.name)
			}
			if i := strings.IndexAny(num, "eE"); i >= 0 {
				exp, err := strconv.Atoi(num[i+1:])
				if err != nil || exp < -1024 || exp > 1024 {
					return nil, fmt.Errorf("header integer %s exponent out of range", h.name)
				}
			}
			r, ok := new(big.Rat).SetString(num)
			if !ok || !r.IsInt() || !r.Num().IsInt64() {
				return nil, fmt.Errorf("invalid header integer %s", h.name)
			}
			n := r.Num().Int64()
			if n < -9007199254740991 || n > 9007199254740991 {
				return nil, fmt.Errorf("unsafe header integer %s", h.name)
			}
			text = r.Num().String()
		}
		result.Set("Mcp-Param-"+h.name, encodeMCPHeader(text))
	}
	return result, nil
}

func (s *toolSchema) validateOutput(raw json.RawMessage) error {
	if raw == nil {
		return nil
	}
	var v any
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if err := dec.Decode(&v); err != nil {
		return fmt.Errorf("invalid structuredContent JSON")
	}
	if err := dec.Decode(new(any)); err != io.EOF {
		return fmt.Errorf("invalid structuredContent JSON")
	}
	if s.output != nil {
		return s.output.Validate(v)
	}
	return nil
}

func encodeMCPHeader(value string) string {
	safe := !strings.HasPrefix(value, "=?base64?") || !strings.HasSuffix(value, "?=")
	if len(value) > 0 && (value[0] == ' ' || value[0] == '\t' || value[len(value)-1] == ' ' || value[len(value)-1] == '\t') {
		safe = false
	}
	for i := 0; i < len(value); i++ {
		if value[i] != '\t' && (value[i] < 0x20 || value[i] > 0x7e) {
			safe = false
			break
		}
	}
	if safe {
		return value
	}
	return "=?base64?" + base64.StdEncoding.EncodeToString([]byte(value)) + "?="
}
