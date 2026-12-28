//go:build http

package httpserver

import (
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/acp"
	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/llm"
	"github.com/EvilFreelancer/coddy-agent/internal/permission"
	"github.com/EvilFreelancer/coddy-agent/internal/session"
)

func TestHTTPResumePersistentToolPermission(t *testing.T) {
	const tool = "send_message_to_user_async"
	for _, tc := range []struct {
		name, reasoning, option, toolset, want string
	}{
		{"approved", "persistent", "allow", "", `{"accepted":true}`},
		{"rejected", "persistent", "reject", "", session.ToolResultDeniedByUser},
		{"no longer persistent", "high", "allow", "", "requires Codex Persistent mode"},
		{"excluded by toolset", "persistent", "allow", "exclude-progress", fmt.Sprintf(session.ToolResultToolsetFormat, tool, "exclude-progress")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const sid, callID = "sess_persistent_resume", "call_progress"
			const args = `{"message":"Approved progress update."}`
			const model = "fixture/model"
			off := false
			cfg := &config.Config{
				Paths:      config.Paths{Home: t.TempDir(), CWD: t.TempDir()},
				Providers:  []config.ProviderConfig{{Name: "fixture", Type: "codex", Proxy: "none", UsageLimitsPanel: &off}},
				Models:     []config.ModelEntry{{Model: model, MaxTokens: 4096, ReasoningLevels: &[]string{"high", "persistent"}, ReasoningDefault: tc.reasoning, Toolset: tc.toolset}},
				Toolsets:   []config.Toolset{{Name: "exclude-progress", DisallowedTools: []string{tool}}},
				Agent:      config.Agent{Model: model, PromptSuggestions: &off},
				Tools:      config.Tools{PermissionMode: config.PermModeAsk},
				Compaction: config.Compaction{AutoEnabled: &off},
			}
			store := &session.FileStore{Root: t.TempDir()}
			sd, err := store.EnsureLayout(sid)
			if err != nil {
				t.Fatal(err)
			}
			st := &session.State{
				ID: sid, CWD: cfg.Paths.CWD, Mode: session.ModeAgent, SessionDir: sd,
				Messages: []llm.Message{
					{Role: llm.RoleUser, Content: "Send a progress update."},
					{Role: llm.RoleAssistant, ToolCalls: []llm.ToolCall{{ID: callID, Name: tool, InputJSON: args}}},
				},
			}
			if err := store.Save(st); err != nil {
				t.Fatal(err)
			}
			if err := session.WriteToolCallArgs(sd, callID, args); err != nil {
				t.Fatal(err)
			}
			if err := session.WritePendingPermission(sd, acp.PermissionRequestParams{
				SessionID: sid,
				ToolCall:  acp.PermissionToolCall{ToolCallID: callID, Name: tool, Status: "pending"},
				Options:   permission.Options(tool, args),
			}, tool, args); err != nil {
				t.Fatal(err)
			}

			log := slog.New(slog.DiscardHandler)
			mgr := session.NewManager(cfg, noopSender{}, nil, log, cfg.Paths.CWD, store)
			t.Cleanup(mgr.CloseMCP)
			srv := New(cfg, mgr, log, cfg.Paths.CWD)
			srv.agentProviderFactory = func(llm.ProviderInput) (llm.Provider, error) {
				return fakeProvider{reply: "Continued after the permission answer."}, nil
			}
			body := fmt.Sprintf(`{"toolCallId":%q,"optionId":%q}`, callID, tc.option)
			req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/coddy/sessions/"+sid+"/permission", strings.NewReader(body))
			res := httptest.NewRecorder()
			srv.Handler().ServeHTTP(res, req)
			srv.waitPermissionResumeDrained()
			if res.Code != http.StatusNoContent {
				t.Fatalf("permission answer: HTTP %d: %s", res.Code, res.Body)
			}
			if session.PendingPermissionHeld(sd) {
				t.Fatal("permission gate was not cleared")
			}
			loaded := mgr.SessionByID(sid)
			if loaded == nil {
				t.Fatal("persisted session was not loaded")
			}
			var results []string
			for _, msg := range loaded.GetMessages() {
				if msg.Role == llm.RoleTool && msg.ToolCallID == callID {
					results = append(results, msg.Content)
				}
			}
			if len(results) != 1 || !strings.Contains(results[0], tc.want) {
				t.Fatalf("tool results = %q, want exactly one containing %q", results, tc.want)
			}
		})
	}
}
