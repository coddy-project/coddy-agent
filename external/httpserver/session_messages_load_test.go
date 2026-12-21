//go:build http

package httpserver

import (
	"bytes"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/llm"
	"github.com/EvilFreelancer/coddy-agent/internal/session"
)

const malformedEnvelope = `{"mesages":[{"role":"user","content":"private text"}]}`

const duplicateMessages = `{"messages":[{"role":"user","content":"original"}],"Messages":null}`

func TestSessionMessagesLoadFailureAndRetry(t *testing.T) {
	for _, tc := range []struct {
		name, filename, broken       string
		asDirectory, missing, nested bool
	}{
		{name: "duplicate messages", filename: "messages.json", broken: duplicateMessages},
		{name: "duplicate after null", filename: "messages.json", broken: `{"messages":null,"messages":[]}`},
		{name: "missing messages key", filename: "messages.json", broken: malformedEnvelope},
		{name: "empty file", filename: "messages.json"},
		{name: "null transcript", filename: "messages.json", broken: `null`},
		{name: "truncated transcript", filename: "messages.json", broken: `{"messages":[{"role":"user","content":"private text"}`},
		{name: "invalid message field", filename: "messages.json", broken: `{"messages":[{"role":"user","content":"private text"},{"role":123}]}`},
		{name: "unreadable transcript", filename: "messages.json", asDirectory: true},
		{name: "invalid metadata", filename: "session.json", broken: `{"cwd":"private path"`, nested: true},
		{name: "unreadable metadata", filename: "session.json", asDirectory: true, nested: true},
		{name: "orphaned transcript", filename: "session.json", missing: true, nested: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv, mgr, store := bulkDeleteServer(t)
			const id = "sess_snapshot"
			// Write the fixture through another store so the server's index is cold.
			fixture := &session.FileStore{Root: store.Root}
			var dir string
			var err error
			if tc.nested {
				const parent = "sess_parent"
				if _, err := fixture.EnsureLayout(parent); err != nil {
					t.Fatal(err)
				}
				dir, err = fixture.EnsureChildLayout(parent, id)
			} else {
				dir, err = fixture.EnsureLayout(id)
			}
			if err != nil {
				t.Fatal(err)
			}
			state := &session.State{ID: id, SessionDir: dir}
			state.AddMessage(llm.Message{Role: llm.RoleUser, Content: "recovered message"})
			if err := fixture.Save(state); err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(dir, tc.filename)
			original, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if tc.asDirectory || tc.missing {
				if err := os.Remove(path); err != nil {
					t.Fatal(err)
				}
				if tc.asDirectory {
					if err := os.Mkdir(path, 0o700); err != nil {
						t.Fatal(err)
					}
				}
			} else if err := os.WriteFile(path, []byte(tc.broken), 0o600); err != nil {
				t.Fatal(err)
			}
			var logs bytes.Buffer
			srv.log = slog.New(slog.NewTextHandler(&logs, nil))
			get := func() *httptest.ResponseRecorder {
				rec := httptest.NewRecorder()
				srv.mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/coddy/sessions/"+id+"/messages", nil))
				return rec
			}
			rec := get()
			if rec.Code != http.StatusServiceUnavailable || strings.TrimSpace(rec.Body.String()) != `{"error":{"message":"could not load session transcript"}}` {
				t.Errorf("damaged transcript: got %d %s, want generic 503", rec.Code, strings.TrimSpace(rec.Body.String()))
			}
			if mgr.SessionByID(id) != nil {
				t.Error("failed load registered a session")
			}
			if log := logs.String(); !strings.Contains(log, "session="+id) || !strings.Contains(log, tc.filename) ||
				strings.Contains(log, store.Root) || strings.Contains(log, "private") {
				t.Errorf("missing or unsafe load diagnostic: %s", log)
			}
			if tc.asDirectory {
				if err := os.Remove(path); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.WriteFile(path, original, 0o600); err != nil {
				t.Fatal(err)
			}
			rec = get()
			if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"content":"recovered message"`) {
				t.Errorf("repaired transcript: got %d %s, want original message", rec.Code, strings.TrimSpace(rec.Body.String()))
			}
			if tc.nested && !strings.Contains(rec.Body.String(), `"readOnly":true`) {
				t.Error("repaired child transcript is not read-only")
			}
		})
	}
}

func TestSessionMessagesUnknownAndLive(t *testing.T) {
	srv, _, store := bulkDeleteServer(t)
	id := storeSession(t, srv.mgr, store, "live message")
	if err := os.WriteFile(filepath.Join(store.SessionPath(id), "messages.json"), []byte("unreadable JSON"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		id, text string
		status   int
	}{
		{id, `"content":"live message"`, http.StatusOK},
		{"sess_unknown", `"message":"session not found"`, http.StatusNotFound},
	} {
		rec := httptest.NewRecorder()
		srv.mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/coddy/sessions/"+tc.id+"/messages", nil))
		if rec.Code != tc.status || !strings.Contains(rec.Body.String(), tc.text) {
			t.Errorf("%s: got %d %s, want %d with %q", tc.id, rec.Code, strings.TrimSpace(rec.Body.String()), tc.status, tc.text)
		}
	}
}

func TestResponsesFirstPostDoesNotReplaceDamagedTranscript(t *testing.T) {
	for name, data := range map[string]string{"missing key": malformedEnvelope, "duplicate key": duplicateMessages, "truncated": `{"messages":[`} {
		t.Run(name, func(t *testing.T) {
			srv, mgr, store := bulkDeleteServer(t)
			id := storeSession(t, mgr, store, "original message")
			mgr.ForgetLiveSession(id)
			path := filepath.Join(store.SessionPath(id), "messages.json")
			broken := []byte(data)
			if err := os.WriteFile(path, broken, 0o600); err != nil {
				t.Fatal(err)
			}
			rec := postSessionMessage(t, srv, id)
			if rec.Code < 400 {
				t.Errorf("first POST accepted damaged transcript: %d %s", rec.Code, strings.TrimSpace(rec.Body.String()))
			}
			if mgr.SessionByID(id) != nil {
				t.Error("first POST registered the damaged session")
			}
			if after, err := os.ReadFile(path); err != nil || !bytes.Equal(after, broken) {
				t.Errorf("first POST changed the damaged transcript: %q, err=%v", after, err)
			}
		})
	}
	srv, mgr, _ := bulkDeleteServer(t)
	const fresh = "sess_fresh"
	if rec := postSessionMessage(t, srv, fresh); rec.Code != http.StatusOK || mgr.SessionByID(fresh) == nil {
		t.Errorf("first POST for a new id: got %d %s, want a new session", rec.Code, strings.TrimSpace(rec.Body.String()))
	}
}

func postSessionMessage(t *testing.T, srv *Server, sessionID string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/v1/responses", strings.NewReader(`{"model":"agent","input":"new message"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Coddy-Session-ID", sessionID)
	rec := httptest.NewRecorder()
	srv.mux.ServeHTTP(rec, req)
	return rec
}

func TestFirstPostAfterChildIndexMiss(t *testing.T) {
	srv, mgr, store := bulkDeleteServer(t)
	parent := storeSession(t, mgr, store, "parent")
	const child = "sess_late_child"
	// This server has just scanned the root. Another writer adds a child.
	store.SessionPath(child)
	writer := &session.FileStore{Root: store.Root}
	dir, err := writer.EnsureChildLayout(parent, child)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "messages.json")
	original := []byte(`{"messages":[{"role":"user","content":"child transcript"}]}`)
	if err := os.WriteFile(path, original, 0o600); err != nil {
		t.Fatal(err)
	}
	rec := postSessionMessage(t, srv, child)
	if rec.Code < 400 {
		t.Errorf("POST to a nested child returned %d", rec.Code)
	}
	if after, err := os.ReadFile(path); err != nil || !bytes.Equal(after, original) {
		t.Errorf("POST changed the child's transcript: %q, err=%v", after, err)
	}
}
