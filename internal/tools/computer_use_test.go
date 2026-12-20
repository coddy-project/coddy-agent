package tools

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/config"
)

func TestComputerUseOptIn(t *testing.T) {
	cfg := &config.Config{ComputerUse: config.DefaultComputerUseConfig()}
	for _, enabled := range []bool{false, true} {
		cfg.ComputerUse.Enable = enabled
		r := NewRegistryFor(cfg)
		tool, ok := r.Get(ToolComputerUse)
		want := enabled && ComputerUseBuilt
		if ok != want {
			t.Fatalf("enable=%t: registered=%t, want %t", enabled, ok, want)
		}
		eval, _ := r.Get(ToolRunEvals)
		props := eval.Definition.InputSchema.(map[string]any)["properties"].(map[string]any)
		for _, key := range []string{"computer_use", "max_actions"} {
			if _, exists := props[key]; exists != want {
				t.Fatalf("enable=%t: unexpected %s schema", enabled, key)
			}
		}
		if !ok {
			continue
		}
		if !tool.RequiresPermission {
			t.Fatal("missing permission gate")
		}
		refusal := errors.New("text-only model")
		env := &Env{ImageRefusal: func() error { return refusal }, AttachImage: func(string, string, []byte) error { t.Fatal("unexpected capture"); return nil }}
		if _, err := tool.Execute(context.Background(), `{"action":"click","x":0,"y":0}`, env); !errors.Is(err, refusal) {
			t.Fatalf("expected refusal before driver start, got %v", err)
		}
	}
}

func TestComputerUseScriptsDisabledKeepDirectTool(t *testing.T) {
	cfg := &config.Config{ComputerUse: config.DefaultComputerUseConfig()}
	cfg.ComputerUse.Enable = true
	cfg.ComputerUse.Scripts.AllowScripts = false
	r := NewRegistryFor(cfg)
	if _, ok := r.Get(ToolComputerUse); ok != ComputerUseBuilt {
		t.Fatalf("direct tool registered=%t, want %t", ok, ComputerUseBuilt)
	}
	eval, _ := r.Get(ToolRunEvals)
	props := eval.Definition.InputSchema.(map[string]any)["properties"].(map[string]any)
	for _, key := range []string{"computer_use", "max_actions"} {
		if _, exists := props[key]; exists {
			t.Fatalf("disabled scripts expose %s", key)
		}
	}
	called := false
	env := &Env{RunEvals: func(context.Context, string, int) (string, error) {
		called = true
		return "", nil
	}}
	if _, err := eval.Execute(t.Context(), `{"computer_use":true,"code":"return 1"}`, env); err == nil {
		t.Fatal("disabled scripts accepted computer_use:true")
	}
	if called {
		t.Fatal("disabled scripts reached the evaluator")
	}
}

func TestComputerUseScriptBudgetSchema(t *testing.T) {
	cfg := &config.Config{ComputerUse: config.DefaultComputerUseConfig()}
	cfg.ComputerUse.Enable = true
	cfg.ComputerUse.Scripts.MaxActions = 4
	cfg.ComputerUse.Scripts.DefaultActions = 3
	r := NewRegistryFor(cfg)
	eval, _ := r.Get(ToolRunEvals)
	props := eval.Definition.InputSchema.(map[string]any)["properties"].(map[string]any)
	if !ComputerUseBuilt {
		if _, exists := props["max_actions"]; exists {
			t.Fatal("desktop schema exists without desktop support")
		}
		return
	}
	budget := props["max_actions"].(map[string]any)
	if budget["maximum"] != 4 {
		t.Fatalf("maximum=%v, want 4", budget["maximum"])
	}
	if description := budget["description"].(string); !strings.Contains(description, "default 3") || !strings.Contains(description, "maximum 4") {
		t.Fatalf("budget description %q does not describe configured limits", description)
	}
}

func TestDisabledComputerUseRejectsBeforeScript(t *testing.T) {
	env := &Env{RunEvals: func(context.Context, string, int) (string, error) {
		t.Fatal("ran script without desktop support")
		return "", nil
	}}
	if _, err := runEvalsTool(false, config.DefaultComputerUseConfig().Scripts).Execute(t.Context(), `{"computer_use":true,"code":"return 1"}`, env); err == nil {
		t.Fatal("desktop request accepted")
	}
}
