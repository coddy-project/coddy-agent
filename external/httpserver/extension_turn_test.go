//go:build http

package httpserver

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/EvilFreelancer/coddy-agent/internal/agent"
	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/extensions"
)

func TestExtensionSubmissionEditor(t *testing.T) {
	home, cwd := t.TempDir(), t.TempDir()
	cfg := &config.Config{}
	cfg.Paths.Home = home
	s := &Server{mux: http.NewServeMux()}
	s.cfgAt.Store(cfg)
	s.registerExtensionRoutes()
	row := installEditorFixture(t, home)
	store := extensions.NewStore(home)
	var err error
	key := strings.Repeat("a", 64)
	var submission extensionTurn
	raw := fmt.Sprintf(`{"session_id":"sid","contexts":[{"id":"ide","sha256":"%s","text":"selection"}],"editor":{"id":"ide","sha256":"%s","executor":"native","key":"%s"}}`, row.SHA256, row.SHA256, key)
	if err = json.Unmarshal([]byte(raw), &submission); err != nil {
		t.Fatal(err)
	}
	submission.Workspace = cwd
	if _, _, _, err = s.prepareExtensionTurn(&submission, "sid", t.TempDir()); err == nil {
		t.Fatal("wrong workspace")
	}
	if _, _, _, err = s.prepareExtensionTurn(&submission, "another", cwd); err == nil {
		t.Fatal("wrong session")
	}
	section, ex, closeTurn, err := s.prepareExtensionTurn(&submission, "sid", cwd)
	if err != nil || !strings.Contains(section, "selection") || ex == nil {
		t.Fatal(section, err)
	}
	if _, _, _, err = s.prepareExtensionTurn(&submission, "sid", cwd); err == nil {
		t.Fatal("duplicate key")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	post := func(text string) *httptest.ResponseRecorder {
		r := httptest.NewRequestWithContext(ctx, "POST", "/coddy/extensions/ide/editor", strings.NewReader(text))
		w := httptest.NewRecorder()
		s.mux.ServeHTTP(w, r)
		return w
	}
	outcome := make(chan agent.EditorResult, 1)
	go func() {
		result, _ := ex.Execute(ctx, agent.EditorCall{ToolCallID: "c1", Tool: "write", Arguments: json.RawMessage("{}")})
		outcome <- result
	}()
	poll := `{"key":"` + key + `"}`
	response := post(poll)
	var x editorExchange
	if response.Code != 200 || json.Unmarshal(response.Body.Bytes(), &x) != nil || x.Nonce == "" || x.Call.ToolCallID != "c1" {
		t.Fatal(response.Code, response.Body.String())
	}
	reply := func(nonce string) int {
		return post(fmt.Sprintf(`{"key":"%s","nonce":"%s","result":{"status":"rejected"}}`, key, nonce)).Code
	}
	if reply("wrong") != 409 || reply(x.Nonce) != 204 || reply(x.Nonce) != 409 {
		t.Fatal("invalid answer ownership")
	}
	if result := <-outcome; result.Status != "rejected" {
		t.Fatal(result)
	}
	closeTurn()
	if post(poll).Code != 404 {
		t.Fatal("stale mailbox")
	}
	if _, err = store.SetEnabled(row.ID, row.SHA256, false); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err = s.prepareExtensionTurn(&submission, "sid", cwd); err == nil {
		t.Fatal("revoked extension")
	}
}

func TestExtensionEditorRejectsOversizedDecodedOutput(t *testing.T) {
	s := &Server{mux: http.NewServeMux()}
	s.registerExtensionRoutes()
	body := fmt.Sprintf(`{"key":%q,"nonce":"nonce","result":{"status":"handled","output":%q}}`, strings.Repeat("a", 64), strings.Repeat("x", (1<<20)+1))
	r := httptest.NewRequest("POST", "/coddy/extensions/ide/editor", strings.NewReader(body))
	w := httptest.NewRecorder()
	s.mux.ServeHTTP(w, r)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("oversized decoded output: got %d, want %d", w.Code, http.StatusBadRequest)
	}
}

func installEditorFixture(t *testing.T, home string) extensions.Entry {
	t.Helper()
	return installSubmissionFixture(t, home, "ide", false)
}

func installSubmissionFixture(t *testing.T, home, id string, manage bool) extensions.Entry {
	t.Helper()
	var buf bytes.Buffer
	writer := zip.NewWriter(&buf)
	for name, text := range map[string]string{
		"manifest.json": `{"api":4,"id":"ide","name":"IDE","version":"1","permissions":["context.submit","tools.execute"],"ui":{"entry":"main.js"},"contributes":{"tool_executors":[{"id":"native","handler":"editor","tools":["write","read"]}]}}`,
		"main.js":       "export {}",
	} {
		if name == "manifest.json" {
			text = strings.Replace(text, `"id":"ide"`, `"id":"`+id+`"`, 1)
			if manage {
				text = strings.Replace(text, `"context.submit"`, `"context.submit","context.manage"`, 1)
			}
		}
		f, err := writer.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = f.Write([]byte(text)); err != nil {
			t.Fatal(err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	store := extensions.NewStore(home)
	row, err := store.Install(buf.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	if _, err = store.SetEnabled(row.ID, row.SHA256, true); err != nil {
		t.Fatal(err)
	}
	return row
}

func TestExtensionContextPolicy(t *testing.T) {
	cfg := &config.Config{}
	cfg.Paths.Home = t.TempDir()
	s := &Server{}
	s.cfgAt.Store(cfg)
	first := installSubmissionFixture(t, cfg.Paths.Home, "first", true)
	second := installSubmissionFixture(t, cfg.Paths.Home, "second", true)
	editor := installEditorFixture(t, cfg.Paths.Home)
	var turn extensionTurn
	raw := fmt.Sprintf(`{"policies":[{"id":"first","sha256":"%s","allowOnly":["read","write"],"catalog":{"strategy":"lazy"}},{"id":"second","sha256":"%s","allowOnly":["grep","read"],"profile":{"id":"light","system":"Hello"}}]}`, first.SHA256, second.SHA256)
	if err := json.Unmarshal([]byte(raw), &turn); err != nil {
		t.Fatal(err)
	}
	p, r, err := s.extensionPolicy(&turn)
	if err != nil || p.Catalog == nil || p.Profile == nil || !r.Allows("read") || r.Allows("write") || r.Allows("grep") {
		t.Fatalf("bad intersection: %+v %+v %v", p, r, err)
	}
	turn.Policies[0].AllowOnly = []string{}
	if _, r, err = s.extensionPolicy(&turn); err != nil || r.Allows("read") {
		t.Fatal("empty list widened", err)
	}
	for _, invalid := range []extensionPolicy{
		{ID: first.ID, SHA: "stale"},
		{ID: editor.ID, SHA: editor.SHA256},
		{ID: first.ID, SHA: first.SHA256, AllowOnly: []string{"*"}},
		{ID: first.ID, SHA: first.SHA256, ContextPolicy: agent.ContextPolicy{Catalog: &agent.CatalogOptions{Strategy: "lazy", DiscoveryTool: "write"}}},
		{ID: first.ID, SHA: first.SHA256, ContextPolicy: agent.ContextPolicy{Profile: &agent.PromptProfile{ID: "other", System: "Ambiguous"}}},
	} {
		turn.Policies[0] = invalid
		if _, _, err = s.extensionPolicy(&turn); err == nil {
			t.Fatalf("accepted %+v", invalid)
		}
	}
}
