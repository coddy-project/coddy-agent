//go:build http

package httpserver

import (
	"net/http"
	"os"
	"path/filepath"
	"testing"
)

func TestDefaultChatWorkspace(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	var s wsFeatureState
	if err := s.reset(); err != nil {
		t.Fatal(err)
	}
	defer s.close()
	if err := s.startServer(); err != nil {
		t.Fatal(err)
	}
	req, err := http.NewRequest(http.MethodGet, s.ts.URL+"/coddy/workspace/context?home=true", nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.do(req); err != nil {
		t.Fatal(err)
	}
	if s.status != 200 || s.body["path"] != home || s.body["name"] != filepath.Base(home) {
		t.Fatalf("home: %d %v", s.status, s.body)
	}
	if entries, err := os.ReadDir(home); err != nil || len(entries) != 0 {
		t.Fatalf("preview changed home: %v %v", entries, err)
	}
	s.sessionID = "sess_default"
	if err := s.postWorkspace(map[string]any{"path": home}); err != nil || s.status != 200 {
		t.Fatalf("session folder: %d %v", s.status, err)
	}
	if got := s.mgr.SessionByID(s.sessionID).GetCWD(); got != home {
		t.Fatalf("cwd = %q, want %q", got, home)
	}
	if err := s.requestContext(); err != nil {
		t.Fatal(err)
	}
	if s.body["path"] != home {
		t.Fatalf("reopened: %v", s.body)
	}
}
