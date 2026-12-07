package fs

// Godog harness for features/fs_home_paths.feature: drives the write and read
// tools against an isolated HOME and workspace and asserts that a leading
// tilde reaches the home directory rather than a literal folder under cwd.

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/cucumber/godog"

	"github.com/EvilFreelancer/coddy-agent/internal/tooling"
)

type homePathsFeatureState struct {
	workspace string
	home      string

	oldHome       string
	oldProfile    string
	oldHomeSet    bool
	oldProfileSet bool
	homeCaptured  bool

	output string
	err    error
}

func (s *homePathsFeatureState) reset() error {
	s.cleanup()
	workspace, err := os.MkdirTemp("", "coddy-bdd-home-workspace-*")
	if err != nil {
		return err
	}
	home, err := os.MkdirTemp("", "coddy-bdd-home-*")
	if err != nil {
		_ = os.RemoveAll(workspace)
		return err
	}
	if real, err := filepath.EvalSymlinks(workspace); err == nil {
		workspace = real
	}
	if real, err := filepath.EvalSymlinks(home); err == nil {
		home = real
	}
	s.workspace = workspace
	s.home = home
	s.output = ""
	s.err = nil

	s.oldHome, s.oldHomeSet = os.LookupEnv("HOME")
	s.oldProfile, s.oldProfileSet = os.LookupEnv("USERPROFILE")
	s.homeCaptured = true
	if err := os.Setenv("HOME", home); err != nil {
		return err
	}
	if err := os.Setenv("USERPROFILE", home); err != nil {
		return err
	}
	return nil
}

func (s *homePathsFeatureState) cleanup() {
	if s.homeCaptured {
		if s.oldHomeSet {
			_ = os.Setenv("HOME", s.oldHome)
		} else {
			_ = os.Unsetenv("HOME")
		}
		if s.oldProfileSet {
			_ = os.Setenv("USERPROFILE", s.oldProfile)
		} else {
			_ = os.Unsetenv("USERPROFILE")
		}
	}
	if s.workspace != "" {
		_ = os.RemoveAll(s.workspace)
	}
	if s.home != "" {
		_ = os.RemoveAll(s.home)
	}
	*s = homePathsFeatureState{}
}

func (s *homePathsFeatureState) env() *tooling.Env {
	return &tooling.Env{CWD: s.workspace}
}

func (s *homePathsFeatureState) workspaceSeparateFromHome() error {
	if s.workspace == "" || s.home == "" || s.workspace == s.home {
		return fmt.Errorf("bad fixture: workspace %q, home %q", s.workspace, s.home)
	}
	return nil
}

func (s *homePathsFeatureState) writeWithTool(path string, doc *godog.DocString) error {
	args, err := jsonArgs(writeArgs{Path: path, Content: doc.Content + "\n"})
	if err != nil {
		return err
	}
	s.output, s.err = executeWrite(context.Background(), args, s.env())
	return nil
}

func (s *homePathsFeatureState) readWithTool(path string) error {
	args, err := jsonArgs(readArgs{Path: path})
	if err != nil {
		return err
	}
	s.output, s.err = executeRead(context.Background(), args, s.env())
	return nil
}

func (s *homePathsFeatureState) homeFileHolds(name string, doc *godog.DocString) error {
	if s.err != nil {
		return fmt.Errorf("the write failed: %w", s.err)
	}
	data, err := os.ReadFile(filepath.Join(s.home, filepath.FromSlash(name)))
	if err != nil {
		return err
	}
	if want := doc.Content + "\n"; string(data) != want {
		return fmt.Errorf("home file holds %q, want %q", data, want)
	}
	return nil
}

func (s *homePathsFeatureState) workspaceHasNoTildeEntry() error {
	_, err := os.Lstat(filepath.Join(s.workspace, "~"))
	if err == nil {
		return errors.New("the workspace holds a literal ~ entry")
	}
	if !os.IsNotExist(err) {
		return err
	}
	return nil
}

func (s *homePathsFeatureState) readOutputIs(doc *godog.DocString) error {
	if s.err != nil {
		return fmt.Errorf("the read failed: %w", s.err)
	}
	if want := doc.Content + "\n"; s.output != want {
		return fmt.Errorf("read output is %q, want %q", s.output, want)
	}
	return nil
}

func initializeHomePathsScenario(sc *godog.ScenarioContext) {
	s := &homePathsFeatureState{}
	sc.Before(func(ctx context.Context, _ *godog.Scenario) (context.Context, error) {
		return ctx, s.reset()
	})
	sc.After(func(ctx context.Context, _ *godog.Scenario, _ error) (context.Context, error) {
		s.cleanup()
		return ctx, nil
	})

	sc.Step(`^a workspace separate from the home directory$`, s.workspaceSeparateFromHome)
	sc.Step(`^I write "([^"]+)" with the filesystem tool:$`, s.writeWithTool)
	sc.Step(`^I read "([^"]+)" with the filesystem tool$`, s.readWithTool)
	sc.Step(`^the home file "([^"]+)" holds the content:$`, s.homeFileHolds)
	sc.Step(`^the workspace has no literal "~" entry$`, s.workspaceHasNoTildeEntry)
	sc.Step(`^the read output is:$`, s.readOutputIs)
}

func TestHomePathsFeature(t *testing.T) {
	suite := godog.TestSuite{
		Name:                "fs-home-paths",
		ScenarioInitializer: initializeHomePathsScenario,
		Options: &godog.Options{
			Format:   "pretty",
			Paths:    []string{"../../../features/fs_home_paths.feature"},
			TestingT: t,
			Strict:   true,
		},
	}
	if suite.Run() != 0 {
		t.Fatal("home paths feature suite failed")
	}
}
