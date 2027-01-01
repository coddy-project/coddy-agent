package tools

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/config"
)

func TestRunEvalsDescriptionSchemaAndExecution(t *testing.T) {
	for _, desktop := range []bool{false, true} {
		t.Run(map[bool]string{false: "normal", true: "desktop"}[desktop], func(t *testing.T) {
			tool := runEvalsTool(desktop, config.DefaultComputerUseConfig().Scripts)
			schema := tool.Definition.InputSchema.(map[string]any)
			props := schema["properties"].(map[string]any)
			description, ok := props["description"].(map[string]any)
			if !ok || description["type"] != "string" {
				t.Fatalf("description schema = %#v, want string", props["description"])
			}
			text, _ := description["description"].(string)
			for _, word := range []string{"short", "language", "title", "code"} {
				if !strings.Contains(strings.ToLower(text), word) {
					t.Errorf("description guidance %q missing %q", text, word)
				}
			}
			if slices.Contains(schema["required"].([]string), "description") {
				t.Fatal("description must be optional")
			}
			calls := []string{`{"code":"return 7"}`, `{"description":"Check the totals","code":"return 7"}`}
			if desktop {
				calls = append(calls, `{"description":"Inspect the desktop","computer_use":true,"code":"return 7"}`)
			}
			for _, args := range calls {
				called := false
				env := &Env{RunEvals: func(_ context.Context, code string, timeout int) (string, error) {
					called = true
					if code != "return 7" || timeout != 60 {
						t.Errorf("runner received code=%q timeout=%d", code, timeout)
					}
					return "7", nil
				}}
				got, err := tool.Execute(t.Context(), args, env)
				if err != nil || !called || got != "7" {
					t.Errorf("Execute(%s) = %q, %v; called=%t", args, got, err, called)
				}
			}
		})
	}
}
