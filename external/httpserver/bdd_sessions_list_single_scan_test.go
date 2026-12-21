//go:build http

package httpserver

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/session"
	"github.com/cucumber/godog"
)

func TestSessionsListSingleScanFeature(t *testing.T) {
	var fs *session.FileStore
	var srv *Server
	var scans int
	var response *httptest.ResponseRecorder
	suite := godog.TestSuite{
		ScenarioInitializer: func(sc *godog.ScenarioContext) {
			sc.Step(`^matching chats in two folders and an unrelated chat$`, func() error {
				_, server, root := testHTTPServerPersist(t)
				srv = server
				return storeFolderChats(root, "/match/one", "/match/two", "/match/two", "/other")
			})
			sc.Step(`^I request one matching chat with folder headings$`, func() error {
				response = httptest.NewRecorder()
				srv.Handler().ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/coddy/sessions?limit=1&sort=title&order=asc&q=match&include_groups=true", nil))
				if response.Code != http.StatusOK {
					return fmt.Errorf("status %d: %s", response.Code, response.Body.String())
				}
				return nil
			})
			sc.Step(`^the first page lists one chat and identifies the other matching folder$`, func() error {
				var body struct {
					Sessions   []struct{ ID string }
					NextCursor string
					GroupHints []sessionGroupHint
				}
				if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
					return err
				}
				if len(body.Sessions) != 1 || body.Sessions[0].ID != "sess_folder0" || body.NextCursor != "1" ||
					len(body.GroupHints) != 1 || body.GroupHints[0].CWD != "/match/two" || body.GroupHints[0].ID != "sess_folder2" {
					return fmt.Errorf("want one row, cursor 1 and folder /match/two, got %s", response.Body.String())
				}
				return nil
			})
			sc.Step(`^a stored conversation and its subagent$`, func() error {
				_, server, root := testHTTPServerPersist(t)
				srv = server
				for _, f := range []struct{ dir, meta string }{
					{"sess_example", `{"version":1,"id":"sess_example","cwd":"/primary","pinned":true,"updatedAt":"2026-10-20T10:00:00Z","workspaceGroup":{"name":"Project suite","folders":[{"name":"extra","path":"/extra"}]}}`},
					{filepath.Join("sess_example", "subagents", "sess_child"), `{"version":1,"id":"sess_child","subagentRun":true,"updatedAt":"2026-10-19T10:00:00Z"}`},
				} {
					dir := filepath.Join(root, f.dir)
					if err := os.MkdirAll(dir, 0755); err != nil {
						return err
					}
					if err := os.WriteFile(filepath.Join(dir, "session.json"), []byte(f.meta), 0644); err != nil {
						return err
					}
				}
				fs = &session.FileStore{Root: root}
				return nil
			})
			sc.Step(`^I list History$`, func() error {
				response = httptest.NewRecorder()
				srv.Handler().ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/coddy/sessions", nil))
				if response.Code != http.StatusOK {
					return fmt.Errorf("status %d: %s", response.Code, response.Body.String())
				}
				scans = 0
				scan := func(o session.ListOptions) ([]session.SessionListEntry, error) {
					scans++
					return fs.ListSnapshotsWith(o)
				}
				_, _, err := listSessionRows(scan, session.ListOptions{Archived: session.ArchiveExclude, IncludeEmpty: true})
				return err
			})
			sc.Step(`^the HTTP response contains "([^"]*)" and global active count 0$`, func(expected string) error {
				var body struct {
					Sessions []struct {
						ID string `json:"id"`
					} `json:"sessions"`
					Active int `json:"active_count"`
				}
				if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
					return err
				}
				var ids []string
				for _, row := range body.Sessions {
					ids = append(ids, row.ID)
				}
				if strings.Join(ids, ",") != expected || body.Active != 0 {
					return fmt.Errorf("IDs %v, active count %d", ids, body.Active)
				}
				return nil
			})
			sc.Step(`^the listing selection uses one filesystem scan$`, func() error {
				if scans != 1 {
					return fmt.Errorf("scans = %d", scans)
				}
				return nil
			})
			sc.Step(`^the history row identifies workspace group "([^"]*)"$`, func(expected string) error {
				var body struct {
					Sessions []map[string]interface{} `json:"sessions"`
				}
				if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
					return err
				}
				if len(body.Sessions) != 1 || body.Sessions[0]["workspaceGroupName"] != expected || body.Sessions[0]["workspaceGroupId"] == nil || body.Sessions[0]["workspaceGroup"] != nil {
					return fmt.Errorf("workspace group fields: %s", response.Body.String())
				}
				return nil
			})
		},
		Options: &godog.Options{Format: "progress", Paths: []string{"../../features/sessions_list_single_scan.feature"}, TestingT: t},
	}
	if suite.Run() != 0 {
		t.Fatal("feature failed")
	}
}

func TestRemainingSessionFolders(t *testing.T) {
	rows := []session.SessionListEntry{
		{CWD: "/pinned", Pinned: true}, {},
		{CWD: "/linked"}, {CWD: "/main"},
		{CWD: "/main", WorkspaceGroupID: "billing"},
	}
	got := sessionGroupHints(t.Context(), rows, map[string]string{"/linked": "/main", "/main": ""}, nil)
	if len(got) != 2 || got[1].CWD != "/main" || got[0].WorkspaceGroupID != "billing" {
		t.Fatalf("unexpected folder headings: %+v", got)
	}
}

func TestSessionFolderWorktreePagination(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git binary not available")
	}
	main := t.TempDir()
	linked := filepath.Join(t.TempDir(), "linked")
	gitInRepo(t, main, "init")
	gitInRepo(t, main, "-c", "user.name=Test", "-c", "user.email=test@example.com", "commit", "--allow-empty", "-m", "initial")
	gitInRepo(t, main, "worktree", "add", "--detach", linked)
	_, srv, root := testHTTPServerPersist(t)
	if err := storeFolderChats(root, t.TempDir(), linked); err != nil {
		t.Fatal(err)
	}
	for _, query := range []string{"", "&include_groups=true", "&cursor=1", "&cursor=1&include_groups=true"} {
		response := httptest.NewRecorder()
		srv.Handler().ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/coddy/sessions?limit=1&sort=title&order=asc"+query, nil))
		var body struct {
			Sessions   []struct{ RepoRoot string }
			GroupHints []sessionGroupHint
		}
		if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
			t.Fatal(err)
		}
		if query == "&include_groups=true" {
			if len(body.GroupHints) != 1 || bddNormPath(body.GroupHints[0].RepoRoot) != bddNormPath(main) {
				t.Fatalf("worktree folder: %s", response.Body.String())
			}
		} else if body.GroupHints != nil {
			t.Fatalf("unexpected inventory for %s", query)
		}
		if strings.Contains(query, "cursor") && (len(body.Sessions) != 1 || bddNormPath(body.Sessions[0].RepoRoot) != bddNormPath(main)) {
			t.Fatalf("worktree row: %s", response.Body.String())
		}
	}
}

func storeFolderChats(root string, paths ...string) error {
	for i, cwd := range paths {
		id := fmt.Sprintf("sess_folder%d", i)
		dir := filepath.Join(root, id)
		if err := os.MkdirAll(dir, 0755); err != nil {
			return err
		}
		meta := fmt.Sprintf(`{"version":1,"id":%q,"cwd":%q,"title":%q}`, id, cwd, id)
		if err := os.WriteFile(filepath.Join(dir, "session.json"), []byte(meta), 0644); err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(dir, "messages.json"), []byte(`{"messages":[{"role":"user","content":"hello"}]}`), 0644); err != nil {
			return err
		}
	}
	return nil
}

func TestHistoryGroupHints(t *testing.T) {
	_, srv, root := testHTTPServerPersist(t)
	if err := storeFolderChats(root, "/one", "/one", "/one", "/one", "/one", "/one"); err != nil {
		t.Fatal(err)
	}
	for i := 1; i <= 5; i++ {
		id := fmt.Sprintf("sess_folder%d", i)
		day, tag := 1, "blue"
		if i == 1 {
			day = 2
		}
		if i == 2 {
			tag = "green"
		}
		meta := fmt.Sprintf(`{"version":1,"id":%q,"title":%q,"cwd":"/one","updatedAt":"2026-01-0%dT00:00:00Z","tags":[%q]}`, id, id, day, tag)
		if err := os.WriteFile(filepath.Join(root, id, "session.json"), []byte(meta), 0644); err != nil {
			t.Fatal(err)
		}
	}
	response := httptest.NewRecorder()
	srv.Handler().ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/coddy/sessions?limit=1&sort=title&order=asc&include_groups=true&group_since=1767312000", nil))
	var body struct {
		GroupHints []struct {
			ID, Title, UpdatedAt string
			Tags                 []string
		}
	}
	if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if len(body.GroupHints) != 3 || body.GroupHints[0].ID != "sess_folder5" || len(body.GroupHints[1].Tags) != 1 || body.GroupHints[1].Tags[0] != "green" || body.GroupHints[2].UpdatedAt != "2026-01-02T00:00:00Z" || body.GroupHints[0].Title != "" {
		t.Fatalf("want only the last matches per group without titles: %s", response.Body.String())
	}
}
