//go:build memory

package agent

import (
	"context"
	"strings"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/llm"
	"github.com/EvilFreelancer/coddy-agent/internal/session"
)

// The memory subagent never runs on a model a local ACP agent serves: such an
// agent would take the memory task for the user's request.
func TestMemoryFallbacksLeaveACPModelsOut(t *testing.T) {
	cfg := &config.Config{
		Providers: []config.ProviderConfig{
			{Name: "agent", Type: "acp", ACP: &config.ACPProviderConfig{Command: "claude-agent-acp"}},
			{Name: "fake", Type: "openai", APIKey: "test"},
		},
		Models: []config.ModelEntry{{Model: "agent/default"}, {Model: "fake/small"}, {Model: "fake/big"}},
	}
	got := memoryFallbackModels(cfg, []string{"agent/default", "fake/small"}, "agent/default")
	if strings.Join(got, ",") != "fake/small" {
		t.Fatalf("fallbacks = %v, want only the models that are not agents", got)
	}
	got = memoryFallbackModels(cfg, nil, "fake/big")
	if strings.Join(got, ",") != "fake/big" {
		t.Fatalf("fallbacks = %v, want the session's own model", got)
	}
}

func TestMemorySpawnRejectsACPPrimary(t *testing.T) {
	for _, tc := range []struct {
		name, provider, configured, parent, override string
		wantError                                    bool
	}{
		{name: "configured ACP", provider: "acp", configured: subagentACPModel, wantError: true},
		{name: "configured Cursor", provider: config.CursorProviderType, configured: subagentACPModel, wantError: true},
		{name: "inherited ACP", provider: "acp", parent: subagentACPModel, wantError: true},
		{name: "explicit spawn override", provider: "acp", override: subagentACPModel, wantError: true},
		{name: "native from ACP parent", provider: "acp", parent: subagentACPModel, configured: "fake/model"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rig := newSubagentRig(t, func(cfg *config.Config) {
				addSubagentACPModel(cfg, tc.provider)
				cfg.Memory.Enabled, cfg.Memory.Model = true, tc.configured
			})
			rig.parent.SetSelectedModelID(tc.parent)
			rig.setChildProvider(func(*session.State) llm.Provider { return scripted(answerStep("native memory report")) })
			req := spawnMemoryReq("find the memory note")
			req.Model = tc.override
			result, err := rig.parentAgent().spawnSubagent(context.Background(), req)
			if tc.wantError {
				if err == nil || !strings.Contains(err.Error(), "memory.model") || !strings.Contains(err.Error(), subagentACPModel) || len(rig.agentTasks()) != 0 {
					t.Fatalf("expected refusal before launch for %s, got %v / %s", subagentACPModel, err, result)
				}
				return
			}
			if err != nil || !strings.Contains(result, "native memory report") || rig.lastAgentTask().Agent.Model != "fake/model" {
				t.Fatalf("expected native memory child to complete, got %v / %s", err, result)
			}
		})
	}
}

func TestMemoryProviderRechecksACPAfterConfigReload(t *testing.T) {
	for _, tc := range []struct {
		name, primary, fallback string
		wantError               bool
	}{
		{name: "primary became ACP", primary: subagentACPModel, wantError: true},
		{name: "fallback became ACP", primary: "fake/model", fallback: subagentACPModel},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rig := newSubagentRig(t, func(cfg *config.Config) { addSubagentACPModel(cfg, "openai") })
			st := &session.State{ID: "memory", CWD: rig.cwd, SelectedModelID: tc.primary}
			st.SetSubagentMeta(session.SubagentMeta{Kind: session.SubagentKindMemory, FallbackModels: []string{tc.fallback}})
			next := *rig.cfg
			next.Providers = append([]config.ProviderConfig(nil), rig.cfg.Providers...)
			next.FindProvider("local-agent").Type = "acp"
			a := NewAgent(&next, st, nil, nil)
			var created []string
			a.SetProviderFactory(func(in llm.ProviderInput) (llm.Provider, error) {
				created = append(created, in.Type)
				return scripted(answerStep("native memory report")), nil
			})
			_, err := a.getProvider("agent")
			if tc.wantError {
				if err == nil || !strings.Contains(err.Error(), "memory.model") || len(created) != 0 {
					t.Fatalf("expected refusal before building a provider, got %v; built %v", err, created)
				}
			} else if err != nil || strings.Join(created, ",") != "openai" {
				t.Fatalf("expected only the native provider, got %v; built %v", err, created)
			}
		})
	}
}
