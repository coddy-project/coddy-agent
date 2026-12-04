package agent

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/acp"
	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/llm"
	"github.com/EvilFreelancer/coddy-agent/internal/logger"
	"github.com/EvilFreelancer/coddy-agent/internal/session"
)

func TestPromptCacheCodexDiagnosticComponentOnly(t *testing.T) {
	t.Setenv("CODDY_CODEX_CACHE_DIAGNOSTICS", "1")
	srv, bodies := newWireCapture(t, "codex")
	provider := newPairingWireProvider(t, "codex", srv.URL)
	path := filepath.Join(t.TempDir(), "cache.log")
	log, closer, err := logger.New(config.Logger{
		Level: config.LogLevelInfo, Format: config.LogFormatJSON, Outputs: []string{config.LogOutputFile}, File: path,
		Levels: []config.LoggerComponentLevel{{Component: logger.ComponentAgentCodexCache, Level: config.LogLevelDebug}},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := closer.Close(); err != nil {
			t.Error(err)
		}
	})
	cfg := &config.Config{
		Providers: []config.ProviderConfig{{Name: "codex", Type: "codex", Proxy: "none"}},
		Models:    []config.ModelEntry{{Model: "codex/test-model", MaxContextTokens: 128000}},
		Agent:     config.Agent{Model: "codex/test-model", MaxTurns: 2},
	}
	cfg.Prompts.ApplyDefaults()
	for i := range 2 {
		state := &session.State{ID: fmt.Sprintf("sess_private_%d", i), Mode: session.ModeAgent, CWD: t.TempDir()}
		ag := NewAgent(cfg, state, resumePermissionSender{}, log)
		ag.SetProviderFactory(func(llm.ProviderInput) (llm.Provider, error) { return provider, nil })
		if _, err := ag.Run(t.Context(), []acp.ContentBlock{{Type: acp.ContentTypeText, Text: "private-prompt"}}); err != nil {
			t.Fatal(err)
		}
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	seen := make(map[uint64]map[string]bool)
	for _, line := range bytes.Split(bytes.TrimSpace(data), []byte("\n")) {
		var r struct {
			Message   string `json:"msg"`
			Component string `json:"component"`
			ID        uint64 `json:"call_id"`
		}
		if err := json.Unmarshal(line, &r); err != nil {
			t.Fatal(err)
		}
		switch r.Message {
		case "llm request latency", "llm call usage", "llm call finished":
			t.Fatalf("ordinary agent debug enabled: %s", r.Message)
		case "codex cache projection", "codex cache wire", "codex cache usage":
			if r.ID == 0 || r.Component != logger.ComponentAgentCodexCache || bytes.Contains(line, []byte("private")) {
				t.Fatalf("invalid diagnostic correlation or scope: %s", r.Message)
			}
			if seen[r.ID] == nil {
				seen[r.ID] = make(map[string]bool)
			}
			if seen[r.ID][r.Message] {
				t.Fatalf("repeated %s for call %d", r.Message, r.ID)
			}
			seen[r.ID][r.Message] = true
		}
	}
	if len(seen) != 2 || len(bodies()) != 2 {
		t.Fatalf("got %d distinct call IDs for %d sends, want two", len(seen), len(bodies()))
	}
	for id, events := range seen {
		if len(events) != 3 {
			t.Errorf("call %d has %v; want projection, wire and usage", id, events)
		}
	}
}

func TestPromptCacheCodexDiagnosticFiveToSix(t *testing.T) {
	for _, tc := range []struct {
		name, gate, change, before, after string
		window, common, age               int
		tail                              string
	}{
		{"eviction", "threshold", "rewritten", "function_call_output", "function_call_output", 100, 2, 4, ""},
		{"append", "below_threshold", "extended", "none", "function_call", 1000000, 11, 0, ""},
		{"moving tail", "below_threshold", "rewritten", "message", "function_call", 1000000, 11, 0, "private-tail-sentinel"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv, bodies := newWireCapture(t, "codex")
			provider := newPairingWireProvider(t, "codex", srv.URL)
			on, keep, minimum, percent := true, 2, 80, 50
			cfg := &config.Config{
				Models: []config.ModelEntry{{Model: "codex/test-model", MaxContextTokens: tc.window}},
				Agent:  config.Agent{Model: "codex/test-model"},
				Compaction: config.Compaction{ResultEviction: config.ResultEviction{
					Enabled: &on, KeepRecent: &keep, MinResultBytes: &minimum, StartPercent: &percent,
				}},
			}
			var logs bytes.Buffer
			ag := NewAgent(cfg, &session.State{ID: "private-session-sentinel", CWD: t.TempDir()}, resumePermissionSender{},
				slog.New(slog.NewJSONHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
			transport := llmTransport{in: llm.ProviderInput{Type: "codex"}}
			history := []llm.Message{{Role: llm.RoleSystem, Content: "private-instructions-sentinel"}, {Role: llm.RoleUser, Content: "private-user-sentinel"}}
			for i := range 6 {
				id, path := fmt.Sprintf("private-call-sentinel-%d", i), fmt.Sprintf("private-path-sentinel-%d", i)
				history = append(history, asstRead(id, path, 0, 0, false), toolResult(id, strings.Repeat("private-output-sentinel\n", 20)))
			}
			original := append([]llm.Message(nil), history...)
			for _, enabled := range []string{"", "1"} {
				t.Setenv("CODDY_CODEX_CACHE_DIAGNOSTICS", enabled)
				d := llm.NewCodexCacheDiagnostics(t.Context(), ag.cacheLog)
				for step, n := range []int{12, 14} {
					id := uint64(step + 41)
					ctx, call := d.Begin(t.Context(), id, step, 0, true)
					projected := ag.codexProjection(ctx, d, transport, history[:n], id)
					if _, err := provider.Complete(ctx, withTurnContext(projected, tc.tail), nil); err != nil {
						t.Fatal(err)
					}
					call.Finish(true)
				}
				if enabled == "" && logs.Len() != 0 {
					t.Fatal("diagnostic records while disabled")
				}
			}
			wire := bodies()
			if len(wire) != 4 || !bytes.Equal(wire[0], wire[2]) || !bytes.Equal(wire[1], wire[3]) || !reflect.DeepEqual(history, original) {
				t.Fatal("diagnostics changed send count, encoded request or history")
			}
			if strings.Contains(logs.String(), "private-") {
				t.Fatal("diagnostic records contain private fixture data")
			}
			lines := strings.Split(strings.TrimSpace(logs.String()), "\n")
			if len(lines) != 4 {
				t.Fatalf("got %d diagnostic records, want 4", len(lines))
			}
			for i, want := range []map[string]any{
				{"msg": "codex cache projection", "call_id": 41., "working_window_source": "config", "working_window_tokens": float64(tc.window), "read_grep_gate": tc.gate, "read_age": 0.},
				{"msg": "codex cache wire", "call_id": 41., "status": "ok"},
				{"msg": "codex cache projection", "call_id": 42., "read_age": float64(tc.age), "read_stale": 0., "grep_age": 0., "listing_age": 0.},
				{"msg": "codex cache wire", "call_id": 42., "previous_call_id": 41., "common_items": float64(tc.common), "first_diff": float64(tc.common), "input_change": tc.change, "previous_type": tc.before, "current_type": tc.after, "instructions_changed": false, "tools_changed": false, "options_changed": false, "field_layout_changed": false},
			} {
				var got map[string]any
				if err := json.Unmarshal([]byte(lines[i]), &got); err != nil {
					t.Fatal(err)
				}
				for key, value := range want {
					if got[key] != value {
						t.Errorf("record %d %s = %v; want %v", i, key, got[key], value)
					}
				}
			}
		})
	}
}
