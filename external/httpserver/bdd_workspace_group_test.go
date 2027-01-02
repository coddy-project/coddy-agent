//go:build http

package httpserver

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"testing"

	"github.com/cucumber/godog"

	"github.com/EvilFreelancer/coddy-agent/internal/session"
	"github.com/EvilFreelancer/coddy-agent/internal/workspace"
)

func (s *wsFeatureState) groupWithFolder(name string) workspace.Group {
	return workspace.Group{Name: "example", Folders: []workspace.Folder{{Name: name, Path: s.folders[name], Access: "workspace", Instructions: "startup", MCPTools: []string{"docs__lookup"}}}}
}

func (s *wsFeatureState) workspaceGroupRequest(method, name, body string) error {
	req, err := http.NewRequest(method, s.ts.URL+"/coddy/workspace/group?path="+url.QueryEscape(s.folders[name]), strings.NewReader(body))
	if err != nil {
		return err
	}
	return s.do(req)
}

func (s *wsFeatureState) checkGroupFolder(payload map[string]interface{}, name string) error {
	if s.status != http.StatusOK {
		return fmt.Errorf("status = %d, want 200 (body: %v)", s.status, s.body)
	}
	folders, ok := payload["folders"].([]interface{})
	if !ok || len(folders) != 1 {
		return fmt.Errorf("expected one folder, got %v", payload)
	}
	folder, ok := folders[0].(map[string]interface{})
	if !ok || payload["name"] != "example" || folder["name"] != name || folder["path"] != bddNormPath(s.folders[name]) || folder["access"] != "workspace" || folder["instructions"] != "startup" || !reflect.DeepEqual(folder["mcpTools"], []interface{}{"docs__lookup"}) {
		return fmt.Errorf("unexpected group: %v", payload)
	}
	return nil
}

func registerWorkspaceGroupSteps(sc *godog.ScenarioContext, s *wsFeatureState) {
	sc.Step(`^I apply a named project with only the primary folder$`, func() error {
		return s.postWorkspace(map[string]any{"group": workspace.Group{Name: "Catalog", Description: "Products"}})
	})
	sc.Step(`^I apply the project with an explicit empty folder list$`, func() error {
		return s.postWorkspace(map[string]any{"group": map[string]any{"name": "Catalog", "description": "Products", "folders": []any{}}})
	})
	sc.Step(`^I clear the project selection$`, func() error {
		return s.postWorkspace(map[string]any{"group": map[string]any{"folders": []any{}}})
	})
	sc.Step(`^I save a message and restart the server$`, func() error {
		if err := s.sessionHasUserMessage(); err != nil {
			return err
		}
		store := &session.FileStore{Root: s.sessRoot}
		if err := store.Save(s.mgr.SessionByID(s.sessionID)); err != nil {
			return err
		}
		s.mgr.ForgetLiveSession(s.sessionID)
		s.ts.Close()
		s.srv.Drain()
		if err := s.startServer(); err != nil {
			return err
		}
		return s.requestContext()
	})
	sc.Step(`^the workspace context identifies the single-folder project$`, func() error {
		group, _ := s.body["group"].(map[string]any)
		folders, _ := group["folders"].([]any)
		if s.status != http.StatusOK || group["id"] != workspace.Identity(s.folders["primary"], "Catalog") || group["name"] != "Catalog" || group["description"] != "Products" || len(folders) != 0 {
			return fmt.Errorf("unexpected project context %d: %v", s.status, s.body)
		}
		return nil
	})
	sc.Step(`^History identifies the single-folder project$`, func() error {
		req, err := http.NewRequest(http.MethodGet, s.ts.URL+"/coddy/sessions", nil)
		if err != nil {
			return err
		}
		if err := s.do(req); err != nil {
			return err
		}
		rows, _ := s.body["sessions"].([]any)
		if s.status != http.StatusOK || len(rows) != 1 {
			return fmt.Errorf("unexpected History %d: %v", s.status, s.body)
		}
		row, _ := rows[0].(map[string]any)
		if row["id"] != s.sessionID || row["workspaceGroupId"] != workspace.Identity(s.folders["primary"], "Catalog") || row["workspaceGroupName"] != "Catalog" {
			return fmt.Errorf("unexpected History row: %v", row)
		}
		return nil
	})
	sc.Step(`^I list saved workspace groups$`, func() error {
		req, err := http.NewRequest(http.MethodGet, s.ts.URL+"/coddy/workspace/groups", nil)
		if err != nil {
			return err
		}
		return s.do(req)
	})
	sc.Step(`^the saved workspace group is named "([^"]*)" and exposes only its id and name$`, func(name string) error {
		groups, ok := s.body["groups"].([]interface{})
		if s.status != http.StatusOK || !ok || len(groups) != 1 {
			return fmt.Errorf("unexpected groups response %d: %v", s.status, s.body)
		}
		group, ok := groups[0].(map[string]interface{})
		id, hasID := group["id"].(string)
		if !ok || len(group) != 2 || group["name"] != name || !hasID || id == "" {
			return fmt.Errorf("unexpected group: %v", groups[0])
		}
		return nil
	})
	sc.Step(`^I (GET|DELETE) the saved workspace group for "([^"]+)"$`, func(method, name string) error {
		return s.workspaceGroupRequest(method, name, "")
	})
	sc.Step(`^the saved workspace group is empty$`, func() error {
		folders, ok := s.body["folders"].([]interface{})
		if s.status != http.StatusOK || !ok || len(folders) != 0 || len(s.body) != 1 {
			return fmt.Errorf("expected 200 and {folders:[]}, got %d: %v", s.status, s.body)
		}
		return nil
	})
	sc.Step(`^I save a workspace group for "([^"]+)" with folder "([^"]+)"$`, func(primary, extra string) error {
		body, err := json.Marshal(s.groupWithFolder(extra))
		if err != nil {
			return err
		}
		return s.workspaceGroupRequest(http.MethodPut, primary, string(body))
	})
	sc.Step(`^the saved workspace group contains folder "([^"]+)"$`, func(name string) error {
		return s.checkGroupFolder(s.body, name)
	})
	sc.Step(`^I choose folder "([^"]+)" for a fresh session$`, func(name string) error {
		s.sessionID = session.NewSessionID()
		if err := s.switchToFolder(name); err != nil {
			return err
		}
		return s.contextPathPointsTo(name)
	})
	sc.Step(`^I request the workspace preview for "([^"]+)"$`, func(name string) error {
		req, err := http.NewRequest(http.MethodGet, s.ts.URL+"/coddy/workspace/context?path="+url.QueryEscape(s.folders[name]), nil)
		if err != nil {
			return err
		}
		return s.do(req)
	})
	sc.Step(`^the workspace context has no group$`, func() error {
		_, found := s.body["group"]
		if s.status != http.StatusOK || found {
			return fmt.Errorf("expected 200 and no group, got %d: %v", s.status, s.body)
		}
		return nil
	})
	sc.Step(`^I apply a session workspace group with folder "([^"]+)"$`, func(name string) error {
		return s.postWorkspace(map[string]interface{}{"group": s.groupWithFolder(name)})
	})
	sc.Step(`^the workspace context has a group with folder "([^"]+)"$`, func(name string) error {
		group, _ := s.body["group"].(map[string]interface{})
		return s.checkGroupFolder(group, name)
	})
	sc.Step(`^I reload the session through its workspace context$`, func() error {
		s.mgr.ForgetLiveSession(s.sessionID)
		return s.requestContext()
	})
}

func TestWorkspaceGroupHTTPFeature(t *testing.T) {
	suite := godog.TestSuite{
		Name:                "workspace-group-http",
		ScenarioInitializer: initializeWorkspaceScenario,
		Options:             &godog.Options{Format: "pretty", Paths: []string{"../../features/workspace_group_http.feature"}, TestingT: t, Strict: true},
	}
	if suite.Run() != 0 {
		t.Fatal("workspace group HTTP feature suite failed")
	}
}

func TestWorkspaceGroupHTTPBadRequests(t *testing.T) {
	s := &wsFeatureState{}
	t.Cleanup(s.close)
	for _, setup := range []func() error{s.reset, s.startServer, func() error { return s.plainFolder("primary") }, func() error { return s.sessionRootedAt("primary") }} {
		if err := setup(); err != nil {
			t.Fatal(err)
		}
	}
	groupURL := "/coddy/workspace/group?path=" + url.QueryEscape(s.folders["primary"])
	sessionURL := "/coddy/sessions/" + s.sessionID + "/workspace"
	for _, tc := range []struct{ name, method, path, body string }{
		{"bad saved path", http.MethodGet, groupURL + "-missing", ""},
		{"malformed save", http.MethodPut, groupURL, `{`},
		{"trailing JSON", http.MethodPut, groupURL, `{} {}`},
		{"session trailing JSON", http.MethodPost, sessionURL, `{"group":{}} {}`},
		{"session trailing garbage", http.MethodPost, sessionURL, `{"group":{}} garbage`},
		{"blank project name on save", http.MethodPut, groupURL + "&expectedRevision=", `{"name":"  ","folders":[]}`},
		{"blank project name on apply", http.MethodPost, sessionURL, `{"group":{"name":"  "}}`},
		{"invalid saved folder", http.MethodPut, groupURL, `{"folders":[{"name":"bad","path":"."}]}`},
		{"invalid session folder", http.MethodPost, sessionURL, `{"group":{"folders":[{"name":"bad","path":"."}]}}`},
		{"null group", http.MethodPost, sessionURL, `{"group":null}`},
		{"mixed path", http.MethodPost, sessionURL, `{"group":{},"path":"."}`},
		{"mixed branch", http.MethodPost, sessionURL, `{"group":{},"branch":"main"}`},
		{"mixed worktree", http.MethodPost, sessionURL, `{"group":{},"worktree":false}`},
		{"mixed create", http.MethodPost, sessionURL, `{"group":{},"create":null}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			s.srv.Handler().ServeHTTP(rec, httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.body)))
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, want 400: %s", rec.Code, rec.Body)
			}
		})
	}
}

func TestWorkspaceGroupHTTPCheckoutConflicts(t *testing.T) {
	s := &wsFeatureState{}
	t.Cleanup(s.close)
	for _, setup := range []func() error{s.reset, s.startServer, func() error { return s.plainFolder("primary") }, func() error { return s.gitRepo("repo", "main") }, func() error { return s.sessionRootedAt("primary") }} {
		if err := setup(); err != nil {
			t.Fatal(err)
		}
	}
	// A repository with no remotes can create a local branch at HEAD.
	// A configured but unreachable origin must still fail closed.
	if err := bddGit(s.folders["repo"], "remote", "set-url", "origin", t.TempDir()); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		branch string
		status int
	}{
		{"missing", http.StatusConflict},
		{"main", http.StatusConflict},
		{"invalid branch", http.StatusBadRequest},
	} {
		t.Run(tc.branch, func(t *testing.T) {
			group := workspace.Group{Folders: []workspace.Folder{{Name: "repo", Path: s.folders["repo"], Branch: tc.branch, Access: "workspace"}}}
			if err := s.postWorkspace(map[string]interface{}{"group": group}); err != nil {
				t.Fatal(err)
			}
			if err := s.requestFailsWithStatus(tc.status); err != nil {
				t.Fatal(err)
			}
		})
	}
	group := workspace.Group{Folders: []workspace.Folder{{Name: "repo", Path: s.folders["repo"], Access: "workspace"}}}
	if err := s.postWorkspace(map[string]interface{}{"group": group}); err != nil {
		t.Fatal(err)
	}
	if s.status != http.StatusOK || s.body["group"] == nil {
		t.Fatalf("apply group: %d: %v", s.status, s.body)
	}
	if err := s.postWorkspace(map[string]interface{}{"group": workspace.Group{}}); err != nil {
		t.Fatal(err)
	}
	if s.status != http.StatusOK || s.body["group"] != nil {
		t.Fatalf("clear group: %d: %v", s.status, s.body)
	}
}

func TestWorkspaceGroupHTTPLockedSession(t *testing.T) {
	s := &wsFeatureState{}
	t.Cleanup(s.close)
	for _, setup := range []func() error{s.reset, s.startServer, func() error { return s.plainFolder("primary") }, func() error { return s.sessionRootedAt("primary") }} {
		if err := setup(); err != nil {
			t.Fatal(err)
		}
	}
	check := func() {
		t.Helper()
		if err := s.postWorkspace(map[string]interface{}{"group": workspace.Group{}}); err != nil {
			t.Fatal(err)
		}
		if err := s.requestFailsWithStatus(http.StatusConflict); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.promptTurnInFlight(); err != nil {
		t.Fatal(err)
	}
	check()
	if err := s.theTurnCompletes(); err != nil {
		t.Fatal(err)
	}
	if err := s.sessionHasUserMessage(); err != nil {
		t.Fatal(err)
	}
	check()
}
