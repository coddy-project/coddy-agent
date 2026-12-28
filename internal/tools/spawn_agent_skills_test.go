package tools

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/tooling"
)

func TestSpawnAgentPassesSkills(t *testing.T) {
	cases := []struct {
		name    string
		args    string
		wantNil bool
		want    []string
	}{
		{"omitted", `{"agent":"frontend","prompt":"inspect"}`, true, nil},
		{"empty list", `{"agent":"frontend","prompt":"inspect","skills":[]}`, false, []string{}},
		{"list", `{"agent":"frontend","prompt":"inspect","skills":["api-contract"]}`, false, []string{"api-contract"}},
		{"order and duplicates", `{"agent":"frontend","prompt":"inspect","skills":["b","a","b"]}`, false, []string{"b", "a"}},
		{"dots and colons", `{"agent":"frontend","prompt":"inspect","skills":["code.review","team:lint"]}`, false, []string{"code.review", "team:lint"}},
		{"trimmed entries", `{"agent":"frontend","prompt":"inspect","skills":[" ui-review "]}`, false, []string{"ui-review"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var got tooling.SpawnRequest
			called := false
			_, err := SpawnAgentTool().Execute(context.Background(), tc.args, &tooling.Env{
				SpawnAgent: func(_ context.Context, req tooling.SpawnRequest) (string, error) {
					called = true
					got = req
					return "started", nil
				},
			})
			if err != nil {
				t.Fatal(err)
			}
			if !called {
				t.Fatal("the spawn runtime was not called")
			}
			if tc.wantNil {
				if got.Skills != nil {
					t.Fatalf("SpawnRequest.Skills = %#v, want nil for an omitted argument", got.Skills)
				}
				return
			}
			if got.Skills == nil {
				t.Fatalf("SpawnRequest.Skills = nil, want a non-nil list %v", tc.want)
			}
			if !slices.Equal(got.Skills, tc.want) {
				t.Fatalf("SpawnRequest.Skills = %v, want %v", got.Skills, tc.want)
			}
		})
	}
}

func TestSpawnAgentRejectsMalformedSkills(t *testing.T) {
	cases := map[string]string{
		"null":             `{"agent":"frontend","prompt":"inspect","skills":null}`,
		"string":           `{"agent":"frontend","prompt":"inspect","skills":"api-contract"}`,
		"number":           `{"agent":"frontend","prompt":"inspect","skills":3}`,
		"object":           `{"agent":"frontend","prompt":"inspect","skills":{"a":1}}`,
		"mixed array":      `{"agent":"frontend","prompt":"inspect","skills":["api-contract",7]}`,
		"null entry":       `{"agent":"frontend","prompt":"inspect","skills":[null]}`,
		"empty entry":      `{"agent":"frontend","prompt":"inspect","skills":[""]}`,
		"csv entry":        `{"agent":"frontend","prompt":"inspect","skills":["a,b"]}`,
		"mask":             `{"agent":"frontend","prompt":"inspect","skills":["api-*"]}`,
		"path":             `{"agent":"frontend","prompt":"inspect","skills":["skills/api-contract"]}`,
		"leading slash":    `{"agent":"frontend","prompt":"inspect","skills":["/api-contract"]}`,
		"whitespace entry": `{"agent":"frontend","prompt":"inspect","skills":["   "]}`,
	}
	for label, args := range cases {
		t.Run(label, func(t *testing.T) {
			called := false
			_, err := SpawnAgentTool().Execute(context.Background(), args, &tooling.Env{
				SpawnAgent: func(_ context.Context, _ tooling.SpawnRequest) (string, error) {
					called = true
					return "started", nil
				},
			})
			if err == nil {
				t.Fatalf("%s: expected an error, not a spawn", label)
			}
			if called {
				t.Fatalf("%s: malformed skills must not reach the spawn runtime", label)
			}
		})
	}
}

func TestSpawnAgentSchemaDescribesSkills(t *testing.T) {
	schema, ok := SpawnAgentTool().Definition.InputSchema.(map[string]interface{})
	if !ok {
		t.Fatal("spawn_agent schema is not an object")
	}
	props, ok := schema["properties"].(map[string]interface{})
	if !ok {
		t.Fatal("spawn_agent schema has no properties")
	}
	skills, ok := props["skills"].(map[string]interface{})
	if !ok {
		t.Fatal("spawn_agent schema has no skills property")
	}
	if skills["type"] != "array" {
		t.Fatalf("skills.type = %v, want array", skills["type"])
	}
	items, ok := skills["items"].(map[string]interface{})
	if !ok || items["type"] != "string" {
		t.Fatalf("skills.items = %v, want an array of strings", skills["items"])
	}
	if _, hasEnum := skills["enum"]; hasEnum {
		t.Fatal("skills schema must not enumerate available skill names")
	}
	if _, hasEnum := items["enum"]; hasEnum {
		t.Fatal("skills items schema must not enumerate available skill names")
	}
	desc, _ := skills["description"].(string)
	for _, want := range []string{"allowskills", "[]", "omit", "resume"} {
		if !strings.Contains(desc, want) {
			t.Errorf("skills description does not mention %q: %q", want, desc)
		}
	}
}
