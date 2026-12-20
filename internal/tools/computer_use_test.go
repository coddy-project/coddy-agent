package tools

import (
	"context"
	"errors"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/config"
)

func TestComputerUseOptIn(t *testing.T) {
	cfg := &config.Config{}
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

func TestDisabledComputerUseRejectsBeforeScript(t *testing.T) {
	env := &Env{RunEvals: func(context.Context, string, int) (string, error) {
		t.Fatal("ran script without desktop support")
		return "", nil
	}}
	if _, err := runEvalsTool(false).Execute(t.Context(), `{"computer_use":true,"code":"return 1"}`, env); err == nil {
		t.Fatal("desktop request accepted")
	}
}
