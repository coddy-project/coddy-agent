package tools_test

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cucumber/godog"

	"github.com/EvilFreelancer/coddy-agent/internal/gitws/gitwstest"
	"github.com/EvilFreelancer/coddy-agent/internal/tools"
)

func TestGitToolFeature(t *testing.T) {
	suite := godog.TestSuite{
		Name:    "git-tool",
		Options: &godog.Options{Format: "progress", Paths: []string{"../../features/git_tool.feature"}, TestingT: t, Strict: true},
		ScenarioInitializer: func(sc *godog.ScenarioContext) {
			registry := tools.NewRegistry()
			env := &tools.Env{}
			var result string
			sc.Step(`^a session repository using (git|go-git)$`, func(backend string) {
				env.CWD = gitwstest.Repository(t)
				gitwstest.Git(t, env.CWD, "config", "user.name", "Test")
				gitwstest.Git(t, env.CWD, "config", "user.email", "test@example.org")
				if backend == "go-git" {
					t.Setenv("PATH", t.TempDir())
				}
			})
			sc.Step(`^the agent calls git_tool with (.*)$`, func(input string) error {
				var err error
				result, err = registry.Execute(t.Context(), "git_tool", input, env)
				return err
			})
			sc.Step(`^the agent writes a file called note.txt$`, func() error {
				return os.WriteFile(filepath.Join(env.CWD, "note.txt"), []byte("hello\n"), 0600)
			})
			sc.Step(`^the Git result contains "([^"]*)"$`, func(want string) error {
				if !strings.Contains(result, want) {
					return fmt.Errorf("expected %q in %q", want, result)
				}
				return nil
			})
			sc.Step(`^the Git result is empty$`, func() error {
				if result != "" {
					return fmt.Errorf("unexpected result %q", result)
				}
				return nil
			})
			sc.Step(`^note.txt is absent from the checkout$`, func() error {
				if _, err := os.Stat(filepath.Join(env.CWD, "note.txt")); !errors.Is(err, os.ErrNotExist) {
					return fmt.Errorf("note.txt not removed: %v", err)
				}
				return nil
			})
		},
	}
	if suite.Run() != 0 {
		t.Fatal("git_tool feature failed")
	}
}
