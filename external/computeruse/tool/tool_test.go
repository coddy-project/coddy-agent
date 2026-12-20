//go:build computeruse

package tool

import (
	"context"
	"strings"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/config"
)

func TestDisabledInputsAreAbsentFromSchema(t *testing.T) {
	cfg := config.DefaultComputerUseConfig()
	cfg.Input.AllowMouse, cfg.Input.AllowKeyboard = false, false
	tool := New(cfg)
	props := tool.Definition.InputSchema.(map[string]any)["properties"].(map[string]any)
	for _, key := range []string{"x", "y", "to_x", "to_y", "steps", "ref", "key", "text"} {
		if _, ok := props[key]; ok {
			t.Errorf("disabled property %q exposed", key)
		}
	}
	actions := props["action"].(map[string]any)["enum"].([]string)
	for _, action := range actions {
		switch action {
		case "screenshot", "wait", "windows", "controls":
		default:
			t.Errorf("disabled action %q exposed", action)
		}
	}
}

func TestDescriptionReflectsDesktopPolicy(t *testing.T) {
	cfg := config.DefaultComputerUseConfig()
	cfg.Scripts.AllowScripts = false
	cfg.Input.AllowMouse = false
	cfg.Input.AllowKeyboard = false
	desc := New(cfg).Definition.Description
	for _, hint := range []string{"run_evals_tool", "ctrl+a", "pointer actions"} {
		if strings.Contains(desc, hint) {
			t.Errorf("advertises disabled %q", hint)
		}
	}
	cfg.Scripts.AllowScripts = true
	cfg.Scripts.MaxActions = 4
	cfg.Scripts.DefaultActions = 2
	if !strings.Contains(New(cfg).Definition.Description, "max_actions:1..4 (default 2)") {
		t.Error("missing configured script budget")
	}
}

func TestInvalidResolutionFailsClosed(t *testing.T) {
	cfg := config.DefaultComputerUseConfig()
	cfg.Screenshot.Resolution = "broken"
	_, err := New(cfg).Execute(context.Background(), `{"action":"screenshot"}`, nil)
	if err == nil || !strings.Contains(err.Error(), "resolution") {
		t.Fatalf("got %v", err)
	}
}

func TestSourceResolutionToken(t *testing.T) {
	cfg := config.DefaultComputerUseConfig()
	for _, old := range []string{"original", "raw"} {
		cfg.Screenshot.Resolution = old
		_, err := New(cfg).Execute(context.Background(), `{"action":"screenshot"}`, nil)
		if err == nil || !strings.Contains(err.Error(), "resolution") {
			t.Fatalf("old token %q accepted: %v", old, err)
		}
	}
	cfg.Screenshot.Resolution = "source"
	_, err := New(cfg).Execute(context.Background(), `{"action":"screenshot"}`, nil)
	if err == nil || strings.Contains(err.Error(), "resolution") {
		t.Fatalf("source rejected: %v", err)
	}
}
