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
	"strings"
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
		{"matching", repo, "&projectId=" + id, http.StatusOK, map[string]interface{}{"projectId": id, "path": bddNormPath(repo), "group": map[string]interface{}{"name": "project", "id": id}}},
		{"nested worktree", linkedNested, "&projectId=" + nestedID, http.StatusOK, map[string]interface{}{"projectId": nestedID, "path": bddNormPath(primaryNested), "group": map[string]interface{}{"name": "nested project", "id": nestedID}}},
		{"duplicate matching first", repo, "&projectId=" + id + "&projectId=other", http.StatusNotFound, nil},
		{"duplicate matching last", repo, "&projectId=other&projectId=" + id, http.StatusNotFound, nil},
		{"duplicate identical", repo, "&projectId=" + id + "&projectId=" + id, http.StatusNotFound, nil},
		{"mismatch", repo, "&projectId=other", http.StatusNotFound, nil},
		{"empty ID", repo, "&projectId=", http.StatusNotFound, nil},
		{"missing group", s.folders["empty"], "&projectId=" + workspace.Identity(s.folders["empty"], ""), http.StatusNotFound, nil},
		{"legacy missing group", s.folders["empty"], "", http.StatusOK, map[string]interface{}{"folders": []interface{}{}}},
		{"legacy named group", repo, "", http.StatusOK, map[string]interface{}{"name": "project", "id": id}},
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
				group := body
				if nested, ok := body["group"].(map[string]interface{}); ok {
					group = nested
				}
				if group["name"] != nil {
					if revision, ok := group["revision"].(string); !ok || revision == "" {
						t.Fatalf("missing revision: %#v", group)
					}
					delete(group, "revision")
				}
				if !reflect.DeepEqual(body, tc.body) {
					t.Fatalf("body = %#v, want %#v", body, tc.body)
				}
			}
		})
	}
}

func TestWorkspaceGroupGuardedPut(t *testing.T) {
	s := &wsFeatureState{}
	t.Cleanup(s.close)
	for _, setup := range []func() error{s.reset, s.startServer, func() error { return s.plainFolder("primary") }} {
		if err := setup(); err != nil {
			t.Fatal(err)
		}
	}
	cwd := s.folders["primary"]
	endpoint := "/coddy/workspace/group?path=" + url.QueryEscape(cwd)
	request := func(method, query, body string, status int, dest any) {
		t.Helper()
		rec := httptest.NewRecorder()
		s.srv.Handler().ServeHTTP(rec, httptest.NewRequest(method, endpoint+query, strings.NewReader(body)))
		if rec.Code != status || rec.Header().Get("Content-Type") != "application/json" {
			t.Fatalf("%s %s: got %d %v: %s", method, query, rec.Code, rec.Header(), rec.Body)
		}
		if err := json.Unmarshal(rec.Body.Bytes(), dest); err != nil {
			t.Fatal(err)
		}
	}
	var conflict struct {
		Error   struct{ Message string }
		Current *struct{ ID, Name, Revision string }
	}
	request(http.MethodPut, "&expectedRevision=stale", `{"name":"new"}`, http.StatusConflict, &conflict)
	if conflict.Error.Message == "" || conflict.Current != nil {
		t.Fatalf("missing current: %+v", conflict)
	}
	var legacy, legacyRead, repeated, updated workspace.Group
	request(http.MethodPut, "", `{"name":"old","id":"forged","revision":"forged"}`, http.StatusOK, &legacy)
	if legacy.ID != "" || legacy.Revision != "" {
		t.Fatalf("legacy PUT exposed client metadata: %+v", legacy)
	}
	request(http.MethodGet, "", "", http.StatusOK, &legacyRead)
	request(http.MethodGet, "", "", http.StatusOK, &repeated)
	if legacyRead.ID != workspace.Identity(cwd, "old") || legacyRead.Revision == "" || legacyRead.Revision != repeated.Revision {
		t.Fatalf("legacy GETs = %+v, %+v", legacyRead, repeated)
	}
	request(http.MethodPut, "&expectedRevision=", `{"name":"new"}`, http.StatusConflict, &conflict)
	if conflict.Current == nil || conflict.Current.ID != legacyRead.ID || conflict.Current.Name != legacyRead.Name || conflict.Current.Revision != legacyRead.Revision {
		t.Fatalf("legacy conflict: %+v", conflict.Current)
	}
	request(http.MethodPut, "&expectedRevision="+url.QueryEscape(legacyRead.Revision), `{"name":"renamed","id":"forged","revision":"forged"}`, http.StatusOK, &updated)
	if updated.ID != legacyRead.ID || updated.Name != "renamed" || updated.Revision == "" || updated.Revision == "forged" || updated.Revision == legacyRead.Revision {
		t.Fatalf("renamed = %+v", updated)
	}
	var loaded struct {
		ProjectID string
		Group     workspace.Group
	}
	request(http.MethodGet, "&projectId="+url.QueryEscape(updated.ID), "", http.StatusOK, &loaded)
	if loaded.ProjectID != updated.ID || !reflect.DeepEqual(loaded.Group, updated) {
		t.Fatalf("shared GET = %+v", loaded)
	}
	request(http.MethodPut, "&expectedRevision="+url.QueryEscape(legacyRead.Revision), `{"name":"stale","folders":[{"name":"bad","path":"."}]}`, http.StatusConflict, &conflict)
	if conflict.Current == nil || conflict.Current.ID != updated.ID || conflict.Current.Revision != updated.Revision {
		t.Fatalf("stale update changed the project: %+v", conflict.Current)
	}
	other := t.TempDir()
	otherURL := "/coddy/workspace/group?path=" + url.QueryEscape(other) + "&expectedRevision=" + url.QueryEscape(updated.Revision)
	otherResponse := httptest.NewRecorder()
	s.srv.Handler().ServeHTTP(otherResponse, httptest.NewRequest(http.MethodPut, otherURL, strings.NewReader(`{"name":"elsewhere","id":"`+updated.ID+`"}`)))
	if otherResponse.Code != http.StatusConflict {
		t.Fatalf("revision worked from a different path: %d %s", otherResponse.Code, otherResponse.Body)
	}
	var replaced workspace.Group
	request(http.MethodPut, "&expectedRevision="+url.QueryEscape(updated.Revision)+"&replace=true", `{"name":"separate"}`, http.StatusOK, &replaced)
	if replaced.ID != workspace.Identity(cwd, "separate") || replaced.Revision == "" || replaced.Revision == updated.Revision {
		t.Fatalf("replacement = %+v", replaced)
	}
}
