//go:build http

package httpserver

import (
	"archive/zip"
	"bytes"
	"net/http"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/extensions"
	"github.com/EvilFreelancer/coddy-agent/internal/session"
)

func TestWorkspaceTabSessions(t *testing.T) {
	s := &wsFeatureState{}
	if err := s.reset(); err != nil {
		t.Fatal(err)
	}
	defer s.close()
	if err := s.startServer(); err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	writer := zip.NewWriter(&buf)
	for name, src := range map[string]string{
		"manifest.json": `{"api":4,"id":"demo","version":"1","name":"Demo","permissions":["ui.page","workspace.switch","sessions.read"],"ui":{"entry":"main.js"}}`,
		"main.js":       "export function activate(){}"} {
		file, err := writer.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = file.Write([]byte(src)); err != nil {
			t.Fatal(err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	store := extensions.NewStore(s.cfg.Paths.Home)
	row, err := store.Install(buf.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	if _, err = store.SetEnabled(row.ID, row.SHA256, true); err != nil {
		t.Fatal(err)
	}
	folder := t.TempDir()
	post := func(id, digest string, tools []string, status int) {
		t.Helper()
		err := s.postWorkspace(map[string]any{"path": folder, "workspaceTab": workspaceTabRequest{Owner: "demo", ID: id, SHA256: digest, Tools: tools}})
		if err != nil || s.status != status {
			t.Fatalf("%d: %+v %v", s.status, s.body, err)
		}
	}
	s.sessionID = session.NewSessionID()
	post("code", "stale", nil, 400)
	post("code", row.SHA256, []string{"read", "read"}, 400)
	post("code", row.SHA256, []string{"*"}, 400)
	if s.mgr.SessionByID(s.sessionID) != nil {
		t.Fatal("bad tab created session")
	}
	for _, id := range []string{"code", "cowork"} {
		s.sessionID = session.NewSessionID()
		post(id, row.SHA256, []string{"read"}, 200)
		if s.body["workspaceTab"] != "demo/"+id {
			t.Fatal(s.body)
		}
		post(id, row.SHA256, nil, 409)
		if err := s.sessionHasUserMessage(); err != nil {
			t.Fatal(err)
		}
		st := s.mgr.SessionByID(s.sessionID)
		if st.GetTurnRestriction().Allows("run_command") || !st.GetTurnRestriction().Allows("read") {
			t.Fatal("wrong grants")
		}
		if err := s.requestContext(); err != nil || s.body["workspaceTab"] != "demo/"+id {
			t.Fatal(s.body, err)
		}
	}
	req, err := http.NewRequestWithContext(t.Context(), "GET", s.ts.URL+"/coddy/sessions?workspace_tab=demo%2Fcode&limit=1", nil)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.do(req); err != nil {
		t.Fatal(err)
	}
	items, ok := s.body["sessions"].([]any)
	if !ok || len(items) != 1 || items[0].(map[string]any)["workspaceTab"] != "demo/code" || s.body["hasMore"] == true {
		t.Fatalf("filtered: %+v", s.body)
	}
}
