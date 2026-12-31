//go:build http

package httpserver

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/session"
	"github.com/EvilFreelancer/coddy-agent/internal/workspace"
)

func TestSessionArchiveSavedProjectImports(t *testing.T) {
	s := &portableArchiveFeature{}
	if err := s.source(); err != nil {
		t.Fatal(err)
	}
	defer s.close()
	if err := s.download(); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(s.header.Get("Content-Disposition"), s.sessionID+".zip") {
		t.Errorf("filename: %s", s.header.Get("Content-Disposition"))
	}
	missing := t.TempDir()
	if err := s.request("POST", "/coddy/sessions/import?cwd="+url.QueryEscape(missing)+"&model=fake%2Fmodel&projectId="+workspace.ProjectID(missing, workspace.Group{}), s.archive); err != nil {
		t.Fatal(err)
	}
	if s.status != http.StatusBadRequest {
		t.Fatalf("missing project: %d %s", s.status, s.body)
	}
	for _, modern := range []bool{false, true} {
		t.Run(fmt.Sprintf("modern=%t", modern), func(t *testing.T) {
			cwd := t.TempDir()
			group := workspace.Group{Name: "portable project"}
			var err error
			if modern {
				group, err = workspace.SaveGuarded(s.mgr.Cfg().Paths.Home, cwd, group, "", false)
			} else {
				err = workspace.Save(s.mgr.Cfg().Paths.Home, cwd, group)
			}
			if err != nil {
				t.Fatal(err)
			}
			id := workspace.ProjectID(cwd, group)
			path := "/coddy/sessions/import?cwd=" + url.QueryEscape(cwd) + "&model=fake%2Fmodel&projectId="
			if err := s.request("POST", path+"wrong", s.archive); err != nil {
				t.Fatal(err)
			}
			if s.status != http.StatusBadRequest {
				t.Fatalf("wrong project: %d %s", s.status, s.body)
			}
			if err := s.request("POST", path+url.QueryEscape(id), s.archive); err != nil {
				t.Fatal(err)
			}
			if s.status != http.StatusCreated {
				t.Fatalf("saved project: %d %s", s.status, s.body)
			}
			var imported struct {
				ID string `json:"id"`
			}
			if err := json.Unmarshal(s.body, &imported); err != nil {
				t.Fatal(err)
			}
			snapshot, err := s.mgr.FileStore().ReadSnapshot(imported.ID)
			if err != nil {
				t.Fatal(err)
			}
			if snapshot.Meta.WorkspaceGroup == nil || workspace.ProjectID(cwd, *snapshot.Meta.WorkspaceGroup) != id {
				t.Fatalf("wrong project: %+v", snapshot.Meta.WorkspaceGroup)
			}
			req := httptest.NewRequest(http.MethodPost, path+url.QueryEscape(id), bytes.NewReader(s.archive))
			req.Header.Set("Content-Type", "application/zip")
			req.Header.Set("X-Coddy-Session-ID", s.sessionID)
			w := httptest.NewRecorder()
			s.srv.Handler().ServeHTTP(w, req)
			if w.Code != http.StatusCreated {
				t.Fatalf("session header changed destination: %d %s", w.Code, w.Body.String())
			}
			if err := json.Unmarshal(w.Body.Bytes(), &imported); err != nil {
				t.Fatal(err)
			}
			snapshot, err = s.mgr.FileStore().ReadSnapshot(imported.ID)
			if err != nil {
				t.Fatal(err)
			}
			if snapshot.Meta.CWD != cwd {
				t.Fatalf("session header changed cwd: %q", snapshot.Meta.CWD)
			}
		})
	}
}

func TestSessionArchiveDisabledModel(t *testing.T) {
	s := &portableArchiveFeature{}
	if err := s.source(); err != nil {
		t.Fatal(err)
	}
	defer s.close()
	if err := s.download(); err != nil {
		t.Fatal(err)
	}
	cfg := *s.mgr.Cfg()
	disabled := false
	cfg.Providers = append(cfg.Providers, config.ProviderConfig{Name: "off", Type: "openai", Enable: &disabled})
	cfg.Models = append(cfg.Models, config.ModelEntry{Model: "off/model"}, config.ModelEntry{Model: "fake/classifier", Decisions: &config.DecisionsModelOptions{Only: true}})
	s.mgr.ReplaceConfig(&cfg)
	if err := s.request("POST", "/coddy/sessions/import?model=off%2Fmodel", s.archive); err != nil {
		t.Fatal(err)
	}
	if s.status != http.StatusUnprocessableEntity {
		t.Fatalf("disabled model: %d %s", s.status, s.body)
	}
	if err := s.request("POST", "/coddy/sessions/import?model=fake%2Fclassifier", s.archive); err != nil {
		t.Fatal(err)
	}
	if s.status != http.StatusUnprocessableEntity {
		t.Fatalf("nonchat model: %d %s", s.status, s.body)
	}
}

func TestSessionArchiveHTTPValidation(t *testing.T) {
	s := &exportFeatureState{}
	if err := s.reset(); err != nil {
		t.Fatal(err)
	}
	defer s.close()
	if err := s.startServer(); err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name, path, contentType string
		want                    int
	}{
		{"content type", "/coddy/sessions/import", "application/json", http.StatusUnsupportedMediaType},
		{"relative cwd", "/coddy/sessions/import?cwd=relative", "application/zip", http.StatusBadRequest},
		{"missing cwd", "/coddy/sessions/import?cwd=" + url.QueryEscape(filepath.Join(s.root, "missing")), "application/zip", http.StatusBadRequest},
		{"unknown project", "/coddy/sessions/import?projectId=unknown", "application/zip", http.StatusBadRequest},
		{"invalid archive", "/coddy/sessions/import?preview=1", "application/zip", http.StatusBadRequest},
		{"preview typo", "/coddy/sessions/import?prevew=1", "application/zip", http.StatusBadRequest},
		{"invalid preview", "/coddy/sessions/import?preview=true", "application/zip", http.StatusBadRequest},
		{"duplicate preview", "/coddy/sessions/import?preview=1&preview=0", "application/zip", http.StatusBadRequest},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, tc.path, bytes.NewBufferString("not a zip"))
			req.Header.Set("Content-Type", tc.contentType)
			w := httptest.NewRecorder()
			s.srv.Handler().ServeHTTP(w, req)
			if w.Code != tc.want {
				t.Fatalf("status %d, want %d: %s", w.Code, tc.want, w.Body.String())
			}
		})
	}
}

func TestSessionArchiveInvalidMetadata(t *testing.T) {
	s := &exportFeatureState{}
	if err := s.reset(); err != nil {
		t.Fatal(err)
	}
	defer s.close()
	if err := s.startServer(); err != nil {
		t.Fatal(err)
	}
	if err := s.sessionWithExchanges(1); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(s.root, "sessions", s.sessionID, "session.json"), []byte("not json"), 0600); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodGet, "/coddy/sessions/"+s.sessionID+"/export?preview=1", nil)
	w := httptest.NewRecorder()
	s.srv.Handler().ServeHTTP(w, req)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("status %d: %s", w.Code, w.Body.String())
	}
}

func TestSessionArchiveErrorMapping(t *testing.T) {
	for _, tc := range []struct {
		err    error
		status int
	}{
		{session.ErrArchiveInvalid, http.StatusBadRequest},
		{errors.Join(session.ErrArchiveInvalid, os.ErrNotExist), http.StatusBadRequest},
		{session.ErrArchiveLimit, http.StatusRequestEntityTooLarge},
		{session.ErrSessionTurnBusy, http.StatusConflict},
		{session.ErrArchiveModel, http.StatusUnprocessableEntity},
		{fmt.Errorf("private/path: %w", syscall.ENOSPC), http.StatusInsufficientStorage},
	} {
		w := httptest.NewRecorder()
		archiveError(w, tc.err)
		if w.Code != tc.status || bytes.Contains(w.Body.Bytes(), []byte("private/path")) {
			t.Errorf("%v: status %d, body %s", tc.err, w.Code, w.Body.String())
		}
	}
}

func TestSessionArchiveRequiresAuthentication(t *testing.T) {
	_, ts, client := browserAuthServer(t, false)
	for _, tc := range []struct{ method, path string }{
		{http.MethodGet, "/coddy/sessions/sess_example/export?preview=1"},
		{http.MethodGet, "/coddy/sessions/sess_example/export"},
		{http.MethodPost, "/coddy/sessions/import?preview=1"},
		{http.MethodPost, "/coddy/sessions/import"},
		{http.MethodPost, "/coddy/sessions/sess_example/import?action=merge"},
	} {
		req, err := http.NewRequest(tc.method, ts.URL+tc.path, nil)
		if err != nil {
			t.Fatal(err)
		}
		res, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = res.Body.Close()
		if res.StatusCode != http.StatusUnauthorized {
			t.Errorf("%s %s: got %d", tc.method, tc.path, res.StatusCode)
		}
	}
}

func TestSessionArchiveOpenAPI(t *testing.T) {
	doc := openAPISpec()
	if len(doc["security"].([]interface{})) == 0 {
		t.Fatal("global authentication is missing")
	}
	paths := doc["paths"].(map[string]interface{})
	for _, entry := range []struct{ path, method string }{{"/coddy/sessions/{id}/export", "get"}, {"/coddy/sessions/import", "post"}, {"/coddy/sessions/{id}/import", "post"}} {
		operation := paths[entry.path].(map[string]interface{})[entry.method].(map[string]interface{})
		responses := operation["responses"].(map[string]interface{})
		for _, code := range []string{"200", "400", "401", "413", "500", "507"} {
			if responses[code] == nil {
				t.Errorf("%s missing response %s", entry.path, code)
			}
		}
		schema := responses["200"].(map[string]interface{})["content"].(map[string]interface{})["application/json"].(map[string]interface{})["schema"].(map[string]interface{})
		tags, ok := schema["properties"].(map[string]interface{})["tags"].(map[string]interface{})
		if !ok || tags["type"] != "array" {
			t.Errorf("%s: missing tags array", entry.path)
		} else if items, ok := tags["items"].(map[string]interface{}); !ok || items["type"] != "string" {
			t.Errorf("%s: tags items must be strings", entry.path)
		}
		for _, required := range schema["required"].([]string) {
			if required == "tags" {
				t.Errorf("%s: tags must be optional", entry.path)
			}
		}
		entries, ok := schema["properties"].(map[string]interface{})["entries"].(map[string]interface{})
		if !ok || entries["type"] != "integer" {
			t.Errorf("%s: entries must be an integer", entry.path)
		}
		requiredEntries := false
		for _, required := range schema["required"].([]string) {
			requiredEntries = requiredEntries || required == "entries"
		}
		if !requiredEntries {
			t.Errorf("%s: entries must be required so zero is documented", entry.path)
		}
		if _, overridden := operation["security"]; overridden {
			t.Errorf("%s overrides authentication", entry.path)
		}
	}
}

func TestSessionArchiveRootTags(t *testing.T) {
	for _, tagged := range []bool{false, true} {
		t.Run(fmt.Sprintf("tagged=%t", tagged), func(t *testing.T) {
			s := &portableArchiveFeature{}
			if err := s.source(); err != nil {
				t.Fatal(err)
			}
			defer s.close()
			if tagged {
				st := s.mgr.SessionByID(s.sessionID)
				st.SetTags([]string{"root-one", "root-two"})
				if err := s.mgr.FileStore().Save(st); err != nil {
					t.Fatal(err)
				}
			}
			children := &session.FileStore{Root: filepath.Join(s.root, "sessions", s.sessionID, "subagents")}
			child := &session.State{ID: session.NewSessionID(), CWD: s.workspace, Mode: session.ModeAgent, Tags: []string{"child-only"}}
			var err error
			if child.SessionDir, err = children.EnsureLayout(child.ID); err != nil {
				t.Fatal(err)
			}
			if err := children.Save(child); err != nil {
				t.Fatal(err)
			}
			for _, step := range []struct {
				method, path string
				status       int
			}{
				{"GET", "/coddy/sessions/" + s.sessionID + "/export?preview=1", http.StatusOK},
				{"POST", "/coddy/sessions/import?preview=1", http.StatusOK},
				{"POST", "/coddy/sessions/import?model=fake%2Fmodel", http.StatusCreated},
			} {
				if step.method == "POST" && s.archive == nil {
					if err := s.download(); err != nil || s.status != http.StatusOK {
						t.Fatalf("download: status %d, error %v", s.status, err)
					}
				}
				if err := s.request(step.method, step.path, s.archive); err != nil {
					t.Fatal(err)
				}
				if s.status != step.status {
					t.Fatalf("%s: status %d: %s", step.path, s.status, s.body)
				}
				var info map[string]json.RawMessage
				if err := json.Unmarshal(s.body, &info); err != nil {
					t.Fatal(err)
				}
				if got, present := info["tags"]; tagged && string(got) != `["root-one","root-two"]` || !tagged && present {
					t.Errorf("%s: unexpected tags: %s", step.path, s.body)
				}
				if step.status == http.StatusCreated {
					var id string
					if err := json.Unmarshal(info["id"], &id); err != nil {
						t.Fatal(err)
					}
					snapshot, err := s.mgr.FileStore().ReadSnapshot(id)
					if err != nil {
						t.Fatal(err)
					}
					if tagged && strings.Join(snapshot.Meta.Tags, ",") != "root-one,root-two" || !tagged && len(snapshot.Meta.Tags) != 0 {
						t.Errorf("sanitized imported tags: %v", snapshot.Meta.Tags)
					}
				}
			}
		})
	}
}
