package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/tooling"
	"github.com/cucumber/godog"
)

func TestWorkspaceProjectSpawnFeature(t *testing.T) {
	var project string
	suite := godog.TestSuite{ScenarioInitializer: func(sc *godog.ScenarioContext) {
		sc.Step(`^a spawn runtime that records the selected project$`, func() { project = "" })
		sc.Step(`^the parent delegates to project "([^"]*)"$`, func(name string) error {
			args, _ := json.Marshal(map[string]string{"agent": "general", "prompt": "inspect", "project": name})
			_, err := SpawnAgentTool().Execute(context.Background(), string(args), &tooling.Env{SpawnAgent: func(_ context.Context, req tooling.SpawnRequest) (string, error) {
				raw, err := json.Marshal(req)
				if err != nil {
					return "", err
				}
				var fields map[string]interface{}
				if err := json.Unmarshal(raw, &fields); err != nil {
					return "", err
				}
				project, _ = fields["Project"].(string)
				return "", nil
			}})
			return err
		})
		sc.Step(`^the runtime receives project "([^"]*)"$`, func(want string) error {
			if project != want {
				return fmt.Errorf("project = %q, want %q", project, want)
			}
			return nil
		})
	}, Options: &godog.Options{Format: "progress", Tags: "@tool", Paths: []string{"../../features/workspace_project_spawn.feature"}, TestingT: t}}
	if suite.Run() != 0 {
		t.Fatal("feature failed")
	}
}
