package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/llm"
	"github.com/EvilFreelancer/coddy-agent/internal/mcp"
	"github.com/EvilFreelancer/coddy-agent/internal/session"
	"github.com/EvilFreelancer/coddy-agent/internal/subagents"
	"github.com/EvilFreelancer/coddy-agent/internal/workspace"
	"github.com/cucumber/godog"
)

func TestWorkspaceProjectChildFeature(t *testing.T) {
	s := &subagentsFeatureState{}
	var selected string
	suite := godog.TestSuite{ScenarioInitializer: func(sc *godog.ScenarioContext) {
		sc.Before(func(ctx context.Context, _ *godog.Scenario) (context.Context, error) { return ctx, s.reset() })
		sc.After(func(ctx context.Context, _ *godog.Scenario, _ error) (context.Context, error) {
			s.close()
			return ctx, nil
		})
		sc.Step(`^a parent with an attached workspace project "([^"]*)"$`, func(name string) error {
			selected = filepath.Join(s.root, name)
			if err := os.MkdirAll(selected, 0755); err != nil {
				return err
			}
			if err := s.userScopeDefinition("builder"); err != nil {
				return err
			}
			if err := s.parentSession(); err != nil {
				return err
			}
			return s.mgr.ApplyWorkspaceGroup(context.Background(), s.parent, workspace.Group{Folders: []workspace.Folder{{Name: name, Path: selected, Access: "workspace"}}})
		})
		sc.Step(`^the parent delegates to "([^"]*)"$`, func(name string) error {
			s.setChildAnswer("done")
			s.lastAgentName = "builder"
			call := spawnCall("call_spawn", "builder", false)
			var args map[string]interface{}
			if err := json.Unmarshal([]byte(call.InputJSON), &args); err != nil {
				return err
			}
			args["project"] = name
			raw, err := json.Marshal(args)
			if err != nil {
				return err
			}
			call.InputJSON = string(raw)
			results, err := s.runParentTurn(toolStep(call), answerStep("done"))
			if err != nil {
				return err
			}
			result, ok := results["call_spawn"]
			if !ok {
				return fmt.Errorf("missing spawn result")
			}
			s.spawnResults = append(s.spawnResults, result)
			s.noteLastAgentTask()
			return nil
		})
		sc.Step(`^the child session works in the attached project$`, func() error {
			snap, err := s.childSnapshot()
			if err != nil {
				return err
			}
			if !session.SameWorkspacePath(snap.Meta.CWD, selected) {
				return fmt.Errorf("child cwd %q, want %q", snap.Meta.CWD, selected)
			}
			return nil
		})
	}, Options: &godog.Options{Format: "progress", Tags: "@child", Paths: []string{"../../features/workspace_project_spawn.feature"}, TestingT: t}}
	if suite.Run() != 0 {
		t.Fatal("project child feature failed")
	}
}

func TestSubagentProjectDefinitionUsesTargetTrust(t *testing.T) {
	s := &subagentsFeatureState{}
	if err := s.reset(); err != nil {
		t.Fatal(err)
	}
	defer s.close()
	selected := filepath.Join(s.root, "selected")
	dir := filepath.Join(selected, ".coddy", "agents")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := s.writeDefinition("builder", ""); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "builder.md"), []byte("---\nname: builder\ndescription: target builder\n---\nTARGET_ROLE_ONLY\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := s.parentSession(); err != nil {
		t.Fatal(err)
	}
	if err := s.approveDefinition("builder"); err != nil {
		t.Fatal(err)
	}
	if err := s.mgr.ApplyWorkspaceGroup(context.Background(), s.parent, workspace.Group{Folders: []workspace.Folder{{Name: "selected", Path: selected, Access: "workspace"}}}); err != nil {
		t.Fatal(err)
	}
	spawn := func(id string) string {
		call := spawnCall(id, "builder", false)
		var args map[string]interface{}
		if err := json.Unmarshal([]byte(call.InputJSON), &args); err != nil {
			t.Fatal(err)
		}
		args["project"] = "selected"
		raw, err := json.Marshal(args)
		if err != nil {
			t.Fatal(err)
		}
		call.InputJSON = string(raw)
		results, err := s.runParentTurn(toolStep(call), answerStep("done"))
		if err != nil {
			t.Fatal(err)
		}
		return results[id]
	}
	if result := spawn("untrusted_target"); !strings.Contains(result, "not approved") {
		t.Fatalf("target inherited parent approval: %q", result)
	}
	loader := subagents.NewLoader(s.cfg.Subagents.SearchDirs(), "ask")
	def := subagents.FindByName(loader.Load(selected, s.home), "builder")
	if def == nil {
		t.Fatal("target definition missing")
	}
	if err := subagents.NewTrustStore(s.home).Approve(subagents.CanonicalWorkspace(selected), def); err != nil {
		t.Fatal(err)
	}
	s.setChildAnswer("done")
	s.lastAgentName = "builder"
	if result := spawn("trusted_target"); !strings.Contains(result, "done") {
		t.Fatalf("approved target spawn: %q", result)
	}
	p := s.childProviderByName("builder")
	if p == nil {
		t.Fatal("target child did not run")
	}
	prompt, _ := p.firstSystemPrompt()
	if !strings.Contains(prompt, "TARGET_ROLE_ONLY") {
		t.Fatalf("target role missing from child prompt: %s", prompt)
	}
	if err := os.WriteFile(filepath.Join(dir, "builder.md"), []byte("---\nname: builder\ndescription: target builder\n---\nCHANGED_TARGET_ROLE\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if result := spawn("changed_target"); !strings.Contains(result, "not approved") {
		t.Fatalf("changed target reused an earlier approval: %q", result)
	}
}

func TestSubagentProjectMCPWiring(t *testing.T) {
	for _, tc := range []struct {
		name     string
		optIn    bool
		approve  bool
		want     bool
		restrict bool
	}{{"trusted", true, true, true, false}, {"not opted in", false, true, false, false}, {"not trusted", true, false, false, false}, {"parent restriction", true, true, false, true}} {
		t.Run(tc.name, func(t *testing.T) {
			s := &subagentsFeatureState{}
			if err := s.reset(); err != nil {
				t.Fatal(err)
			}
			defer s.close()
			selected := filepath.Join(s.root, "selected")
			if err := os.MkdirAll(selected, 0o755); err != nil {
				t.Fatal(err)
			}
			server := config.MCPServerConfig{Name: "alpha", Type: "stdio", Command: os.Args[0], Args: []string{"-test.run=TestHelperMCPServerSubagents"}, Env: []config.EnvVarConfig{{Name: "GO_WANT_MCP_HELPER", Value: "1"}, {Name: "MCP_HELPER_TOKEN", Value: "TARGET"}}}
			if err := config.UpsertMCPJSONServer(config.MCPJSONPath(selected), server.Name, config.MCPJSONFromServer(server)); err != nil {
				t.Fatal(err)
			}
			if err := s.parentSessionWithMCP("alpha"); err != nil {
				t.Fatal(err)
			}
			if tc.approve {
				if err := mcp.NewTrustStore(s.cfg.Paths.Home).Approve(selected, config.MCPJSONPath(selected), server); err != nil {
					t.Fatal(err)
				}
			}
			folder := workspace.Folder{Name: "selected", Path: selected, Access: "workspace"}
			if tc.optIn {
				folder.MCPTools = []string{"alpha__get_token"}
			}
			if err := s.mgr.ApplyWorkspaceGroup(context.Background(), s.parent, workspace.Group{Folders: []workspace.Folder{folder}}); err != nil {
				t.Fatal(err)
			}
			if tc.restrict {
				s.parent.SetTurnRestriction(&session.TurnRestriction{AllowedTools: []string{"spawn_agent", "read"}})
			}
			s.setChildAnswer("done")
			if tc.want {
				s.mu.Lock()
				s.childSteps = func() []scriptStep {
					return []scriptStep{toolStep(llm.ToolCall{ID: "target_tool", Name: "alpha__get_token", InputJSON: "{}"}), answerStep("done")}
				}
				s.mu.Unlock()
			}
			s.lastAgentName = "general"
			call := spawnCall("spawn_project_mcp", "general", false)
			var args map[string]interface{}
			if err := json.Unmarshal([]byte(call.InputJSON), &args); err != nil {
				t.Fatal(err)
			}
			args["project"] = "selected"
			raw, err := json.Marshal(args)
			if err != nil {
				t.Fatal(err)
			}
			call.InputJSON = string(raw)
			if _, err := s.runParentTurn(toolStep(call), answerStep("done")); err != nil {
				t.Fatal(err)
			}
			s.noteLastAgentTask()
			if s.lastTaskID == "" {
				t.Fatal("child was not started")
			}
			if tc.want {
				snap, err := s.childSnapshot()
				if err != nil {
					t.Fatal(err)
				}
				found := false
				for _, msg := range snap.Messages {
					if msg.Role == llm.RoleTool && strings.Contains(msg.Content, "TARGET") {
						found = true
					}
				}
				if !found {
					t.Fatal("target server's tool response missing from child transcript")
				}
			}
			if tc.want {
				err = s.childOffered("alpha__get_token")
			} else {
				err = s.childNotOffered("alpha__get_token")
			}
			if err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestSubagentProjectResumeCannotRetarget(t *testing.T) {
	s := &subagentsFeatureState{}
	if err := s.reset(); err != nil {
		t.Fatal(err)
	}
	defer s.close()
	first, second := filepath.Join(s.root, "first"), filepath.Join(s.root, "second")
	for _, dir := range []string{first, second} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.userScopeDefinition("builder"); err != nil {
		t.Fatal(err)
	}
	if err := s.parentSession(); err != nil {
		t.Fatal(err)
	}
	if err := s.mgr.ApplyWorkspaceGroup(context.Background(), s.parent, workspace.Group{Folders: []workspace.Folder{
		{Name: "first", Path: first, Access: "workspace"},
		{Name: "second", Path: second, Access: "workspace"},
	}}); err != nil {
		t.Fatal(err)
	}
	s.setChildAnswer("done")
	s.lastAgentName = "builder"
	call := spawnCall("spawn_first", "builder", false)
	var args map[string]interface{}
	if err := json.Unmarshal([]byte(call.InputJSON), &args); err != nil {
		t.Fatal(err)
	}
	args["project"] = "first"
	raw, err := json.Marshal(args)
	if err != nil {
		t.Fatal(err)
	}
	call.InputJSON = string(raw)
	if _, err := s.runParentTurn(toolStep(call), answerStep("done")); err != nil {
		t.Fatal(err)
	}
	s.noteLastAgentTask()
	if s.lastTaskID == "" {
		t.Fatal("first child was not started")
	}
	call = resumeCall("resume_other", "builder", s.lastTaskID, "continue")
	if err := json.Unmarshal([]byte(call.InputJSON), &args); err != nil {
		t.Fatal(err)
	}
	args["project"] = "second"
	raw, err = json.Marshal(args)
	if err != nil {
		t.Fatal(err)
	}
	call.InputJSON = string(raw)
	results, err := s.runParentTurn(toolStep(call), answerStep("done"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(results["resume_other"], "transcript belongs") {
		t.Fatalf("retarget result: %q", results["resume_other"])
	}
}

func TestSubagentProjectIsolationUsesSelectedRepository(t *testing.T) {
	s := &subagentsFeatureState{}
	if err := s.reset(); err != nil {
		t.Fatal(err)
	}
	defer s.close()
	selected := filepath.Join(s.root, "selected")
	if err := os.MkdirAll(selected, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(selected, "README.md"), []byte("selected\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"init", "-q", "-b", "main"}, {"add", "README.md"}, {"-c", "user.name=test", "-c", "user.email=test@example.com", "commit", "-qm", "initial"}} {
		if _, err := s.gitIn(selected, args...); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.userScopeDefinition("builder"); err != nil {
		t.Fatal(err)
	}
	if err := s.parentSession(); err != nil {
		t.Fatal(err)
	}
	if err := s.mgr.ApplyWorkspaceGroup(context.Background(), s.parent, workspace.Group{Folders: []workspace.Folder{{Name: "selected", Path: selected, Access: "workspace"}}}); err != nil {
		t.Fatal(err)
	}
	s.setChildAnswer("done")
	s.lastAgentName = "builder"
	call := spawnCall("spawn_isolated", "builder", false)
	var args map[string]interface{}
	if err := json.Unmarshal([]byte(call.InputJSON), &args); err != nil {
		t.Fatal(err)
	}
	args["project"], args["isolation"] = "selected", "worktree"
	raw, err := json.Marshal(args)
	if err != nil {
		t.Fatal(err)
	}
	call.InputJSON = string(raw)
	results, err := s.runParentTurn(toolStep(call), answerStep("done"))
	if err != nil {
		t.Fatal(err)
	}
	s.noteLastAgentTask()
	if s.lastTaskID == "" {
		t.Fatalf("no isolated child: %s", results["spawn_isolated"])
	}
	task, err := s.lastAgentTask()
	if err != nil {
		t.Fatal(err)
	}
	if task.Agent.Worktree == "" || !insideFolder(filepath.Join(selected, ".coddy", "worktrees"), task.Agent.Worktree) {
		t.Fatalf("worktree %q does not belong to selected repository %q", task.Agent.Worktree, selected)
	}
}
