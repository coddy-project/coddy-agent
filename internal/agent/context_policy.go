package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/EvilFreelancer/coddy-agent/internal/llm"
	"github.com/EvilFreelancer/coddy-agent/internal/tools"
)

// ContextPolicy is the validated, per-submission view of the tool registry.
// Definitions and argument validation in the registry remain untouched.
type ContextPolicy struct {
	Catalog      *CatalogOptions             `json:"catalog,omitempty"`
	Descriptions map[string]ToolPresentation `json:"descriptions,omitempty"`
	Profile      *PromptProfile              `json:"profile,omitempty"`
}
type CatalogOptions struct {
	Strategy      string   `json:"strategy"`
	AlwaysInclude []string `json:"alwaysInclude,omitempty"`
	DiscoveryTool string   `json:"discoveryTool,omitempty"`
}
type ToolPresentation struct {
	Description   string `json:"description,omitempty"`
	CompactSchema bool   `json:"compactSchema,omitempty"`
}
type PromptProfile struct {
	ID                      string `json:"id"`
	System                  string `json:"system"`
	Inherit                 *bool  `json:"inherit,omitempty"`
	IncludeSkills           *bool  `json:"includeSkills,omitempty"`
	IncludeToolInstructions *bool  `json:"includeToolInstructions,omitempty"`
}

type policyKey struct{}
type turnPolicy struct {
	sessionID string
	policy    ContextPolicy
}

func WithContextPolicy(ctx context.Context, sessionID string, policy ContextPolicy) context.Context {
	return context.WithValue(ctx, policyKey{}, turnPolicy{sessionID, policy})
}

type turnCatalog struct {
	ContextPolicy
	loaded   map[string]bool
	deferred []llm.ToolDefinition
	changed  bool
}

func (a *Agent) startCatalog(ctx context.Context) {
	if a.subagent != nil {
		tools.UseUnattendedSchedulerEditors(a.registry, a.cfg)
		if a.subagent.Scheduler == nil {
			return
		}
		// A spawned child can inherit the context, never the grant.
		if grant, ok := ctx.Value(scheduledToolsKey{}).(scheduledTools); ok && grant.runID == a.state.GetID() {
			for _, tool := range grant.tools {
				a.registry.Register(tool)
			}
		}
		return
	}
	p, ok := ctx.Value(policyKey{}).(turnPolicy)
	if !ok || p.sessionID != a.state.GetID() {
		return
	}
	a.catalog = &turnCatalog{ContextPolicy: p.policy, loaded: make(map[string]bool)}
}

// Drop annotations only in schema positions. Property names (including
// "description"), defaults, enum values and validation constraints survive.
func compactToolSchema(value any) any {
	b, err := json.Marshal(value)
	if err != nil {
		return value
	}
	var schema map[string]any
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.UseNumber()
	if dec.Decode(&schema) != nil || schema == nil {
		return value
	}
	var walk func(any)
	walk = func(v any) {
		obj, ok := v.(map[string]any)
		if !ok {
			return
		}
		for _, k := range []string{"description", "title", "examples", "$comment"} {
			delete(obj, k)
		}
		for _, k := range []string{"properties", "patternProperties", "definitions", "$defs", "dependentSchemas"} {
			children, _ := obj[k].(map[string]any)
			for _, child := range children {
				walk(child)
			}
		}
		for _, k := range []string{"items", "prefixItems", "allOf", "anyOf", "oneOf", "not", "additionalProperties", "contains", "if", "then", "else"} {
			if list, ok := obj[k].([]any); ok {
				for _, child := range list {
					walk(child)
				}
			} else {
				walk(obj[k])
			}
		}
	}
	walk(schema)
	return schema
}

func (c *turnCatalog) discoveryName() string {
	if c == nil || c.Catalog == nil || c.Catalog.Strategy != "lazy" {
		return ""
	}
	if c.Catalog.DiscoveryTool != "" {
		return c.Catalog.DiscoveryTool
	}
	return "tool_search"
}

func (c *turnCatalog) project(defs []llm.ToolDefinition, discoveryAllowed bool) []llm.ToolDefinition {
	if c == nil {
		return defs
	}
	name := c.discoveryName()
	// A real tool with that name keeps its own implementation.
	lazy := discoveryAllowed && name != "" && !offersTool(defs, name)
	c.deferred = nil
	out := make([]llm.ToolDefinition, 0, len(defs))
	for _, d := range defs {
		if override, ok := c.Descriptions[d.Name]; ok {
			if override.Description != "" {
				d.Description = override.Description
			}
			if override.CompactSchema {
				d.InputSchema = compactToolSchema(d.InputSchema)
			}
		}
		if lazy && !persistentTool(d.Name) && !c.loaded[d.Name] && !slices.Contains(c.Catalog.AlwaysInclude, d.Name) {
			c.deferred = append(c.deferred, d)
		} else {
			out = append(out, d)
		}
	}
	if len(c.deferred) > 0 {
		out = append(out, llm.ToolDefinition{Name: name, Description: "Search available tools by name or keyword. Matching tools become callable on the next step. Search before assuming a tool is unavailable.", InputSchema: map[string]any{
			"type": "object", "properties": map[string]any{"query": map[string]any{"type": "string", "maxLength": 256}}, "required": []string{"query"}, "additionalProperties": false,
		}})
	}
	return out
}

func (c *turnCatalog) discovery(name string) bool {
	return c != nil && len(c.deferred) > 0 && name == c.discoveryName()
}

func (c *turnCatalog) search(input string) (string, error) {
	var args struct {
		Query string `json:"query"`
	}
	if json.Unmarshal([]byte(input), &args) != nil || len(args.Query) > 256 || strings.TrimSpace(args.Query) == "" {
		return "", fmt.Errorf("provide a tool name or keyword in query (1 to 256 bytes)")
	}
	query := strings.ToLower(strings.TrimSpace(args.Query))
	terms := strings.Fields(query)
	var matches []string
	for _, d := range c.deferred {
		name := strings.ToLower(d.Name)
		if name == query {
			matches = []string{d.Name}
			break
		}
		if len(matches) >= 5 {
			continue
		}
		haystack := name + " " + strings.ToLower(d.Description)
		if slices.ContainsFunc(terms, func(s string) bool { return strings.Contains(haystack, s) }) {
			matches = append(matches, d.Name)
		}
	}
	if len(matches) == 0 {
		return "No matching deferred tools. Try a different keyword.", nil
	}
	for _, name := range matches {
		c.loaded[name] = true
	}
	c.changed = true
	return "Loaded for the next step: " + strings.Join(matches, ", "), nil
}
