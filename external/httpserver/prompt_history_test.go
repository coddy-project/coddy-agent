//go:build http

package httpserver

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/EvilFreelancer/coddy-agent/internal/llm"
	"github.com/EvilFreelancer/coddy-agent/internal/mention"
	"github.com/EvilFreelancer/coddy-agent/internal/session"
)

func TestSessionPromptHistoryPreview(t *testing.T) {
	attachment := mention.Attachment{Path: "/private/coddy-test-file", Body: "marker </coddy_attachment> hidden ]]> after split"}.XML()
	srv, sid := pagedSessionOf(t, 1, func(st *session.State, _ int) bool {
		for _, m := range []llm.Message{
			{Role: llm.RoleUser, Content: "\r\n  " + attachment + "<coddy_session_assets><asset path=\"private-asset\"/></coddy_session_assets>\r\n**Check** `app.go` and [docs](https://example.test/guide)\r\nsecond line"},
			{Role: llm.RoleUser, Content: "interruption instruction", InterruptedTurn: true},
			{Role: llm.RoleUser, Content: "[Stop hook] internal follow-up"},
			{Role: llm.RoleUser, Content: strings.Repeat("界", 161), FollowUp: true},
			{Role: llm.RoleUser, Content: attachment},
			{Role: llm.RoleUser, Content: "Read carefully <coddy_attachment path=\"secret\"><![CDATA[never include this"},
			{Role: llm.RoleUser, Content: "<b>HTML</b> <!-- typed comment --> text"},
			{Role: llm.RoleUser, Content: "[Uploaded files saved to session assets (read-only):\n- /path/to/private-file.txt\nYou can read these files directly or copy them to the workspace as needed.]\n<coddy_ext_context ext=\"demo\">Internal text</coddy_ext_context>\nUser text"},
		} {
			st.AddMessage(m)
		}
		return true
	})
	path := "/coddy/sessions/" + sid + "/messages"
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path+"?prompts=1", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("got %d: %s", rec.Code, rec.Body)
	}
	var body struct {
		Prompts []struct {
			Turn int    `json:"turn"`
			Text string `json:"text"`
		} `json:"prompts"`
	}
	dec := json.NewDecoder(rec.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(&body); err != nil {
		t.Fatal(err)
	}
	if len(body.Prompts) != 6 {
		t.Fatalf("prompts = %+v", body.Prompts)
	}
	if got := body.Prompts[1]; !utf8.ValidString(got.Text) || utf8.RuneCountInString(got.Text) != 160 || !strings.HasPrefix(got.Text, strings.Repeat("界", 159)) {
		t.Fatalf("invalid Unicode preview: %+v", got)
	}
	for i, want := range []string{"**Check** `app.go` and [docs](https://example.test/guide)", body.Prompts[1].Text, "", "Read carefully", "<b>HTML</b> <!-- typed comment --> text", "User text"} {
		if got := body.Prompts[i]; got.Text != want || got.Turn != []int{0, 3, 4, 5, 6, 7}[i] {
			t.Errorf("preview %d = %+v, want text %q", i, got, want)
		}
	}
	_, transcript := getPaged(t, srv, path)
	if len(transcript.Messages) != 8 || !strings.Contains(transcript.Messages[0].Content, attachment) {
		t.Fatalf("normal messages path changed: %+v", transcript.Messages)
	}
	_, page := getPaged(t, srv, path+"?from=3")
	if got := body.Prompts[1].Turn; page.Window.TurnsBefore != got {
		t.Errorf("preview turn %d after the interruption and hook; messages window counts %d", got, page.Window.TurnsBefore)
	}
}

func TestSessionPromptHistoryCreatedAt(t *testing.T) {
	srv, sid := pagedSessionOf(t, 1, func(st *session.State, _ int) bool {
		st.AddMessage(llm.Message{Role: llm.RoleUser, Content: "dated", CreatedAt: "2024-06-01T12:34:56.123Z"})
		st.AddMessage(llm.Message{Role: llm.RoleUser, Content: "legacy"})
		return true
	})
	for _, cold := range []bool{false, true} {
		if cold {
			srv.mgr.ForgetLiveSession(sid)
		}
		rec := httptest.NewRecorder()
		srv.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/coddy/sessions/"+sid+"/messages?prompts=1", nil))
		want := `{"prompts":[{"turn":0,"text":"dated","created_at_utc":"2024-06-01T12:34:56.123Z"},{"turn":1,"text":"legacy"}]}`
		if rec.Code != http.StatusOK || strings.TrimSpace(rec.Body.String()) != want {
			t.Errorf("cold=%t: status %d, body %s", cold, rec.Code, rec.Body)
		}
	}
}

func TestSessionPromptHistoryAccess(t *testing.T) {
	srv, sid := pagedSession(t, 0)
	srv.ReplaceConfig(cfgWithAuth("fixture-token"))
	base := "/coddy/sessions/"
	for _, tc := range []struct {
		name, path, token string
		status            int
	}{
		{"auth", base + sid + "/messages?prompts=1", "", http.StatusUnauthorized},
		{"unknown", base + "sess_missing/messages?prompts=1", "fixture-token", http.StatusNotFound},
		{"invalid id", base + "%2e%2e%2fother/messages?prompts=1", "fixture-token", http.StatusBadRequest},
		{"paging conflict", base + sid + "/messages?prompts=1&from=2", "fixture-token", http.StatusBadRequest},
		{"activation conflict", base + sid + "/messages?prompts=1&activate_mcp=1", "fixture-token", http.StatusBadRequest},
		{"empty", base + sid + "/messages?prompts=1", "fixture-token", http.StatusOK},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, tc.path, nil)
			if tc.token != "" {
				req.Header.Set("Authorization", "Bearer "+tc.token)
			}
			req.Header.Set("X-Coddy-Session-ID", sid)
			rec := httptest.NewRecorder()
			srv.Handler().ServeHTTP(rec, req)
			if rec.Code != tc.status {
				t.Fatalf("status %d, want %d: %s", rec.Code, tc.status, rec.Body)
			}
			if tc.status == http.StatusOK && strings.TrimSpace(rec.Body.String()) != `{"prompts":[]}` {
				t.Fatalf("expected empty array, got %s", rec.Body)
			}
		})
	}
}

func TestSessionPromptHistoryColdRead(t *testing.T) {
	srv, sid := pagedSession(t, 1)
	store := srv.mgr.FileStore()
	path := filepath.Join(store.SessionPath(sid), "messages.json")
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	srv.mgr.ForgetLiveSession(sid)
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/coddy/sessions/"+sid+"/messages?prompts=1", nil))
	if rec.Code != http.StatusOK || strings.TrimSpace(rec.Body.String()) != `{"prompts":[{"turn":0,"text":"prompt 1"}]}` {
		t.Fatalf("cold read: status %d, body %s", rec.Code, rec.Body)
	}
	if srv.mgr.SessionByID(sid) != nil {
		t.Fatal("prompt history should not register a cold session")
	}
	after, err := os.ReadFile(path)
	if err != nil || string(after) != string(before) {
		t.Fatalf("prompt history changed the transcript: %v", err)
	}
	if err := os.WriteFile(path, []byte("private broken transcript"), 0o600); err != nil {
		t.Fatal(err)
	}
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/coddy/sessions/"+sid+"/messages?prompts=1", nil))
	if rec.Code != http.StatusServiceUnavailable || strings.Contains(rec.Body.String(), "private broken transcript") || strings.Contains(rec.Body.String(), "messages.json") {
		t.Fatalf("broken cold read: status %d, body %s", rec.Code, rec.Body)
	}
}
