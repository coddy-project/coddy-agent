package workspace

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cucumber/godog"
)

func TestWorkspaceGroupFeature(t *testing.T) {
	var home, primary, other string
	var saved, resolved Group
	suite := godog.TestSuite{Name: "workspace_group", Options: &godog.Options{Format: "progress", Paths: []string{"../../features/workspace_group.feature"}, TestingT: t}, ScenarioInitializer: func(sc *godog.ScenarioContext) {
		var initial Group
		sc.Step(`^a saved project with just the primary folder$`, func() error {
			home, primary, other = t.TempDir(), t.TempDir(), t.TempDir()
			var err error
			initial, err = SaveGuarded(home, primary, Group{Name: "Catalog", Description: "Products"}, "", false)
			return err
		})
		sc.Step(`^I add and then remove a second folder$`, func() error {
			g := initial
			g.Folders = []Folder{{Name: "docs", Path: other}}
			g, err := SaveGuarded(home, primary, g, g.Revision, false)
			if err != nil {
				return err
			}
			if g.ID != initial.ID || len(g.Folders) != 1 {
				return fmt.Errorf("unexpected expanded project: %+v", g)
			}
			g.Folders = nil
			_, err = SaveGuarded(home, primary, g, g.Revision, false)
			return err
		})
		sc.Step(`^the primary folder alone keeps the project identity and description$`, func() error {
			if initial.ID == "" || resolved.ID != initial.ID || resolved.Name != initial.Name || resolved.Description != initial.Description || len(resolved.Folders) != 0 {
				return fmt.Errorf("unexpected resolved project: %+v", resolved)
			}
			return nil
		})
		sc.Step(`^a primary project and another git repository$`, func() error {
			root := t.TempDir()
			home = filepath.Join(root, "home")
			primary = filepath.Join(root, "primary")
			other = filepath.Join(root, "other")
			for _, dir := range []string{primary, other} {
				if err := os.MkdirAll(dir, 0700); err != nil {
					return err
				}
				for _, args := range [][]string{{"init", "-b", "trunk"}, {"config", "user.email", "test@example.com"}, {"config", "user.name", "Test"}, {"commit", "--allow-empty", "-m", "initial"}, {"branch", "feature"}, {"remote", "add", "origin", dir}} {
					c := exec.Command("git", args...)
					c.Dir = dir
					if out, err := c.CombinedOutput(); err != nil {
						return fmt.Errorf("git: %s: %w", out, err)
					}
				}
			}
			return nil
		})
		sc.Step(`^I save a group containing a branch of the other repository$`, func() error {
			return Save(home, primary, Group{Name: "projects", Folders: []Folder{{Name: "other", Path: other, Branch: "feature", Access: "workspace"}}})
		})
		sc.Step(`^I load and resolve the group$`, func() error {
			var err error
			saved, err = Load(home, primary)
			if err != nil {
				return err
			}
			resolved, err = Resolve(primary, saved)
			return err
		})
		sc.Step(`^the folder uses its branch worktree and the saved folder keeps its original path$`, func() error {
			source, err := filepath.EvalSymlinks(other)
			if err != nil {
				return err
			}
			if saved.Folders[0].Path != source || resolved.Folders[0].Path == source {
				return fmt.Errorf("source %q saved %q resolved %q", source, saved.Folders[0].Path, resolved.Folders[0].Path)
			}
			c := exec.Command("git", "branch", "--show-current")
			c.Dir = resolved.Folders[0].Path
			out, err := c.Output()
			if err != nil {
				return err
			}
			if strings.TrimSpace(string(out)) != "feature" {
				return fmt.Errorf("branch %q", out)
			}
			return nil
		})
	}}
	if suite.Run() != 0 {
		t.Fatal("workspace group feature failed")
	}
}
