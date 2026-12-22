//go:build http

package httpserver

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/workspace"
)

func TestWorkspaceGroupProjectID(t *testing.T) {
	s := &wsFeatureState{}
	t.Cleanup(s.close)
	for _, setup := range []func() error{s.reset, s.startServer, func() error { return s.gitRepo("repo", "main") }, func() error { return s.plainFolder("empty") }} {
		if err := setup(); err != nil {
			t.Fatal(err)
		}
	}
	repo := s.folders["repo"]
	worktree := filepath.Join(s.root, "linked")
	if err := bddGit(repo, "worktree", "add", "-b", "test-branch", worktree); err != nil {
		t.Fatal(err)
	}
	if err := workspace.Save(s.cfg.Paths.Home, repo, workspace.Group{Name: "project"}); err != nil {
		t.Fatal(err)
	}
	id := workspace.Identity(repo, "project")
	primaryNested := filepath.Join(repo, "nested")
	linkedNested := filepath.Join(worktree, "nested")
	for _, dir := range []string{primaryNested, linkedNested} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := workspace.Save(s.cfg.Paths.Home, primaryNested, workspace.Group{Name: "nested project"}); err != nil {
		t.Fatal(err)
	}
	nestedID := workspace.Identity(primaryNested, "nested project")
	for _, tc := range []struct {
		name, path, query string
		want              int
		body              map[string]interface{}
	}{
		{"matching", repo, "&projectId=" + id, http.StatusOK, map[string]interface{}{"projectId": id, "path": bddNormPath(repo), "group": map[string]interface{}{"name": "project"}}},
		{"nested worktree", linkedNested, "&projectId=" + nestedID, http.StatusOK, map[string]interface{}{"projectId": nestedID, "path": bddNormPath(primaryNested), "group": map[string]interface{}{"name": "nested project"}}},
		{"duplicate matching first", repo, "&projectId=" + id + "&projectId=other", http.StatusNotFound, nil},
		{"duplicate matching last", repo, "&projectId=other&projectId=" + id, http.StatusNotFound, nil},
		{"duplicate identical", repo, "&projectId=" + id + "&projectId=" + id, http.StatusNotFound, nil},
		{"mismatch", repo, "&projectId=other", http.StatusNotFound, nil},
		{"empty ID", repo, "&projectId=", http.StatusNotFound, nil},
		{"missing group", s.folders["empty"], "&projectId=" + workspace.Identity(s.folders["empty"], ""), http.StatusNotFound, nil},
		{"legacy missing group", s.folders["empty"], "", http.StatusOK, map[string]interface{}{"folders": []interface{}{}}},
		{"legacy named group", repo, "", http.StatusOK, map[string]interface{}{"name": "project"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			s.srv.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/coddy/workspace/group?path="+url.QueryEscape(tc.path)+tc.query, nil))
			if rec.Code != tc.want {
				t.Fatalf("status = %d, want %d: %s", rec.Code, tc.want, rec.Body)
			}
			if tc.body != nil {
				var body map[string]interface{}
				if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
					t.Fatal(err)
				}
				if !reflect.DeepEqual(body, tc.body) {
					t.Fatalf("body = %#v, want %#v", body, tc.body)
				}
			}
		})
	}
}
