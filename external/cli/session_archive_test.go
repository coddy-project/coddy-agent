//go:build cli

package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/cucumber/godog"

	"github.com/EvilFreelancer/coddy-agent/external/cli/tui"
	"github.com/EvilFreelancer/coddy-agent/internal/acp"
	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/session"
	"github.com/EvilFreelancer/coddy-agent/internal/sessioncmd"
	"github.com/EvilFreelancer/coddy-agent/internal/workspace"
)

func TestCLIArchiveCommandsIntercepted(t *testing.T) {
	for _, text := range []string{"/import", "/import team.zip", "/import -p Orbit team.zip", "/export team.zip", "/export zip"} {
		t.Run(text, func(t *testing.T) {
			a := &App{theme: newTheme("dark"), chat: &tui.Container{}}
			if !a.dispatchSlash(text) {
				t.Fatal("archive command would fall through to the model")
			}
		})
	}
}

func TestCLIArchivePreservesTranscriptExport(t *testing.T) {
	a := &App{theme: newTheme("dark"), chat: &tui.Container{}}
	for _, text := range []string{"/export", "/export md", "/export json team.zip", "/export report.html", "/export --no-tools"} {
		if a.dispatchSlash(text) {
			t.Errorf("%q intercepted as ZIP export", text)
		}
	}
}

func TestCLISessionArchiveFeature(t *testing.T) {
	s := &cliGoalState{cliTUIState: &cliTUIState{}}
	var active, restored string
	suite := godog.TestSuite{Name: "cli-session-archive", ScenarioInitializer: func(sc *godog.ScenarioContext) {
		sc.Before(func(ctx context.Context, _ *godog.Scenario) (context.Context, error) { s.reset(); return ctx, nil })
		sc.After(func(ctx context.Context, _ *godog.Scenario, _ error) (context.Context, error) {
			s.shutdown()
			return ctx, nil
		})
		sc.Step(`^a console ready to exchange archives$`, func() error {
			if err := s.buildApp(); err != nil {
				return err
			}
			if err := os.Mkdir(filepath.Join(s.cwd, "restored"), 0700); err != nil {
				return err
			}
			return s.theConsoleAppStarts()
		})
		sc.Step(`^I enter "([^"]*)"$`, s.operatorSubmitsCommand)
		sc.Step(`^the agent finishes its turn$`, s.agentFinishesTurn)
		sc.Step(`^the console displays "([^"]*)"$`, func(text string) error { return s.waitScreen(text, 3*time.Second) })
		sc.Step(`^I remember the active chat$`, func() error {
			return s.onLoop(time.Second, func() { active = s.app.sessionID })
		})
		sc.Step(`^the console reports the new chat without switching to it$`, func() error {
			if err := s.waitScreen("Restored session", 3*time.Second); err != nil {
				return err
			}
			cwd := filepath.Join(s.cwd, "restored")
			res, err := s.app.mgr.HandleSessionList(context.Background(), acp.SessionListParams{CWD: &cwd})
			if err != nil {
				return err
			}
			if len(res.Sessions) != 1 {
				return fmt.Errorf("want one restored chat, got %d", len(res.Sessions))
			}
			restored = res.Sessions[0].SessionID
			if !strings.Contains(s.screenText(), "Restored session "+restored) {
				return fmt.Errorf("console did not report restored ID %s", restored)
			}
			var current string
			if err := s.onLoop(time.Second, func() { current = s.app.sessionID }); err != nil {
				return err
			}
			s.mu.Lock()
			promptCount := len(s.prompts)
			s.mu.Unlock()
			if promptCount != 1 {
				return fmt.Errorf("archive commands issued provider prompts: got %d turns, want 1", promptCount)
			}
			if current != active || current == restored {
				return fmt.Errorf("restore changed the active chat from %q to %q", active, current)
			}
			return nil
		})
		sc.Step(`^I resume the restored chat by ID$`, func() error {
			if err := s.operatorSubmitsCommand("/resume " + restored); err != nil {
				return err
			}
			deadline := time.Now().Add(3 * time.Second)
			for time.Now().Before(deadline) {
				var ready bool
				if err := s.onLoop(time.Second, func() { ready = s.app.sessionID == restored && !s.app.switching }); err != nil {
					return err
				}
				if ready {
					return nil
				}
				time.Sleep(10 * time.Millisecond)
			}
			return fmt.Errorf("console did not resume %s", restored)
		})

	}, Options: &godog.Options{Format: "pretty", Paths: []string{"../../features/cli_session_archive.feature"}, TestingT: t, Strict: true}}
	if suite.Run() != 0 {
		t.Fatal("cli session archive feature suite failed")
	}
}

func TestCLIArchiveArguments(t *testing.T) {
	for _, tc := range []struct{ input, path, project string }{
		{`"team file.zip" --project Orbit`, `team file.zip`, `Orbit`},
		{`-p 'Имя проекта' "team file.zip"`, `team file.zip`, `Имя проекта`},
		{`--project="C:\My Work\" "C:\My Work\team.zip"`, `C:\My Work\team.zip`, `C:\My Work\`},
		{`--project="A ""quoted"" folder" team.zip`, `team.zip`, `A "quoted" folder`},
	} {
		words, incomplete := archiveWords(tc.input)
		if incomplete {
			t.Fatalf("unterminated %s", tc.input)
		}
		args := make([]string, len(words))
		for i, w := range words {
			args[i] = w.text
		}
		path, project, err := sessioncmd.ParseImport(args)
		if err != nil || path != tc.path || project != tc.project {
			t.Errorf("%q: got %q %q %v", tc.input, path, project, err)
		}
	}
}

func TestCLIArchiveCompletion(t *testing.T) {
	cwd := t.TempDir()
	if err := os.WriteFile(filepath.Join(cwd, "team file.zip"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(cwd, "Folder name"), 0700); err != nil {
		t.Fatal(err)
	}
	projects := []workspace.GroupIdentity{{Name: "Имя проекта"}}
	for _, tc := range []struct {
		before, after, value, output string
		dirs                         bool
	}{
		{`/import te`, "", "team file.zip", `/import "team file.zip" `, true},
		{`/import --project="Имя`, `" team.zip`, "Имя проекта", `/import --project="Имя проекта" team.zip`, true},
		{`/import team.zip -p Fol`, "", "Folder name" + string(filepath.Separator), `/import team.zip -p "Folder name` + string(filepath.Separator) + `"`, true},
		{`/import team.zip -p Fol`, "", "", "", false},
		{`/export zip te`, "", "team file.zip", `/export zip "team file.zip" `, true},
	} {
		c, ok := archiveCompletionAt(tc.before)
		if !ok {
			t.Fatalf("no archive completion context for %q", tc.before)
		}
		items := archiveCompletionItems(c, cwd, projects, tc.dirs)
		if tc.value == "" {
			if len(items) != 0 {
				t.Errorf("unexpected suggestions for %q: %#v", tc.before, items)
			}
			continue
		}
		found := false
		for _, item := range items {
			if item.Value != tc.value {
				continue
			}
			found = true
			out, _ := applyArchiveCompletion(c, tc.before, tc.after, item)
			if out != tc.output {
				t.Errorf("completion of %q produced %q, want %q", tc.before, out, tc.output)
			}
		}
		if !found {
			t.Errorf("completion of %q omitted %q: %#v", tc.before, tc.value, items)
		}
	}
}

func TestCLIPinnedSessionKeepsSavedBindings(t *testing.T) {
	home, saved, launch, extra := t.TempDir(), t.TempDir(), t.TempDir(), t.TempDir()
	log := slog.New(slog.DiscardHandler)
	store := &session.FileStore{Root: filepath.Join(home, "sessions")}
	mkcfg := func(cwd string) *config.Config { return &config.Config{Paths: config.Paths{Home: home, CWD: cwd}} }
	ctx := t.Context()
	for _, explicit := range []bool{false, true} {
		writer := session.NewManager(mkcfg(saved), nil, nil, log, saved, store)
		res, err := writer.HandleSessionNew(ctx, acp.SessionNewParams{CWD: saved, AdditionalDirectories: []string{extra}})
		if err != nil {
			t.Fatal(err)
		}
		writer.ForgetLiveSession(res.SessionID)
		cfg := mkcfg(launch)
		reader := session.NewManager(cfg, nil, nil, log, launch, store)
		a := newApp(cfg, reader, log, &bddTerminal{cols: 80, rows: 24}, "dark", true)
		t.Cleanup(a.Close)
		if err := a.start(ctx, res.SessionID, false, explicit); err != nil {
			t.Fatal(err)
		}
		st := reader.SessionByID(res.SessionID)
		want := saved
		if explicit {
			want = launch
		}
		if st.GetCWD() != want || !slices.Equal(st.AdditionalDirectoriesForPersist(), []string{extra}) {
			t.Fatalf("explicit=%t: got cwd %q roots %v; want %q and [%s]", explicit, st.GetCWD(), st.AdditionalDirectoriesForPersist(), want, extra)
		}
	}
}

type cancelArchiveExport struct {
	archiveBackend
	written chan struct{}
}

func (b cancelArchiveExport) ExportSessionArchive(ctx context.Context, _ string, out io.Writer) (session.ArchiveInfo, error) {
	if _, err := io.WriteString(out, "partial ZIP"); err != nil {
		return session.ArchiveInfo{}, err
	}
	close(b.written)
	<-ctx.Done()
	return session.ArchiveInfo{}, ctx.Err()
}

func TestCLIArchiveCancelDoesNotPublishPartialExport(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	written, done := make(chan struct{}), make(chan error, 1)
	path := filepath.Join(t.TempDir(), "team.zip")
	go func() {
		_, err := runArchive(ctx, cancelArchiveExport{written: written}, "export", "sess_test", path, "")
		done <- err
	}()
	select {
	case <-written:
	case <-time.After(time.Second):
		t.Fatal("writer did not start")
	}
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("got %v, want cancellation", err)
		}
	case <-time.After(time.Second):
		t.Fatal("writer did not stop")
	}
	entries, err := os.ReadDir(filepath.Dir(path))
	if err != nil || len(entries) != 0 {
		t.Fatalf("canceled export left files: %v, %v", entries, err)
	}
}

func TestCLIArchiveRemoteUsesClientFolder(t *testing.T) {
	a := &App{remoteURL: "https://example.test", headerCWD: "/remote/session/path"}
	want, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	got, err := a.archiveClientFolder()
	if err != nil || got != want {
		t.Fatalf("got %q (%v), want client cwd %q", got, err, want)
	}
}

func TestCLIDirectResumeUnknownKeepsCurrentChat(t *testing.T) {
	a := startReasoningApp(t, nil, nil)
	id := a.sessionID
	a.appendStatus(roleDim, "current transcript marker")
	if !a.dispatchSlash("/resume sess_missing") {
		t.Fatal("resume fell through")
	}
	a.workers.Wait()
	for a.pendingResume != nil {
		select {
		case msg := <-a.updatesCh:
			a.applyLoopMessage(msg)
		default:
			t.Fatal("missing resume result")
		}
	}
	rendered := tui.StripTerminalSequences(strings.Join(a.chat.Render(100), "\n"))
	if a.sessionID != id || a.switching || !strings.Contains(rendered, "current transcript marker") || !strings.Contains(rendered, "resume:") {
		t.Fatalf("resume failure altered the active chat: id=%q switching=%t transcript=%s", a.sessionID, a.switching, rendered)
	}
}

type archiveProjectBackend struct {
	backend
	calls   chan struct{}
	release chan struct{}
}

func (b archiveProjectBackend) WorkspaceGroups(ctx context.Context) ([]workspace.GroupIdentity, error) {
	b.calls <- struct{}{}
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-b.release:
		return []workspace.GroupIdentity{{Name: "Remote Orbit"}}, nil
	}
}

func TestCLIArchiveRemoteProjectCompletion(t *testing.T) {
	cwd, home, other := t.TempDir(), t.TempDir(), t.TempDir()
	t.Chdir(cwd)
	if err := os.Mkdir(filepath.Join(cwd, "Local folder"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := workspace.Save(home, cwd, workspace.Group{Name: "Local project", Folders: []workspace.Folder{{Name: "extra", Path: other}}}); err != nil {
		t.Fatal(err)
	}
	b := archiveProjectBackend{calls: make(chan struct{}, 8), release: make(chan struct{})}
	cfg := &config.Config{Paths: config.Paths{Home: home, CWD: cwd}}
	a := newApp(cfg, b, slog.New(slog.DiscardHandler), &bddTerminal{cols: 80, rows: 24}, "dark", true)
	t.Cleanup(a.Close)
	a.remoteURL = "https://example.test"
	p := a.newCompletion()
	suggest := func(text string) []tui.AutocompleteItem { return p.Suggestions([]string{text}, 0, len(text), false) }
	if items := suggest("/import team.zip -p"); len(items) != 1 || items[0].Value != "-p" {
		t.Fatalf("missing short option suggestion: %v", items)
	}
	if items := suggest("/import team.zip -p "); len(items) != 0 {
		t.Fatalf("remote completion exposed local data: %v", items)
	}
	select {
	case <-b.calls:
	case <-time.After(time.Second):
		t.Fatal("remote project completion never requested saved names")
	}
	for _, text := range []string{"/import team.zip -p R", "/import team.zip -p Re", `/import --project="Rem`} {
		_ = suggest(text)
	}
	close(b.release)
	select {
	case msg := <-a.updatesCh:
		a.applyLoopMessage(msg)
	case <-time.After(time.Second):
		t.Fatal("completion did not post the result")
	}
	for _, text := range []string{"/import team.zip -p ", "/import team.zip --project ", `/import --project="Rem`} {
		if items := suggest(text); len(items) != 1 || items[0].Value != "Remote Orbit" {
			t.Fatalf("%q: want only the remote project, got %v", text, items)
		}
	}
	select {
	case <-b.calls:
		t.Fatal("additional typing repeated the project lookup")
	default:
	}
}
