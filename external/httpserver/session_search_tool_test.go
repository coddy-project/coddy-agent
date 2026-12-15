//go:build http

package httpserver

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/acp"
	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/llm"
	"github.com/EvilFreelancer/coddy-agent/internal/session"
)

type searchTestProvider struct {
	result  string
	offered bool
}

func (p *searchTestProvider) Complete(ctx context.Context, m []llm.Message, tools []llm.ToolDefinition) (*llm.Response, error) {
	return p.Stream(ctx, m, tools, func(llm.StreamChunk) {})
}

func (p *searchTestProvider) Stream(_ context.Context, m []llm.Message, tools []llm.ToolDefinition, emit func(llm.StreamChunk)) (*llm.Response, error) {
	callID := "search-call"
	for _, msg := range m {
		if msg.Role == llm.RoleUser && strings.Contains(msg.Content, "resume-via-gateway") {
			callID = "gateway-search-call"
		}
	}
	for _, msg := range m {
		if msg.Role == llm.RoleTool && msg.ToolCallID == callID {
			p.result = msg.Content
			emit(llm.StreamChunk{TextDelta: "done"})
			return &llm.Response{Content: "done", StopReason: "end_turn"}, nil
		}
	}
	if len(tools) == 0 {
		return &llm.Response{Content: "title", StopReason: "end_turn"}, nil
	}
	for _, def := range tools {
		if def.Name == "session_search" {
			p.offered = true
		}
	}
	call := llm.ToolCall{ID: callID, Name: "session_search", InputJSON: `{"query":"needle"}`}
	emit(llm.StreamChunk{ToolCall: &call})
	return &llm.Response{ToolCalls: []llm.ToolCall{call}, StopReason: "tool_use"}, nil
}

func TestSessionSearchResponsesTurn(t *testing.T) {
	for _, tc := range []struct {
		name    string
		web     bool
		origin  string
		allowed bool
	}{
		{"web", true, "", true},
		{"api", false, "", false},
		{"gateway", true, session.GatewayOrigin("telegram"), false},
		{"print", true, session.PrintOrigin, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var s mcpE2EState
			if err := s.reset(); err != nil {
				t.Fatal(err)
			}
			defer s.close()
			if err := s.makeHome(); err != nil {
				t.Fatal(err)
			}
			p := &searchTestProvider{}
			cfg := &config.Config{
				Paths:     config.Paths{Home: s.home, CWD: s.cwd},
				Providers: []config.ProviderConfig{{Name: "fake", Type: "openai", APIKey: "test"}},
				Models:    []config.ModelEntry{{Model: "fake/test", MaxTokens: 200, MaxContextTokens: 200000}},
				Agent:     config.Agent{Model: "fake/test"},
				Tools:     config.Tools{PermissionMode: config.PermModeBypass},
			}
			s.serve(cfg, p)
			fs := s.mgr.FileStore()
			dir, err := fs.EnsureLayout("sess_target")
			if err != nil {
				t.Fatal(err)
			}
			st := &session.State{ID: "sess_target", CWD: s.cwd, SessionDir: dir, Mode: session.ModeAgent}
			st.SetTitlePinned("Target")
			st.AddMessage(llm.Message{Role: llm.RoleUser, Content: "needle"})
			if err := fs.Save(st); err != nil {
				t.Fatal(err)
			}
			if tc.origin != "" {
				callerDir, err := fs.EnsureLayout("sess_caller")
				if err != nil {
					t.Fatal(err)
				}
				caller := &session.State{ID: "sess_caller", CWD: s.cwd, SessionDir: callerDir, Mode: session.ModeAgent}
				caller.SetOriginWithoutPersist(tc.origin)
				if err := fs.Save(caller); err != nil {
					t.Fatal(err)
				}
			}
			body := `{"model":"agent","input":"search","stream":false}`
			if tc.web {
				body = `{"model":"agent","input":"search","stream":true,"metadata":{"surface":"webui"}}`
			}
			req, err := http.NewRequest(http.MethodPost, s.ts.URL+"/v1/responses", strings.NewReader(body))
			if err != nil {
				t.Fatal(err)
			}
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("X-Coddy-Session-ID", "sess_caller")
			res, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			defer func() {
				if err := res.Body.Close(); err != nil {
					t.Error(err)
				}
			}()
			b, err := io.ReadAll(res.Body)
			if err != nil {
				t.Fatal(err)
			}
			if res.StatusCode != 200 {
				t.Fatalf("status %d: %s", res.StatusCode, b)
			}
			if !p.offered {
				t.Fatal("missing session_search from the stable agent offer")
			}
			if tc.allowed && !strings.Contains(p.result, "sess_target") {
				t.Fatalf("missing target: %q, response %s", p.result, b)
			}
			if !tc.allowed && !strings.Contains(p.result, "unavailable") {
				t.Fatalf("API not denied: %q, response %s", p.result, b)
			}
			if tc.allowed {
				// A gateway can continue a local session without changing its origin.
				_, err := s.mgr.HandleSessionPromptWithSender(t.Context(), acp.SessionPromptParams{
					SessionID: "sess_caller", Prompt: []acp.ContentBlock{{Type: "text", Text: "resume-via-gateway"}},
				}, noopSender{}, &session.PromptRunOpts{SkipUsagePublish: true, SurfaceSystemPrompt: "Telegram"})
				if err != nil {
					t.Fatal(err)
				}
				if !strings.Contains(p.result, "unavailable") {
					t.Fatalf("resumed session inherited search access: %q", p.result)
				}
			}
		})
	}
}
