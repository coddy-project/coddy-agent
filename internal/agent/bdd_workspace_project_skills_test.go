package agent

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/llm"
	"github.com/EvilFreelancer/coddy-agent/internal/workspace"
	"github.com/cucumber/godog"
)

func TestWorkspaceProjectSkillsFeature(t *testing.T) {
	suite := godog.TestSuite{Name: "workspace-project-skills", ScenarioInitializer: func(sc *godog.ScenarioContext) {
		h := newSettingsHarness(t, "fake/a")
		st := h.mgr.SessionByID(h.sessionID)
		var api, web string
		sc.Step(`^two workspace projects with different check skills$`, func() error {
			api, web = t.TempDir(), t.TempDir()
			g := workspace.Group{Folders: []workspace.Folder{{Name: "api", Path: api, Access: "workspace"}, {Name: "web", Path: web, Access: "workspace"}}}
			for _, f := range g.Folders {
				if err := writeRuleDoc(filepath.Join(f.Path, ".coddy/skills/check/SKILL.md"), []string{"description: Test the build", "model: fake/b"}, "BODY_"+f.Name); err != nil {
					return err
				}
			}
			return h.mgr.ApplyWorkspaceGroup(t.Context(), st, g)
		})
		sc.Step(`^the model loads the check skill from api$`, func() {
			h.provider("a").steps = []scriptStep{toolStep(llm.ToolCall{ID: "chosen", Name: "load_skill", InputJSON: fmt.Sprintf(`{"project":%q,"name":"check"}`, filepath.Base(api))}), answerStep("done")}
			h.prompt(t, "Check api")
		})
		sc.Step(`^the model receives only the api skill and the project catalog identifies its owner$`, func() error {
			got, ok := toolResultOf(st.GetMessages(), "chosen")
			if !ok || !strings.Contains(got, "BODY_api") || strings.Contains(got, "BODY_web") {
				return fmt.Errorf("wrong skill %q", got)
			}
			a := NewAgent(h.mgr.Cfg(), st, &refusingSender{}, nil)
			catalog := a.standingParts().Docs
			for _, name := range []string{filepath.Base(api), filepath.Base(web)} {
				if !strings.Contains(catalog, `project="`+name+`" skill="check"`) {
					return fmt.Errorf("missing skill owner %s in %q", name, catalog)
				}
			}
			return nil
		})
	}, Options: &godog.Options{Format: "progress", Paths: []string{"../../features/workspace_project_skills.feature"}, TestingT: t}}
	if suite.Run() != 0 {
		t.Fatal("workspace project skill scenario failed")
	}
}

func TestWorkspaceProjectSkillRefusesOtherSources(t *testing.T) {
	h := newSettingsHarness(t, "fake/a")
	st := h.mgr.SessionByID(h.sessionID)
	api, docs := t.TempDir(), t.TempDir()
	if err := writeRuleDoc(filepath.Join(docs, ".coddy/skills/leak.md"), nil, "FORBIDDEN"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(docs, ".coddy"), filepath.Join(api, ".coddy")); err != nil {
		t.Skip(err)
	}
	if err := h.mgr.ApplyWorkspaceGroup(t.Context(), st, workspace.Group{Folders: []workspace.Folder{{Name: "api", Path: api, Access: "workspace"}, {Name: "docs", Path: docs}}}); err != nil {
		t.Fatal(err)
	}
	for _, project := range []string{"api", "docs", "../docs"} {
		h.provider("a").steps = append(h.provider("a").steps, toolStep(llm.ToolCall{ID: project, Name: "load_skill", InputJSON: fmt.Sprintf(`{"project":%q,"name":"leak"}`, project)}))
	}
	h.provider("a").steps = append(h.provider("a").steps, answerStep("done"))
	h.prompt(t, "check")
	for _, name := range []string{"api", "docs", "../docs"} {
		if got, ok := toolResultOf(st.GetMessages(), name); !ok || strings.Contains(got, "FORBIDDEN") || !strings.Contains(got, "project") {
			t.Errorf("%s: %q", name, got)
		}
	}
}
