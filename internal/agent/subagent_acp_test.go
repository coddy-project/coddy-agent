package agent

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"strings"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/acp"
	"github.com/EvilFreelancer/coddy-agent/internal/bgtask"
	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/llm"
	"github.com/EvilFreelancer/coddy-agent/internal/llm/acptest"
	"github.com/EvilFreelancer/coddy-agent/internal/session"
	"github.com/cucumber/godog"
)

const subagentACPModel = "local-agent/default"

func addSubagentACPModel(cfg *config.Config, providerType string) {
	cfg.Providers = append(cfg.Providers, config.ProviderConfig{
		Name: "local-agent", Type: providerType,
		ACP: &config.ACPProviderConfig{Command: "unused-test-agent", Modes: config.ACPModes{Ask: "plan"}},
	})
	cfg.Models = append(cfg.Models, config.ModelEntry{Model: subagentACPModel})
}

func TestSubagentACPBoundaryFeature(t *testing.T) {
	var rig *subagentRig
	var spawnErr error
	var logPath string
	suite := godog.TestSuite{ScenarioInitializer: func(sc *godog.ScenarioContext) {
		sc.Step(`^a parent with a configured ACP model$`, func() {
			acpCfg, path := acpLoopConfig(t, acptest.Script{})
			logPath = path
			rig = newSubagentRig(t, func(cfg *config.Config) {
				addSubagentACPModel(cfg, "acp")
				p := cfg.FindProvider("local-agent")
				p.ACP.Command = acpCfg.Providers[0].ACP.Command
				p.ACP.Args = acpCfg.Providers[0].ACP.Args
			})
		})
		sc.Step(`^the parent chooses that model for the explore subagent$`, func() {
			req := spawnReq("explore")
			req.Model = subagentACPModel
			_, spawnErr = rig.parentAgent().spawnSubagent(context.Background(), req)
		})
		sc.Step(`^the delegation is refused before starting a child$`, func() error {
			if spawnErr == nil || !strings.Contains(spawnErr.Error(), "explore") || !strings.Contains(spawnErr.Error(), subagentACPModel) {
				return fmt.Errorf("expected a refusal naming explore and %s, got %v", subagentACPModel, spawnErr)
			}
			if tasks := rig.agentTasks(); len(tasks) != 0 {
				return fmt.Errorf("refused delegation started %d tasks", len(tasks))
			}
			if bundles := rig.childBundles(); len(bundles) != 0 {
				return fmt.Errorf("refused delegation created child bundles %v", bundles)
			}
			return nil
		})
		sc.Step(`^the general subagent can still run on that model$`, func() error {
			rig.setChildProvider(func(st *session.State) llm.Provider {
				ag := NewAgent(rig.cfg, st, nil, nil)
				transport, err := ag.getProvider("agent")
				if err != nil {
					t.Errorf("create scripted ACP provider: %v", err)
					return nil
				}
				return transport.provider
			})
			req := spawnReq("general")
			req.Model = subagentACPModel
			result, err := rig.parentAgent().spawnSubagent(context.Background(), req)
			if err != nil {
				return err
			}
			if !strings.Contains(result, "echo: "+req.Prompt) {
				return fmt.Errorf("general did not complete: %s", result)
			}
			if calls := acpPrompts(t, logPath); len(calls) != 1 {
				return fmt.Errorf("ACP received %d prompts, want one from general", len(calls))
			}
			return nil
		})
	}, Options: &godog.Options{Format: "progress", Paths: []string{"../../features/subagents_acp_boundary.feature"}, TestingT: t}}
	if suite.Run() != 0 {
		t.Fatal("ACP subagent boundary feature failed")
	}
}

func TestSpawnSubagentRestrictedACPModelSelection(t *testing.T) {
	for _, tc := range []struct {
		name, provider, definition, selected, override string
		toolsetModel                                   string
		parentRestricted                               bool
	}{
		{name: "definition allowlist", provider: "acp", definition: "tools: [read]\nmodel: local-agent/default\n"},
		{name: "inherited Cursor model", provider: config.CursorProviderType, definition: "disallowed_tools: [run_command]\n", selected: subagentACPModel},
		{name: "explicit Cursor override", provider: config.CursorProviderType, definition: "disallowed_tools: [run_command]\nmodel: fake/model\n", override: subagentACPModel},
		{name: "unknown definition model falls back", provider: "acp", definition: "tools: [read]\nmodel: absent/model\n", selected: subagentACPModel},
		{name: "explicit plan child mode", provider: "acp", definition: "mode: plan\nmodel: local-agent/default\n"},
		{name: "narrower permission mode", provider: "acp", definition: "permission_mode: ask\nmodel: local-agent/default\n"},
		{name: "model toolset", provider: "acp", override: subagentACPModel, toolsetModel: subagentACPModel},
		{name: "parent model toolset", provider: "acp", override: subagentACPModel, toolsetModel: "fake/model"},
		{name: "parent turn allowlist", provider: "acp", override: subagentACPModel, parentRestricted: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rig := newSubagentRig(t, func(cfg *config.Config) {
				addSubagentACPModel(cfg, tc.provider)
				cfg.Tools.PermissionMode = config.PermModeBypass
				if tc.toolsetModel != "" {
					cfg.Toolsets = []config.Toolset{{Name: "reader", Tools: []string{"read", "spawn_agent"}}}
					cfg.FindModelEntry(tc.toolsetModel).Toolset = "reader"
				}
			})
			rig.approvedDefinition("worker", tc.definition)
			rig.parent.SetSelectedModelID(tc.selected)
			if tc.parentRestricted {
				rig.parent.SetTurnRestriction(&session.TurnRestriction{AllowedTools: []string{"read", "spawn_agent"}})
			}
			req := spawnReq("worker")
			req.Model = tc.override
			_, err := rig.parentAgent().spawnSubagent(context.Background(), req)
			if err == nil || !strings.Contains(err.Error(), "worker") || !strings.Contains(err.Error(), subagentACPModel) {
				t.Fatalf("spawn = %v, want refusal naming worker and %s", err, subagentACPModel)
			}
			if tasks := rig.agentTasks(); len(tasks) != 0 {
				t.Fatalf("refusal started %d tasks", len(tasks))
			}
		})
	}
}

func TestSpawnSubagentRestrictedACPResume(t *testing.T) {
	rig := newSubagentRig(t, func(cfg *config.Config) { addSubagentACPModel(cfg, "acp") })
	rig.approvedDefinition("worker", "")
	rig.setChildProvider(func(_ *session.State) llm.Provider {
		return scripted(answerStep("REPORT: first"), answerStep("REPORT: resumed"))
	})
	req := spawnReq("worker")
	req.Model = subagentACPModel
	first := parseSubagentEnvelope(t, mustSpawn(t, rig.parentAgent(), req))
	if first.Status != string(bgtask.StatusSucceeded) {
		t.Fatalf("first run = %+v", first)
	}

	rig.approvedDefinition("worker", "tools: [read]\n")
	req = spawnReq("worker")
	req.Resume = first.Task
	_, err := rig.parentAgent().spawnSubagent(context.Background(), req)
	if err == nil || !strings.Contains(err.Error(), "worker") || !strings.Contains(err.Error(), subagentACPModel) {
		t.Fatalf("resume = %v, want refusal naming worker and %s", err, subagentACPModel)
	}
	if tasks := rig.agentTasks(); len(tasks) != 1 {
		t.Fatalf("refusal left %d tasks, want only the original run", len(tasks))
	}

	// The call's native model override takes precedence over the stored ACP row.
	req.Model = "fake/model"
	resumed := parseSubagentEnvelope(t, mustSpawn(t, rig.parentAgent(), req))
	if resumed.Status != string(bgtask.StatusSucceeded) || resumed.Session != first.Session {
		t.Fatalf("native resume = %+v, want a successful run on %s", resumed, first.Session)
	}
}

func TestSpawnSubagentRestrictedACPAfterConfigReload(t *testing.T) {
	for _, tc := range []struct {
		name, child                 string
		toolsetBefore, toolsetAfter bool
		wantRestricted              bool
	}{
		{name: "definition", child: "explore", wantRestricted: true},
		{name: "toolset removed by reload", child: "general", toolsetBefore: true, wantRestricted: true},
		{name: "toolset added by reload", child: "general", toolsetAfter: true, wantRestricted: true},
		{name: "unrestricted child", child: "general"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			acpCfg, logPath := acpLoopConfig(t, acptest.Script{})
			toolsets := []config.Toolset{{Name: "reader", Tools: []string{"read"}}}
			rig := newSubagentRig(t, func(cfg *config.Config) {
				addSubagentACPModel(cfg, "openai")
				if tc.toolsetBefore || tc.toolsetAfter {
					cfg.FindModelEntry(subagentACPModel).Toolset = "reader"
				}
				if tc.toolsetBefore {
					cfg.Toolsets = toolsets
				}
			})
			next := *rig.cfg
			next.Providers = append([]config.ProviderConfig(nil), rig.cfg.Providers...)
			provider := next.FindProvider("local-agent")
			provider.Type, provider.ACP = "acp", acpCfg.Providers[0].ACP
			next.Toolsets = nil
			if tc.toolsetAfter {
				next.Toolsets = toolsets
			}
			var mgr *session.Manager
			runner := func(ctx context.Context, st *session.State, prompt []acp.ContentBlock, snd acp.UpdateSender) (string, error) {
				// Reload precisely after spawn has accepted the native row but
				// before the child loop takes its configuration snapshot.
				mgr.ReplaceConfig(&next)
				return NewAgent(mgr.Cfg(), st, snd, nil).Run(ctx, prompt)
			}
			mgr = session.NewManager(rig.cfg, rig.client, runner, slog.Default(), rig.cwd, rig.store)
			ctx := context.Background()
			created, err := mgr.HandleSessionNew(ctx, acp.SessionNewParams{CWD: rig.cwd})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				bgtask.Default().StopSession(created.SessionID)
				mgr.ForgetLiveSession(created.SessionID)
			})
			parent := NewAgent(rig.cfg, mgr.SessionByID(created.SessionID), rig.client, nil)
			parent.SetSubagentRuntime(mgr)
			req := spawnReq(tc.child)
			req.Model = subagentACPModel
			result := mustSpawn(t, parent, req)
			if !tc.wantRestricted {
				if env := parseSubagentEnvelope(t, result); env.Status != string(bgtask.StatusSucceeded) || !strings.Contains(result, "echo: "+req.Prompt) {
					t.Fatalf("expected the unrestricted child to finish on ACP, got %s", result)
				}
				return
			}
			if _, err := os.Stat(logPath); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("restricted child started the scripted ACP agent (log stat: %v): %s", err, result)
			}
			if env := parseSubagentEnvelope(t, result); env.Status != string(bgtask.StatusFailed) || !strings.Contains(result, "not available on a restricted turn") {
				t.Fatalf("expected the ACP restricted-turn refusal, got %s", result)
			}
		})
	}
}
