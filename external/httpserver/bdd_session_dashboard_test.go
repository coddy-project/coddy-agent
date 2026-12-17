//go:build http

package httpserver

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/cucumber/godog"

	"github.com/EvilFreelancer/coddy-agent/internal/bgtask"
)

// TestSessionDashboardFeature drives GET /coddy/dashboard over a real server and
// a throwaway session root: a session waiting on the reader, one whose last turn
// failed, one finished inside the idle window, one finished outside it, and a
// subagent that must never be listed on its own.
func TestSessionDashboardFeature(t *testing.T) {
	var srv *Server
	var root string
	var rows map[string]string
	var branches map[string]string
	var listed []string

	// writeSession stores a session bundle with its metadata. Pinned keeps an
	// empty fixture listed: a conversation nobody wrote in is dropped from the
	// dashboard unless it is pinned or working.
	writeSession := func(rel string, meta map[string]interface{}) error {
		dir := filepath.Join(root, rel)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
		meta["version"] = 1
		meta["id"] = filepath.Base(rel)
		meta["pinned"] = true
		b, err := json.Marshal(meta)
		if err != nil {
			return err
		}
		return os.WriteFile(filepath.Join(dir, "session.json"), b, 0o644)
	}
	ago := func(d time.Duration) string {
		return time.Now().UTC().Add(-d).Format(time.RFC3339)
	}

	suite := godog.TestSuite{
		ScenarioInitializer: func(sc *godog.ScenarioContext) {
			var finishChild, finishCommand func()
			sc.Step(`^a chat with a running subagent and a command started by that subagent$`, func() error {
				_, srv, root = testHTTPServerPersist(t)
				if err := writeSession("sess_parent", map[string]interface{}{"updatedAt": ago(time.Minute)}); err != nil {
					return err
				}
				if err := writeSession(filepath.Join("sess_parent", "subagents", "sess_worker"), map[string]interface{}{"updatedAt": ago(time.Minute), "subagentRun": true}); err != nil {
					return err
				}
				finishChild = launchDashboardTask(t, bgtask.Spec{SessionID: "sess_parent", Kind: bgtask.KindAgent, Agent: &bgtask.AgentInfo{Name: "worker", SessionID: "sess_worker"}})
				finishCommand = launchDashboardTask(t, bgtask.Spec{SessionID: "sess_worker", Kind: bgtask.KindCommand, Command: "held"})
				return nil
			})
			sc.Step(`^the subagent finishes but its command keeps running$`, func() { finishChild() })
			sc.Step(`^the remaining command finishes without requesting a new turn$`, func() { finishCommand() })
			sc.Step(`^sessions in a main checkout and its linked worktree$`, func() error {
				_, srv, root = testHTTPServerPersist(t)
				workspace, err := filepath.EvalSymlinks(t.TempDir())
				if err != nil {
					return err
				}
				main := filepath.Join(workspace, "main")
				linked := filepath.Join(workspace, "linked")
				common := filepath.Join(main, ".git")
				admin := filepath.Join(common, "worktrees", "linked")
				for _, dir := range []string{admin, filepath.Join(common, "objects"), filepath.Join(common, "refs"), filepath.Join(linked, "pkg")} {
					if err := os.MkdirAll(dir, 0o755); err != nil {
						return err
					}
				}
				for path, body := range map[string]string{
					filepath.Join(common, "HEAD"):     "ref: refs/heads/main\n",
					filepath.Join(admin, "HEAD"):      "ref: refs/heads/feature/dashboard\n",
					filepath.Join(admin, "commondir"): "../..\n",
					filepath.Join(admin, "gitdir"):    filepath.Join(linked, ".git") + "\n",
					filepath.Join(linked, ".git"):     "gitdir: " + admin + "\n",
				} {
					if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
						return err
					}
				}
				for id, cwd := range map[string]string{"sess_main": main, "sess_linked": filepath.Join(linked, "pkg")} {
					if err := writeSession(id, map[string]interface{}{"cwd": cwd, "updatedAt": ago(time.Minute)}); err != nil {
						return err
					}
				}
				return nil
			})
			sc.Step(`^a server holding a session waiting for permission$`, func() error {
				_, server, sessionRoot := testHTTPServerPersist(t)
				srv, root = server, sessionRoot
				if err := writeSession("sess_waiting", map[string]interface{}{"updatedAt": ago(time.Minute)}); err != nil {
					return err
				}
				return os.WriteFile(filepath.Join(root, "sess_waiting", "pending_permission.json"), []byte(`{"version":1}`), 0o644)
			})
			sc.Step(`^a session whose last turn failed$`, func() error {
				return writeSession("sess_failed", map[string]interface{}{
					"updatedAt":       ago(5 * time.Minute),
					"activitySeq":     3,
					"readActivitySeq": 0,
					"lastErrorSeq":    3,
				})
			})
			sc.Step(`^a session finished an hour ago$`, func() error {
				return writeSession("sess_recent", map[string]interface{}{"updatedAt": ago(time.Hour)})
			})
			sc.Step(`^a session finished two days ago$`, func() error {
				return writeSession("sess_old", map[string]interface{}{"updatedAt": ago(48 * time.Hour)})
			})
			sc.Step(`^a subagent of the session finished an hour ago$`, func() error {
				return writeSession(filepath.Join("sess_recent", "subagents", "sess_child"), map[string]interface{}{
					"updatedAt":   ago(time.Hour),
					"subagentRun": true,
				})
			})
			sc.Step(`^I open the dashboard$`, func() error {
				rec := httptest.NewRecorder()
				srv.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/coddy/dashboard", nil))
				if rec.Code != http.StatusOK {
					return fmt.Errorf("status %d: %s", rec.Code, rec.Body.String())
				}
				var body struct {
					Sessions []struct {
						ID        string `json:"id"`
						Status    string `json:"status"`
						GitBranch string `json:"gitBranch"`
					} `json:"sessions"`
				}
				if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
					return err
				}
				rows = make(map[string]string, len(body.Sessions))
				branches = make(map[string]string, len(body.Sessions))
				listed = listed[:0]
				for _, row := range body.Sessions {
					rows[row.ID] = row.Status
					branches[row.ID] = row.GitBranch
					listed = append(listed, row.ID)
				}
				return nil
			})
			sc.Step(`^"([^"]*)" shows branch "([^"]*)"$`, func(id, want string) error {
				if got := branches[id]; got != want {
					return fmt.Errorf("%s has gitBranch %q, want %q", id, got, want)
				}
				return nil
			})
			sc.Step(`^"([^"]*)" is shown as "([^"]*)"$`, func(id, status string) error {
				if got := rows[id]; got != status {
					return fmt.Errorf("%s is %q, want %q (listed: %v)", id, got, status, listed)
				}
				return nil
			})
			sc.Step(`^"([^"]*)" is not shown$`, func(id string) error {
				if status, ok := rows[id]; ok {
					return fmt.Errorf("%s is listed as %q", id, status)
				}
				return nil
			})
		},
		Options: &godog.Options{
			Format:   "progress",
			Paths:    []string{"../../features/session_dashboard.feature"},
			TestingT: t,
		},
	}
	if suite.Run() != 0 {
		t.Fatal("feature failed")
	}
}

func launchDashboardTask(t *testing.T, spec bgtask.Spec) func() {
	t.Helper()
	pool := bgtask.Default()
	h := &replayHeldTask{done: make(chan struct{})}
	snap, err := pool.Launch(spec, func(string, io.Writer) (bgtask.Handle, error) { return h, nil })
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { pool.StopSession(spec.SessionID); pool.ReleaseSession(spec.SessionID) })
	return func() {
		t.Helper()
		if err := h.Stop(0); err != nil {
			t.Fatal(err)
		}
		if finished, err := pool.Wait(t.Context(), spec.SessionID, snap.ID, 5*time.Second); err != nil || !finished.Status.Finished() {
			t.Fatalf("settling task: %v, %v", finished.Status, err)
		}
	}
}
