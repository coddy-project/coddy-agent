package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cucumber/godog"

	"github.com/EvilFreelancer/coddy-agent/internal/session"
)

func initializeSessionArchiveCLI(t *testing.T, sc *godog.ScenarioContext) {
	s := &sessionsExportFeatureState{}
	sc.Before(func(ctx context.Context, _ *godog.Scenario) (context.Context, error) { return ctx, s.reset() })
	t.Cleanup(s.close)
	sc.Step(`^a sessions root holding the session "([^"]*)" with (\d+) completed exchanges$`, s.storedSession)
	sc.Step(`^the shell runs in an empty output directory$`, s.emptyOutputDir)
	sc.Step(`^I run coddy sessions export "([^"]*)"$`, s.runExport)
	sc.Step(`^the archive command succeeds$`, func() error {
		if s.runErr != nil {
			return fmt.Errorf("command failed: %w", s.runErr)
		}
		return nil
	})
	sc.Step(`^the file "([^"]*)" exists in the output directory$`, s.fileExistsInOutput)
	var destination string
	sc.Step(`^I import the archive into "([^"]*)" before the path$`, func(project string) error {
		t.Setenv("CODDY_HOME", filepath.Join(s.root, "import-home"))
		t.Chdir(s.cwd)
		destination = filepath.Join(s.cwd, project)
		if err := os.MkdirAll(destination, 0700); err != nil {
			return err
		}
		s.stdout.Reset()
		return sessionsImport(&s.stdout, []string{"--project", project, "team.zip", "--sessions-dir", filepath.Join(s.root, "import sessions")})
	})
	sc.Step(`^the imported session reports its project and continuation without starting a turn$`, func() error {
		for _, want := range []string{"Project: ./Team folder", "Continue: coddy cli --session-id sess_", "--sessions-dir", "Entries: 2"} {
			if !strings.Contains(s.stdout.String(), want) {
				return fmt.Errorf("missing %q in %q", want, s.stdout.String())
			}
		}
		entries, err := os.ReadDir(filepath.Join(s.root, "import sessions"))
		if err != nil {
			return err
		}
		if len(entries) != 1 {
			return fmt.Errorf("expected one session, got %d", len(entries))
		}
		store := session.FileStore{Root: filepath.Join(s.root, "import sessions")}
		snap, err := store.ReadSnapshot(entries[0].Name())
		if err != nil {
			return err
		}
		src, err := os.Stat(destination)
		if err != nil {
			return err
		}
		actual, err := os.Stat(snap.Meta.CWD)
		if err != nil {
			return err
		}
		if !os.SameFile(src, actual) || len(snap.Messages) != 2 || !strings.Contains(s.stdout.String(), "--session-id "+snap.Meta.ID) {
			return fmt.Errorf("incorrect destination, history or resume ID")
		}
		return nil
	})
}

func TestSessionArchiveCLIFeature(t *testing.T) {
	suite := godog.TestSuite{Name: "session_archive_cli", ScenarioInitializer: func(sc *godog.ScenarioContext) { initializeSessionArchiveCLI(t, sc) }, Options: &godog.Options{Format: "pretty", Paths: []string{"../../features/session_archive_cli.feature"}, TestingT: t, Strict: true}}
	if suite.Run() != 0 {
		t.Fatal("session_archive_cli feature failed")
	}
}
