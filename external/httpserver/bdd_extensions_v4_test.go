//go:build http

package httpserver

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/cucumber/godog"

	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/llm"
)

type editorModel struct {
	directRecordingProvider
	asked bool
}

func (p *editorModel) Stream(ctx context.Context, msgs []llm.Message, defs []llm.ToolDefinition, send func(llm.StreamChunk)) (*llm.Response, error) {
	if !p.asked {
		p.asked = true
		tc := llm.ToolCall{ID: "read1", Name: "read", InputJSON: `{"path":"sample.txt"}`}
		send(llm.StreamChunk{ToolCall: &tc})
		return &llm.Response{ToolCalls: []llm.ToolCall{tc}, StopReason: "tool_use"}, nil
	}
	return p.directRecordingProvider.Stream(ctx, msgs, defs, send)
}

func TestExtensionV4SubmissionFeature(t *testing.T) {
	suite := godog.TestSuite{Name: "extension-editor", Options: &godog.Options{Format: "pretty", Paths: []string{"../../features/extensions_v4.feature"}, TestingT: t, Strict: true}, ScenarioInitializer: func(sc *godog.ScenarioContext) {
		var s mcpE2EState
		var sha string
		var x editorExchange
		model := &editorModel{}
		key := strings.Repeat("c", 64)
		sc.After(func(ctx context.Context, _ *godog.Scenario, _ error) (context.Context, error) {
			s.close()
			return ctx, nil
		})
		sc.Step("^a workspace with a registered editor executor$", func() error {
			if err := s.reset(); err != nil {
				return err
			}
			if err := s.makeHome(); err != nil {
				return err
			}
			if err := os.WriteFile(filepath.Join(s.cwd, "sample.txt"), []byte("disk"), 0600); err != nil {
				return err
			}
			sha = installEditorFixture(t, s.home).SHA256
			cfg := &config.Config{Paths: config.Paths{Home: s.home, CWD: s.cwd}, Providers: []config.ProviderConfig{{Name: "fake", Type: "openai", APIKey: "test"}}, Models: []config.ModelEntry{{Model: "fake/model", MaxTokens: 200}}, Agent: config.Agent{Model: "fake/model"}}
			s.serve(cfg, model)
			return nil
		})
		sc.Step("^the model reads the selected document during a submission$", func() error {
			ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
			var turns sync.WaitGroup
			defer func() { cancel(); turns.Wait() }()
			post := func(path, body string) *httptest.ResponseRecorder {
				r := httptest.NewRequestWithContext(ctx, "POST", path, strings.NewReader(body))
				r.Header.Set("X-Coddy-Session-ID", "sess_editor")
				r.Header.Set("Content-Type", "application/json")
				w := httptest.NewRecorder()
				s.srv.Handler().ServeHTTP(w, r)
				return w
			}
			data, _ := json.Marshal(s.cwd)
			body := fmt.Sprintf(`{"model":"agent","input":"read sample","extension_turn":{"session_id":"sess_editor","workspace":%s,"contexts":[{"id":"ide","sha256":"%s","text":"selection-marker"}],"editor":{"id":"ide","sha256":"%s","executor":"native","key":"%s"}}}`, data, sha, sha, key)
			done := make(chan *httptest.ResponseRecorder, 1)
			turns.Go(func() { done <- post("/v1/responses", body) })
			const path = "/coddy/extensions/ide/editor"
			for {
				select {
				case <-ctx.Done():
					return ctx.Err()
				case w := <-done:
					return fmt.Errorf("turn completed before delegation: %d %s", w.Code, w.Body.String())
				case <-time.After(10 * time.Millisecond):
				}
				w := post(path, `{"key":"`+key+`"}`)
				if w.Code == 404 {
					continue
				}
				if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &x) != nil {
					return fmt.Errorf("poll: %d %s", w.Code, w.Body.String())
				}
				break
			}
			reply := fmt.Sprintf(`{"key":"%s","nonce":"%s","result":{"status":"handled","output":"editor-marker","version":"%s"}}`, key, x.Nonce, x.Call.Preview.Version)
			if w := post(path, reply); w.Code != 204 {
				return fmt.Errorf("answer: %d", w.Code)
			}
			select {
			case <-ctx.Done():
				return ctx.Err()
			case w := <-done:
				if w.Code != 200 {
					return fmt.Errorf("turn: %d %s", w.Code, w.Body.String())
				}
			}
			return nil
		})
		sc.Step("^the editor receives the disk preview and the model receives the editor result$", func() error {
			var selected, result bool
			for _, msg := range model.lastCall() {
				if msg.Ephemeral && strings.Contains(msg.Content, "selection-marker") {
					selected = true
				}
				if msg.Role == llm.RoleTool && strings.Contains(msg.Content, "editor-marker") {
					result = true
				}
			}
			if x.Call.Preview.Before != "disk" || !selected || !result {
				return fmt.Errorf("preview %q, selected %t, tool response %t", x.Call.Preview.Before, selected, result)
			}
			return nil
		})
		sc.Step("^the selection is absent from the saved conversation$", func() error {
			st := s.mgr.SessionByID("sess_editor")
			data, err := json.Marshal(st.GetMessages())
			if err != nil {
				return err
			}
			if bytes.Contains(data, []byte("selection-marker")) || st.GetSurfaceTurnContext() != "" {
				return fmt.Errorf("retained editor selection")
			}
			return nil
		})
	}}
	if suite.Run() != 0 {
		t.Fatal("editor feature failed")
	}
}
