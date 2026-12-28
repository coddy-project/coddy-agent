//go:build http

package httpserver

import (
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/llm"
	"github.com/EvilFreelancer/coddy-agent/internal/session"
)

func TestCodexReasoningValidationUsesAwaitSnapshot(t *testing.T) {
	for _, name := range []string{"chat", "patch"} {
		t.Run(name, func(t *testing.T) {
			home := t.TempDir()
			t.Setenv("CODEX_HOME", home)
			cfg := &config.Config{
				Paths:     config.Paths{Home: home},
				Providers: []config.ProviderConfig{{Name: "cdx", Type: "codex"}},
				Models:    []config.ModelEntry{{Model: "cdx/test"}},
				Agent:     config.Agent{Model: "cdx/test"},
			}
			mgr := session.NewManager(cfg, noopSender{}, nil, slog.Default(), home, &session.FileStore{Root: filepath.Join(home, "sessions")})
			srv := New(cfg, mgr, slog.Default(), home)
			srv.makeLLMFromYAML = func(*config.Config, string, llm.RequestOptions) (llm.Provider, error) {
				return &directRecordingProvider{}, nil
			}
			if name == "patch" {
				// Start with an empty listing so the PATCH has to fetch its own.
				mgr.SetContextWindowLister(func(context.Context, llm.ProviderInput) ([]llm.ModelEntry, error) { return nil, nil }, nil)
				if _, err := mgr.EnsureHTTPSession(t.Context(), "snapshot-test", home); err != nil {
					t.Fatal(err)
				}
			}
			mgr.SetContextWindowLister(func(context.Context, llm.ProviderInput) ([]llm.ModelEntry, error) {
				// Swap only the HTTP snapshot between the lookup and validation.
				next := *cfg
				next.Models = []config.ModelEntry{{Model: "cdx/test", ReasoningLevels: &[]string{}}}
				srv.ReplaceConfig(&next)
				levels := []string{"high"}
				return []llm.ModelEntry{{ID: "test", ReasoningLevels: &levels}}, nil
			}, nil)
			w := httptest.NewRecorder()
			if name == "patch" {
				req := httptest.NewRequest(http.MethodPatch, "/coddy/sessions/snapshot-test", strings.NewReader(`{"selectedReasoning":"high"}`))
				req.SetPathValue("id", "snapshot-test")
				srv.coddySessionPatch(w, req)
			} else {
				req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(`{"model":"cdx/test","messages":[{"role":"user","content":"hi"}],"reasoning_effort":"high"}`))
				srv.handleChatCompletions(w, req)
			}
			if w.Code != http.StatusOK || srv.activeCfg() == cfg {
				t.Fatalf("expected successful request across reload, got %d: %s", w.Code, w.Body.String())
			}
		})
	}
}
