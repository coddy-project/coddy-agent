//go:build http

package httpserver

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/llm"
	"github.com/EvilFreelancer/coddy-agent/internal/session"
)

func archiveActionFixture(t *testing.T) *portableArchiveFeature {
	t.Helper()
	s := &portableArchiveFeature{}
	if err := s.source(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.close)
	if err := s.download(); err != nil {
		t.Fatal(err)
	}
	if s.status != http.StatusOK || len(s.archive) == 0 {
		t.Fatalf("archive download: status %d, %d bytes", s.status, len(s.archive))
	}
	return s
}

func postArchiveAction(s *portableArchiveFeature, target, query string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, "/coddy/sessions/"+target+"/import?"+query, bytes.NewReader(s.archive))
	req.Header.Set("Content-Type", "application/zip")
	w := httptest.NewRecorder()
	s.srv.Handler().ServeHTTP(w, req)
	return w
}

func archiveActionInfo(t *testing.T, w *httptest.ResponseRecorder) session.ArchiveInfo {
	t.Helper()
	var info session.ArchiveInfo
	if err := json.Unmarshal(w.Body.Bytes(), &info); err != nil {
		t.Fatalf("invalid archive info %q: %v", w.Body.String(), err)
	}
	return info
}

func TestSessionArchiveSessionImportExplicitActions(t *testing.T) {
	s := archiveActionFixture(t)
	before, err := s.mgr.FileStore().ReadSnapshot(s.sessionID)
	if err != nil {
		t.Fatal(err)
	}

	w := postArchiveAction(s, s.sessionID, "action=merge")
	if w.Code != http.StatusOK {
		t.Fatalf("merge status %d: %s", w.Code, w.Body.String())
	}
	merged := archiveActionInfo(t, w)
	if merged.ID != s.sessionID || merged.Entries == 0 {
		t.Fatalf("merge info: %+v", merged)
	}
	after, err := s.mgr.FileStore().ReadSnapshot(s.sessionID)
	if err != nil {
		t.Fatal(err)
	}
	if len(after.Messages) != len(before.Messages)+merged.Entries {
		t.Fatalf("merge did not append the archive transcript: before %d, after %d, archive entries %d", len(before.Messages), len(after.Messages), merged.Entries)
	}

	destination := filepath.Join(s.workspace, "restored project")
	if err := os.MkdirAll(destination, 0o755); err != nil {
		t.Fatal(err)
	}
	w = postArchiveAction(s, s.sessionID, "action=restore&project="+url.QueryEscape("restored project"))
	if w.Code != http.StatusCreated {
		t.Fatalf("restore status %d: %s", w.Code, w.Body.String())
	}
	restored := archiveActionInfo(t, w)
	if restored.ID == "" || restored.ID == s.sessionID || restored.Entries == 0 {
		t.Fatalf("restore info: %+v", restored)
	}
	snapshot, err := s.mgr.FileStore().ReadSnapshot(restored.ID)
	if err != nil {
		t.Fatal(err)
	}
	if snapshot.Meta.CWD != destination || len(snapshot.Messages) != restored.Entries {
		t.Fatalf("restored snapshot: cwd %q, messages %d, entries %d", snapshot.Meta.CWD, len(snapshot.Messages), restored.Entries)
	}
}

func TestSessionArchiveSessionImportQueryValidation(t *testing.T) {
	s := archiveActionFixture(t)
	for _, tc := range []struct {
		name, query string
	}{
		{"missing action", ""},
		{"unknown action", "action=copy"},
		{"duplicate action", "action=merge&action=merge"},
		{"unknown parameter", "action=merge&into=elsewhere"},
		{"merge project", "action=merge&project=x"},
		{"merge empty project", "action=merge&project="},
		{"merge preview", "action=merge&preview=1"},
		{"restore missing project", "action=restore"},
		{"restore empty project", "action=restore&project="},
		{"restore duplicate project", "action=restore&project=a&project=b"},
		{"invalid fresh", "action=merge&fresh=yes"},
		{"duplicate fresh", "action=merge&fresh=1&fresh=1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := postArchiveAction(s, s.sessionID, tc.query)
			if w.Code != http.StatusBadRequest {
				t.Fatalf("status %d, want 400: %s", w.Code, w.Body.String())
			}
		})
	}

	req := httptest.NewRequest(http.MethodPost, "/coddy/sessions/"+s.sessionID+"/import?action=merge", bytes.NewReader(s.archive))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	s.srv.Handler().ServeHTTP(w, req)
	if w.Code != http.StatusUnsupportedMediaType {
		t.Fatalf("wrong MIME status %d, want 415", w.Code)
	}
}

func TestSessionArchiveSessionImportRootAndFreshGuards(t *testing.T) {
	s := archiveActionFixture(t)
	missing := session.NewSessionID()
	w := postArchiveAction(s, missing, "action=merge")
	if w.Code != http.StatusNotFound {
		t.Fatalf("missing saved session without fresh: %d %s", w.Code, w.Body.String())
	}
	w = postArchiveAction(s, s.sessionID, "action=merge&fresh=1")
	if w.Code != http.StatusConflict {
		t.Fatalf("fresh accepted an existing chat: %d %s", w.Code, w.Body.String())
	}

	fresh := session.NewSessionID()
	w = postArchiveAction(s, fresh, "action=merge&fresh=1")
	if w.Code != http.StatusOK {
		t.Fatalf("fresh merge: %d %s", w.Code, w.Body.String())
	}
	info := archiveActionInfo(t, w)
	if info.ID != fresh || info.CWD != s.workspace {
		t.Fatalf("fresh merge info: %+v, want id %s cwd %s", info, fresh, s.workspace)
	}
	snapshot, err := s.mgr.FileStore().ReadSnapshot(fresh)
	if err != nil || snapshot.Meta.CWD != s.workspace || len(snapshot.Messages) != info.Entries {
		t.Fatalf("fresh target: %+v %v", snapshot, err)
	}
	if snapshot.Meta.Mode != "agent" || snapshot.Meta.SelectedModelID != "" {
		t.Fatalf("fresh defaults copied archive settings: %+v", snapshot.Meta)
	}

	destination := filepath.Join(s.workspace, "fresh restore")
	if err := os.MkdirAll(destination, 0o755); err != nil {
		t.Fatal(err)
	}
	scope := session.NewSessionID()
	w = postArchiveAction(s, scope, "action=restore&fresh=1&project="+url.QueryEscape("fresh restore"))
	if w.Code != http.StatusCreated {
		t.Fatalf("fresh restore: %d %s", w.Code, w.Body.String())
	}
	restored := archiveActionInfo(t, w)
	if restored.ID == scope || restored.CWD != destination {
		t.Fatalf("fresh restore info: %+v", restored)
	}
	if s.mgr.FileStore().HasPersistedSnapshot(scope) {
		t.Fatal("fresh restore saved its client-side scope session")
	}

	child := &session.State{ID: session.NewSessionID(), CWD: s.workspace, Mode: session.ModeAgent}
	children := &session.FileStore{Root: filepath.Join(s.root, "sessions", s.sessionID, "subagents")}
	var layoutErr error
	child.SessionDir, layoutErr = children.EnsureLayout(child.ID)
	if layoutErr != nil {
		t.Fatal(layoutErr)
	}
	if err := children.Save(child); err != nil {
		t.Fatal(err)
	}
	w = postArchiveAction(s, child.ID, "action=merge")
	if w.Code != http.StatusNotFound && w.Code != http.StatusBadRequest {
		t.Fatalf("child target accepted: %d %s", w.Code, w.Body.String())
	}
}

func TestSessionArchiveSessionImportDoesNotLoadColdTarget(t *testing.T) {
	s := archiveActionFixture(t)
	target := session.NewSessionID()
	store := s.mgr.FileStore()
	cold := &session.State{ID: target, CWD: s.workspace, Mode: session.ModeAgent}
	var err error
	cold.SessionDir, err = store.EnsureLayout(target)
	if err != nil {
		t.Fatal(err)
	}
	cold.AddMessage(llm.Message{Role: llm.RoleUser, Content: "cold target"})
	if err := store.Save(cold); err != nil {
		t.Fatal(err)
	}
	if s.mgr.SessionByID(target) != nil {
		t.Fatal("test target is live before the merge")
	}
	w := postArchiveAction(s, target, "action=merge")
	if w.Code != http.StatusOK {
		t.Fatalf("cold merge: %d %s", w.Code, w.Body.String())
	}
	if s.mgr.SessionByID(target) != nil {
		t.Fatal("HTTP merge loaded or started the cold session")
	}
	if strings.Contains(w.Body.String(), "error") {
		t.Fatalf("successful response carried an error: %s", w.Body.String())
	}
}

func TestSessionArchiveFreshSelectedSettings(t *testing.T) {
	s := archiveActionFixture(t)
	s.mgr.Cfg().Models = append(s.mgr.Cfg().Models, config.ModelEntry{Model: "fake/other"})
	id := session.NewSessionID()
	w := postArchiveAction(s, id, "action=merge&fresh=1&mode=plan&model=fake%2Fother")
	if w.Code != http.StatusOK {
		t.Fatalf("fresh merge: %d %s", w.Code, w.Body.String())
	}
	snapshot, err := s.mgr.FileStore().ReadSnapshot(id)
	if err != nil {
		t.Fatal(err)
	}
	if snapshot.Meta.Mode != "plan" || snapshot.Meta.SelectedModelID != "fake/other" {
		t.Fatalf("settings: %+v", snapshot.Meta)
	}
}

func TestSessionArchiveFreshSettingsValidation(t *testing.T) {
	s := archiveActionFixture(t)
	for _, query := range []string{
		"action=merge&fresh=1&mode=unknown", "action=merge&fresh=1&model=unknown",
		"action=merge&fresh=1&mode=", "action=merge&fresh=1&model=",
		"action=merge&fresh=1&permissionMode=bypass", "action=merge&fresh=1&reasoning=high",
		"action=merge&mode=plan", "action=merge&model=fake%2Fmodel",
		"action=restore&fresh=1&project=x&mode=plan", "action=restore&fresh=1&project=x&model=fake%2Fmodel",
		"action=merge&fresh=1&mode=plan&mode=ask",
	} {
		t.Run(query, func(t *testing.T) {
			id := session.NewSessionID()
			w := postArchiveAction(s, id, query)
			if w.Code != http.StatusBadRequest {
				t.Fatalf("status %d: %s", w.Code, w.Body.String())
			}
			if s.mgr.FileStore().HasPersistedSnapshot(id) {
				t.Fatal("invalid request created a session")
			}
		})
	}
}
