package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/workspace"
	"github.com/cucumber/godog"
)

func TestWorkspaceGroupCLIFeature(t *testing.T) {
	home := t.TempDir()
	t.Setenv("CODDY_HOME", home)
	var project, file string
	suite := godog.TestSuite{ScenarioInitializer: func(sc *godog.ScenarioContext) {
		var group workspace.Group
		sc.Step(`^a project and a JSON workspace group( with only a name)?$`, func(onlyName string) error {
			project = t.TempDir()
			group = workspace.Group{Name: "example"}
			if onlyName == "" {
				group.Folders = []workspace.Folder{{Name: "other", Path: t.TempDir()}}
			}
			file = filepath.Join(t.TempDir(), "group.json")
			data, err := json.Marshal(group)
			if err != nil {
				return err
			}
			return os.WriteFile(file, data, 0600)
		})
		sc.Step(`^I set the workspace group from the JSON file$`, func() error { return runCommand([]string{"workspace", "set", "--cwd", project, "--file", file}) })
		sc.Step(`^the saved workspace group has the additional folder$`, func() error {
			g, err := workspace.Load(home, project)
			if err != nil {
				return err
			}
			if len(g.Folders) != 1 || g.Folders[0].Name != "other" {
				return fmt.Errorf("unexpected group: %+v", g)
			}
			return nil
		})
		sc.Step(`^I show the workspace group$`, func() error {
			var out bytes.Buffer
			if err := runWorkspaceTo([]string{"show", "--cwd", project}, &out); err != nil {
				return err
			}
			var g workspace.Group
			if err := json.Unmarshal(out.Bytes(), &g); err != nil {
				return err
			}
			if g.Name != group.Name || len(g.Folders) != len(group.Folders) || (len(g.Folders) > 0 && g.Folders[0].Name != "other") {
				return fmt.Errorf("unexpected JSON: %s", &out)
			}
			return nil
		})
		sc.Step(`^I forget the workspace group$`, func() error { return runCommand([]string{"workspace", "forget", "--cwd", project}) })
		sc.Step(`^the project has no saved workspace group$`, func() error {
			g, err := workspace.Load(home, project)
			if err != nil {
				return err
			}
			if g.Name != "" || len(g.Folders) != 0 {
				return fmt.Errorf("group still exists: %+v", g)
			}
			return nil
		})
	}, Options: &godog.Options{Format: "pretty", Paths: []string{"../../features/workspace_group_cli.feature"}, TestingT: t}}
	if suite.Run() != 0 {
		t.Fatal("workspace group CLI feature failed")
	}
}
