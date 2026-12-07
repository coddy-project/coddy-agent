//go:build http

package httpserver

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/extensions"
	"github.com/EvilFreelancer/coddy-agent/internal/session"
)

func TestExtensionActionHTTPAPI(t *testing.T) {
	home, cwd := t.TempDir(), t.TempDir()
	if err := os.WriteFile(filepath.Join(cwd, "go.mod"), []byte("module fixture"), 0o600); err != nil {
		t.Fatal(err)
	}
	manifest := `{"api":2,"id":"actions","name":"Actions","version":"1","permissions":["tools.call","sessions.append","questions.ask","questions.answer"],"grants":{"tools":{"allow":["read"]}},"contributes":{}}`
	var archive bytes.Buffer
	writer := zip.NewWriter(&archive)
	file, err := writer.Create("manifest.json")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := file.Write([]byte(manifest)); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	store := extensions.NewStore(home)
	entry, err := store.Install(archive.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.SetEnabled(entry.ID, entry.SHA256, true); err != nil {
		t.Fatal(err)
	}
	cfg := &config.Config{Paths: config.Paths{Home: home, CWD: cwd}}
	mgr := session.NewManager(cfg, noopSender{}, nil, slog.Default(), cwd, nil)
	server := &Server{mux: http.NewServeMux(), mgr: mgr, log: slog.Default()}
	server.cfgAt.Store(cfg)
	server.registerExtensionRoutes()
	request := func(path string, body []byte) *httptest.ResponseRecorder {
		recorder := httptest.NewRecorder()
		request := httptest.NewRequest(http.MethodPost, path, bytes.NewReader(body))
		server.authGate(server.mux).ServeHTTP(recorder, request)
		return recorder
	}
	if _, err := mgr.EnsureHTTPSession(context.Background(), "sess_actions", cwd); err != nil {
		t.Fatal(err)
	}
	response := request("/coddy/extensions/actions/tools/call", []byte(`{"sha256":"`+entry.SHA256+`","session_id":"sess_actions","name":"read","arguments":{"path":"go.mod"}}`))
	if response.Code != 200 || !bytes.Contains(response.Body.Bytes(), []byte("module fixture")) {
		t.Fatalf("tool call: %d %s", response.Code, response.Body)
	}
	response = request("/coddy/sessions/sess_actions/messages/append", []byte(`{"sha256":"`+entry.SHA256+`","extension":"actions","role":"user","content":"from extension"}`))
	if response.Code != 200 {
		t.Fatalf("append: %d %s", response.Code, response.Body)
	}
	state, err := mgr.LoadHTTPSession(context.Background(), "sess_actions")
	if err != nil || state == nil {
		t.Fatal(err)
	}
	messages := state.GetMessages()
	if len(messages) == 0 || messages[len(messages)-1].Content != "from extension" {
		t.Fatalf("messages: %+v", messages)
	}
	events, unsubscribe := extensions.EventBusForHome(home).Subscribe()
	defer unsubscribe()
	questionDone := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		questionDone <- request("/coddy/extensions/actions/questions/ask", []byte(`{"sha256":"`+entry.SHA256+`","session_id":"sess_actions","payload":{"questions":[{"question":"Continue?"}],"timeout_ms":3000}}`))
	}()
	var requestID string
	for requestID == "" {
		select {
		case event := <-events:
			if event.Type != "question.asked" {
				continue
			}
			var payload struct {
				RequestID string `json:"request_id"`
			}
			if err := json.Unmarshal(event.Data, &payload); err != nil {
				t.Fatal(err)
			}
			requestID = payload.RequestID
		case <-time.After(3 * time.Second):
			t.Fatal("question was not published")
		}
	}
	response = request("/coddy/extensions/actions/questions/answer", []byte(`{"sha256":"`+entry.SHA256+`","session_id":"sess_actions","request_id":"`+requestID+`","payload":{"answers":[["yes"]]}}`))
	if response.Code != 200 {
		t.Fatalf("answer: %d %s", response.Code, response.Body)
	}
	select {
	case answer := <-questionDone:
		if answer.Code != 200 || !bytes.Contains(answer.Body.Bytes(), []byte(`"yes"`)) {
			t.Fatalf("question: %d %s", answer.Code, answer.Body)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("question ask did not finish")
	}
}
