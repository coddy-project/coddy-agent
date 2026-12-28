package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/cucumber/godog"

	"github.com/EvilFreelancer/coddy-agent/internal/llm"
	"github.com/EvilFreelancer/coddy-agent/internal/session"
	"github.com/EvilFreelancer/coddy-agent/internal/skills"
	"github.com/EvilFreelancer/coddy-agent/internal/tooling"
	"github.com/EvilFreelancer/coddy-agent/internal/tools"
)

func writeSubagentTestSkill(t *testing.T, cwd, name, extra string) {
	t.Helper()
	dir := filepath.Join(cwd, ".coddy", "skills", name)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	contents := fmt.Sprintf("---\nname: alias-%s\ndescription: DESC_%s\n%s---\nBODY_%s\n", name, name, extra, name)
	if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte(contents), 0o644); err != nil {
		t.Fatal(err)
	}
}

func subagentSkillNames(st *session.State) []string {
	names := make([]string, 0, len(st.GetSkills()))
	for _, sk := range st.GetSkills() {
		names = append(names, skills.CanonicalCommandName(sk))
	}
	return names
}

func TestSubagentSkillsFeature(t *testing.T) {
	var rig *subagentRig
	var child *session.State
	var baselineTools []string
	spawn := func(list []string) error {
		args := map[string]any{"agent": "frontend", "prompt": "Check the implementation."}
		if list != nil {
			args["skills"] = list
		}
		data, err := json.Marshal(args)
		if err != nil {
			return err
		}
		parent := rig.parentAgent()
		result, err := tools.SpawnAgentTool().Execute(context.Background(), string(data), &tooling.Env{SpawnAgent: parent.spawnSubagent})
		if err != nil {
			return err
		}
		env := parseSubagentEnvelope(t, result)
		if env.Status != "succeeded" {
			return fmt.Errorf("spawn result = %s", result)
		}
		children := rig.childStates()
		child = children[len(children)-1]
		return nil
	}
	suite := godog.TestSuite{
		ScenarioInitializer: func(sc *godog.ScenarioContext) {
			sc.Given(`^a frontend subagent with only the UI review skill by default$`, func() {
				rig = newSubagentRig(t, nil)
				rig.approvedDefinition("frontend", "allowskills: [ui-review]\n")
				writeSubagentTestSkill(t, rig.cwd, "ui-review", "")
				writeSubagentTestSkill(t, rig.cwd, "api-contract", "")
				rig.setChildProvider(func(*session.State) llm.Provider { return scripted(answerStep("REPORT: done")) })
			})
			sc.When(`^the parent delegates to frontend without selecting skills$`, func() error { return spawn(nil) })
			sc.When(`^the parent delegates to frontend with the "([^"]+)" skill$`, func(name string) error { return spawn([]string{name}) })
			sc.Then(`^the child sees only the "([^"]+)" skill$`, func(want string) error {
				provider := rig.childProviderOf(child)
				prompt, ok := provider.firstSystemPrompt()
				if !ok || !strings.Contains(prompt, "DESC_"+want) {
					return fmt.Errorf("first provider request is missing the %q description", want)
				}
				for _, name := range []string{"ui-review", "api-contract"} {
					if strings.Contains(prompt, "BODY_"+name) || name != want && strings.Contains(prompt, "DESC_"+name) {
						return fmt.Errorf("first provider request exposes an unsolicited body or hidden description for %q", name)
					}
				}
				if got := subagentSkillNames(child); !slices.Equal(got, []string{want}) {
					return fmt.Errorf("child skill catalog = %v, want only %q", got, want)
				}
				if !provider.everOffered(loadSkillToolName) {
					return fmt.Errorf("%s is not offered", loadSkillToolName)
				}
				if baselineTools == nil {
					baselineTools = child.Subagent().Tools
				} else if !slices.Equal(baselineTools, child.Subagent().Tools) {
					return fmt.Errorf("the override changed the tool set")
				}
				return nil
			})
		},
		Options: &godog.Options{Format: "progress", Paths: []string{"../../features/subagent_skills.feature"}, TestingT: t},
	}
	if suite.Run() != 0 {
		t.Fatal("subagent skills feature failed")
	}
}
