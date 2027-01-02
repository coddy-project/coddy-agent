//go:build http

package httpserver

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/session"
)

func TestProjectArchiveHTTPValidation(t *testing.T) {
	home := t.TempDir()
	cfg := &config.Config{Paths: config.Paths{Home: home, CWD: home}, HTTPServer: config.HTTPServerConfig{AuthToken: "archive-test-token"}}
	log := slog.New(slog.DiscardHandler)
	srv := New(cfg, session.NewManager(cfg, noopSender{}, nil, log, home, nil), log, home)
	t.Cleanup(srv.Drain)
	for _, tc := range []struct {
		method, path, query, contentType string
		authenticated                    bool
		code                             int
	}{
		{"GET", "/coddy/projects/project/export", "preview=1", "", false, 401},
		{"POST", "/coddy/projects/import", "preview=1", "application/zip", false, 401},
		{"GET", "/coddy/projects/project/export", "preview=1&preview=1", "", true, 400},
		{"GET", "/coddy/projects/project/export", "source=0", "", true, 400},
		{"GET", "/coddy/projects/project/export", "dotfiles=true", "", true, 400},
		{"GET", "/coddy/projects/project/export", "path=", "", true, 400},
		{"GET", "/coddy/projects/project/export", "review=%ZZ", "", true, 400},
		{"GET", "/coddy/projects/project/export", "unknown=1", "", true, 400},
		{"POST", "/coddy/projects/import", "name=", "application/zip", true, 400},
		{"POST", "/coddy/projects/import", "model=one&model=two", "application/zip", true, 400},
		{"POST", "/coddy/projects/import", "preview=0", "application/zip", true, 400},
		{"POST", "/coddy/projects/import", "source=1", "application/zip", true, 400},
		{"POST", "/coddy/projects/import", "", "", true, 415},
		{"POST", "/coddy/projects/import", "", "application/octet-stream", true, 415},
		{"POST", "/coddy/projects/import", "", "application/zip; broken", true, 415},
		{"POST", "/coddy/projects/import", "", "application/zip|text/plain", true, 415},
		{"POST", "/coddy/projects/import", "", "application/zip; charset=binary", true, 400},
	} {
		t.Run(tc.method+"/"+tc.query+"/"+tc.contentType, func(t *testing.T) {
			req := httptest.NewRequest(tc.method, tc.path+"?"+tc.query, strings.NewReader("not a ZIP"))
			if tc.authenticated {
				req.Header.Set("Authorization", "Bearer "+cfg.HTTPServer.AuthToken)
			}
			for _, value := range strings.Split(tc.contentType, "|") {
				req.Header.Add("Content-Type", value)
			}
			res := httptest.NewRecorder()
			srv.Handler().ServeHTTP(res, req)
			if res.Code != tc.code {
				t.Fatalf("status %d, want %d: %s", res.Code, tc.code, res.Body)
			}
			wantType := "text/plain; charset=utf-8"
			if tc.authenticated {
				wantType = "application/json"
			}
			if res.Header().Get("Content-Type") != wantType {
				t.Errorf("content type %q, want %q", res.Header().Get("Content-Type"), wantType)
			}

		})
	}
}

func newProjectArchiveFixture(t *testing.T) *portableProjectArchiveFeature {
	t.Helper()
	s := &portableProjectArchiveFeature{}
	t.Cleanup(s.close)
	if err := s.fixture(); err != nil {
		t.Fatal(err)
	}
	return s
}

func TestProjectArchiveHTTPStaleReview(t *testing.T) {
	temp := t.TempDir()
	t.Setenv("TMPDIR", temp)
	t.Setenv("TEMP", temp)
	t.Setenv("TMP", temp)
	s := newProjectArchiveFixture(t)
	if err := s.previewProjectExport(); err != nil {
		t.Fatal(err)
	}
	if s.status != 200 || s.reviewToken == "" {
		t.Fatalf("preview: %d %s", s.status, s.body)
	}
	path := filepath.Join(s.workspace, "main.go")
	st, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("package test\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, st.ModTime(), st.ModTime()); err != nil {
		t.Fatal(err)
	}
	if err := s.downloadProjectArchive(); err != nil {
		t.Fatal(err)
	}
	if s.status != 409 || s.header.Get("Content-Disposition") != "" || s.header.Get("Content-Type") == "application/zip" || bytes.Contains(s.body, []byte("PK\x03\x04")) || !json.Valid(s.body) {
		t.Fatalf("stale download: %d %v %q", s.status, s.header, s.body)
	}
	if files, err := filepath.Glob(filepath.Join(os.TempDir(), "coddy-project-export-*.zip")); err != nil || len(files) != 0 {
		t.Fatalf("temporary exports %v: %v", files, err)
	}
}

func TestProjectArchiveHTTPPlainSourceImport(t *testing.T) {
	s := newProjectArchiveFixture(t)
	if err := s.previewProjectSourceArchive(); err != nil {
		t.Fatal(err)
	}
	if err := s.downloadProjectSourceArchive(); err != nil {
		t.Fatal(err)
	}
	if s.status != 200 {
		t.Fatalf("source download: %d %s", s.status, s.body)
	}
	if err := s.sourceArchiveOnlyProjectFiles(); err != nil {
		t.Fatal(err)
	}

	archive := s.body
	if err := s.sourceGoneFreshDestination(); err != nil {
		t.Fatal(err)
	}
	if err := s.request(http.MethodPost, "/coddy/projects/import?name="+url.QueryEscape("Source restored"), archive); err != nil {
		t.Fatal(err)
	}
	if s.status != 201 {
		t.Fatalf("plain import: %d %s", s.status, s.body)
	}
	var info session.ProjectArchiveInfo
	if err := json.Unmarshal(s.body, &info); err != nil {
		t.Fatal(err)
	}
	if info.Kind != "source" || len(info.SessionIDs) != 0 || len(info.Roots) != 1 {
		t.Fatalf("plain import: %+v", info)
	}
	for _, path := range []string{"main/main.go", "folder-1/lib.txt", "main/assets/logo.bin", "main/empty"} {
		if _, err := os.Stat(filepath.Join(info.Roots[0].Path, filepath.FromSlash(path))); err != nil {
			t.Error(err)
		}
	}
	logo, err := os.ReadFile(filepath.Join(info.Roots[0].Path, "main", "assets", "logo.bin"))
	if err != nil || !bytes.Equal(logo, []byte{0, 0xff, 1, 2, 3}) {
		t.Fatalf("restored source binary: %v (%v)", logo, err)
	}

}

func TestProjectArchiveOpenAPI(t *testing.T) {
	paths := openAPISpec()["paths"].(map[string]interface{})
	for _, tc := range []struct {
		path, method      string
		params, responses []string
	}{
		{"/coddy/projects/{id}/export", "get", []string{"id", "preview", "path", "source", "dotfiles", "review"}, []string{"200", "400", "401", "403", "404", "409", "413", "500", "507"}},
		{"/coddy/projects/import", "post", []string{"preview", "name", "model"}, []string{"200", "201", "400", "401", "403", "404", "409", "413", "415", "422", "500", "507"}},
	} {
		t.Run(tc.method, func(t *testing.T) {
			op := paths[tc.path].(map[string]interface{})[tc.method].(map[string]interface{})
			params := op["parameters"].([]interface{})
			if len(params) != len(tc.params) {
				t.Fatalf("parameters: %v", params)
			}
			for i, param := range params {
				if param.(map[string]interface{})["name"] != tc.params[i] {
					t.Fatalf("parameter %d: %v", i, param)
				}
			}
			responses := op["responses"].(map[string]interface{})
			for _, status := range tc.responses {
				if responses[status] == nil {
					t.Errorf("missing response %s", status)
				}
			}
			zipPayload := op["requestBody"]
			if tc.method == "get" {
				zipPayload = responses["200"]
			}
			schema := zipPayload.(map[string]interface{})["content"].(map[string]interface{})["application/zip"].(map[string]interface{})["schema"].(map[string]interface{})
			if schema["type"] != "string" || schema["format"] != "binary" {
				t.Errorf("ZIP schema: %v", schema)
			}
		})
	}
}
