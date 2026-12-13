package agent

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cucumber/godog"

	"github.com/EvilFreelancer/coddy-agent/internal/llm"
	"github.com/EvilFreelancer/coddy-agent/internal/session"
	"github.com/EvilFreelancer/coddy-agent/internal/workspace"
)

type groupRulesTestState struct {
	*session.State
	group workspace.Group
}

func (s *groupRulesTestState) WorkspaceGroup() workspace.Group { return s.group }

func TestPromptCacheMultiRootInstructionsFeature(t *testing.T) {
	suite := godog.TestSuite{
		Name: "multi-root-instructions",
		ScenarioInitializer: func(sc *godog.ScenarioContext) {
			s := &pcRulesFeatureState{pcFeatureState: &pcFeatureState{}}
			var startup, demand string
			sc.After(func(ctx context.Context, _ *godog.Scenario, err error) (context.Context, error) {
				s.close()
				return ctx, err
			})
			sc.Step(`^a workspace group with startup and on-demand project instructions$`, func() error {
				if err := s.reset(); err != nil {
					return err
				}
				var err error
				if startup, err = s.tempDir(); err != nil {
					return err
				}
				if demand, err = s.tempDir(); err != nil {
					return err
				}
				for _, f := range []struct{ root, path, text string }{
					{s.cwd, "AGENTS.md", "PRIMARY_AGENTS"},
					{startup, "AGENTS.md", "STARTUP_AGENTS"},
					{startup, "DESIGN.md", "STARTUP_DESIGN"},
					{startup, "src/DESIGN.md", "STARTUP_NESTED_DESIGN"},
					{startup, "src/a.txt", "STARTUP_SOURCE"},
					{demand, "AGENTS.md", "DEMAND_AGENTS"},
					{demand, "DESIGN.md", "DEMAND_DESIGN"},
					{demand, "src/AGENTS.md", "DEMAND_NESTED_AGENTS"},
					{demand, "src/b.txt", "DEMAND_SOURCE"},
					{demand, "docs/DESIGN.md", "DEMAND_MENTION_DESIGN"},
					{demand, "docs/c.txt", "DEMAND_MENTION_SOURCE"},
				} {
					if err := writeRuleDoc(filepath.Join(f.root, filepath.FromSlash(f.path)), nil, f.text); err != nil {
						return err
					}
				}
				for _, r := range []struct{ root, path, glob, body string }{
					{s.cwd, ".coddy/rules/style.mdc", "", "MAIN_STYLE_RULE"},
					{startup, ".coddy/rules/style.mdc", "", "APP_STYLE_RULE"},
					{startup, ".cursor/rules/style.mdc", "", "APP_MIRROR_RULE"},
					{startup, ".coddy/rules/txt.mdc", "**/*.txt", "APP_ROOT_GLOB"},
					{demand, ".coddy/rules/style.mdc", "", "STORE_STYLE_RULE"},
					{demand, ".coddy/rules/txt.mdc", "**/*.txt", "STORE_ROOT_GLOB"},
					{demand, "src/.coddy/rules/style.mdc", "*.txt", "STORE_SRC_RULE"},
					{demand, "docs/.coddy/rules/style.mdc", "*.txt", "STORE_DOCS_RULE"},
				} {
					var header []string
					if r.glob != "" {
						header = []string{"globs: " + r.glob}
					}
					if err := writeRuleDoc(filepath.Join(r.root, filepath.FromSlash(r.path)), header, r.body); err != nil {
						return err
					}
				}
				s.buildAgent()
				s.cfg.Instructions.Files = []string{filepath.Join(startup, "AGENTS.md")}
				s.ag.state = &groupRulesTestState{s.st, workspace.Group{
					Name: "integration", Description: "Integration checkout", DependsOn: []string{"store"},
					Folders: []workspace.Folder{
						{Name: "app", Path: startup, Description: "Application code", Access: "workspace", Instructions: "startup", DependsOn: []string{"main"}},
						{Name: "store", Path: demand, Access: "read_only", Instructions: "on_demand"},
					},
				}}
				return nil
			})
			sc.Step(`^the model reads the startup project's source and the on-demand project's source$`, func() error {
				s.provider.steps = []pcStep{
					{calls: []llm.ToolCall{pcReadCall("app-read", filepath.Join(startup, "src", "a.txt"))}},
					{calls: []llm.ToolCall{pcReadCall("store-read", filepath.Join(demand, "src", "b.txt"))}},
					{text: "read both"},
				}
				return s.runPrompt("Review both projects")
			})
			sc.Step(`^the user mentions another folder of the on-demand project$`, func() error {
				return s.userNamesRules(fmt.Sprintf("Review @%q", filepath.ToSlash(filepath.Join(demand, "docs", "c.txt"))))
			})
			sc.Step(`^the first model request names the projects and carries their startup instructions and qualified always-on rules$`, func() error {
				first := s.requests()[0][0].Content
				for _, want := range []string{"integration", "Integration checkout", "Application code", filepath.Base(startup), filepath.Base(demand), "read_only", "limits this entire chat to file read tools and disables delegation", filepath.Base(s.cwd) + "/AGENTS.md", "PRIMARY_AGENTS", filepath.Base(startup) + "/AGENTS.md", "STARTUP_AGENTS", filepath.Base(startup) + "/DESIGN.md", "STARTUP_DESIGN", filepath.Base(s.cwd) + "/style", "MAIN_STYLE_RULE", filepath.Base(startup) + "/style", "APP_STYLE_RULE"} {
					if !strings.Contains(first, want) {
						return fmt.Errorf("first system message does not contain %q", want)
					}
				}
				if strings.Contains(first, "set its `project` parameter") {
					return fmt.Errorf("read-only group explains how to delegate despite disabling delegation")
				}
				return nil
			})
			sc.Step(`^on-demand instructions and scoped rules travel once with the tool result or user message that activated them$`, func() error {
				reqs := s.requests()
				if len(reqs) != 4 {
					return fmt.Errorf("got %d model requests, want 4", len(reqs))
				}
				for _, check := range []struct{ call, want string }{
					{"app-read", `name="` + filepath.Base(startup) + `/txt"`},
					{"app-read", "APP_ROOT_GLOB"},
					{"store-read", `name="` + filepath.Base(demand) + `/style"`},
					{"store-read", "STORE_STYLE_RULE"},
					{"store-read", "STORE_ROOT_GLOB"},
					{"store-read", `name="` + filepath.Base(demand) + `/src/style"`},
					{"store-read", "STORE_SRC_RULE"},
					{"app-read", `name="` + filepath.Base(startup) + `/src/DESIGN.md"`},
					{"app-read", "STARTUP_NESTED_DESIGN"},
					{"store-read", `name="` + filepath.Base(demand) + `/AGENTS.md"`},
					{"store-read", "DEMAND_AGENTS"},
					{"store-read", "DEMAND_DESIGN"},
					{"store-read", "DEMAND_NESTED_AGENTS"},
				} {
					got, _ := toolResultOf(reqs[3], check.call)
					if !strings.Contains(got, check.want) {
						return fmt.Errorf("%s result does not carry %q: %q", check.call, check.want, got)
					}
				}
				if err := s.reachInTheMessageThatNamesThem(`"DEMAND_MENTION_DESIGN" and "STORE_DOCS_RULE"`); err != nil {
					return err
				}
				for _, tag := range []string{"STARTUP_AGENTS", "STARTUP_NESTED_DESIGN", "DEMAND_AGENTS", "DEMAND_DESIGN", "DEMAND_NESTED_AGENTS", "DEMAND_MENTION_DESIGN", "APP_STYLE_RULE", "STORE_STYLE_RULE", "APP_ROOT_GLOB", "STORE_ROOT_GLOB", "STORE_SRC_RULE", "STORE_DOCS_RULE"} {
					if n := strings.Count(wholeRequest(reqs[3]), tag); n != 1 {
						return fmt.Errorf("last request carries %q %d times, want one", tag, n)
					}
				}
				return nil
			})
			sc.Step(`^project labels and dependencies use the actual folder names$`, func() error {
				first := s.requests()[0][0].Content
				if !strings.Contains(first, fmt.Sprintf("depends on %q", filepath.Base(s.cwd))) {
					return fmt.Errorf("missing primary folder dependency: %s", first)
				}
				return nil
			})
			sc.Step(`^every model request retains the original system message and appends to the cached prefix$`, func() error {
				if err := s.sameSystemMessageEveryRequest(); err != nil {
					return err
				}
				if err := s.noRequestCarries("APP_MIRROR_RULE"); err != nil {
					return err
				}
				return s.requestsGrowByAppendOnly()
			})
		},
		Options: &godog.Options{Format: "pretty", Paths: []string{"../../features/multi_root_instructions.feature"}, TestingT: t, Strict: true},
	}
	if suite.Run() != 0 {
		t.Fatal("multi-root instructions feature suite failed")
	}
}
