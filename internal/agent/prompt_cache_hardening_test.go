package agent

import (
	"fmt"
	"path/filepath"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/acp"
	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/llm"
	"github.com/EvilFreelancer/coddy-agent/internal/session"
)

func TestPromptCacheFailedModelSwitchKeepsAcceptedAgeWindow(t *testing.T) {
	for _, accepted := range []int{100, 1000000} {
		t.Run(fmt.Sprint(accepted), func(t *testing.T) {
			off, minBytes := false, 1
			requested := 100
			if accepted == requested {
				requested = 1000000
			}
			cfg := &config.Config{
				Providers:  []config.ProviderConfig{{Name: "stub", Type: "openai", APIKey: "fixture"}},
				Models:     []config.ModelEntry{{Model: "stub/accepted", MaxContextTokens: accepted}, {Model: "stub/unavailable", MaxContextTokens: requested}},
				Agent:      config.Agent{Model: "stub/accepted", MaxTurns: 3},
				Tools:      config.Tools{PermissionMode: config.PermModeBypass},
				Compaction: config.Compaction{AutoEnabled: &off, ResultEviction: config.ResultEviction{MinResultBytes: &minBytes}},
			}
			st := &session.State{ID: "failed-switch", CWD: t.TempDir(), Mode: session.ModeAgent}
			for _, msg := range listingGateHistory() {
				st.AddMessage(msg)
			}
			p := scripted(
				func(_ []llm.Message, _ []llm.ToolDefinition, _ func(llm.StreamChunk)) *llm.Response {
					st.SetSelectedModelID("stub/unavailable")
					return &llm.Response{ToolCalls: []llm.ToolCall{{ID: "glob", Name: "glob", InputJSON: `{"pattern":"*.none"}`}}, StopReason: "tool_use"}
				}, answerStep("done"),
			)
			ag := NewAgent(cfg, st, resumePermissionSender{}, nil)
			attempts := 0
			ag.SetProviderFactory(func(in llm.ProviderInput) (llm.Provider, error) {
				if in.Model == "unavailable" {
					attempts++
					return nil, fmt.Errorf("fixture provider unavailable")
				}
				return p, nil
			})
			if _, err := ag.Run(t.Context(), []acp.ContentBlock{{Type: acp.ContentTypeText, Text: "inspect the sources"}}); err != nil {
				t.Fatal(err)
			}
			if attempts == 0 || len(p.requests) != 2 {
				t.Fatalf("failed builds=%d, requests=%d", attempts, len(p.requests))
			}
			if first, second := contentByID(p.requests[0], "r0"), contentByID(p.requests[1], "r0"); first == "" || first != second || evicted(first) != (accepted == 100) {
				t.Fatalf("accepted provider changed old read after failed switch: evicted before=%t after=%t", evicted(first), evicted(second))
			}
		})
	}
}

func TestPromptCacheStructuredGrepIgnoresHookText(t *testing.T) {
	root := filepath.Join(testCWD, "pkg")
	grep := toolResult("g", grepBody("actual", filepath.Join(root, "real.go"))+"\n"+filepath.Join(testCWD, "elsewhere.go")+":9:looks like a result")
	grep.FileObservationPaths = &[]string{root}
	w := toolResult("w", "write result")
	opts := defaultOpts()
	opts.StaleReadGrepOnly = true
	for _, path := range []string{"elsewhere.go", filepath.Join("pkg", "new.go")} {
		w.FileMutationPaths = &[]string{filepath.Join(testCWD, path)}
		out := pruneToolResults([]llm.Message{asstGrep("g", "actual", "pkg", true), grep, asstWrite("w", "write", path), w}, opts)
		if got := evicted(contentByID(out, "g")); got != (path != "elsewhere.go") {
			t.Errorf("%q: stale=%t", path, got)
		}
	}
}

func TestPromptCacheCompactionReprojectsWithAcceptedBudgetAndCurrentFreshness(t *testing.T) {
	st := seededCompactState(t, 2)
	ag := compactTestAgent(t, st, config.Compaction{}, nil)
	window := listingGateHistory()
	send := session.TurnSend{Model: "fake/model", System: llm.Message{Role: llm.RoleSystem, Content: pcTurnSystem}, EvictionWindow: 1000000}
	// The current selection can differ from the accepted transport after a
	// failed model switch. Its smaller budget must not batch away old reads.
	ag.cfg.Models[0].MaxContextTokens = 100
	cut := len(window)
	check := func(wantEvicted bool) {
		t.Helper()
		req := ag.cachedCompactionRequest(send, cachedFoldSpec{Window: window, Cut: cut})
		if got := contentByID(req, "r0"); got == "" || evicted(got) != wantEvicted {
			t.Fatalf("compaction read present=%t, evicted=%t, want evicted=%t", got != "", evicted(got), wantEvicted)
		}
	}
	check(false)
	// The mutation comes after the cut. Reprojection still sees it and does
	// not reuse the older read under the original cache prefix.
	for i := range window {
		if window[i].ToolCallID == "r0" {
			window[i].FileObservationPaths = &[]string{filepath.Join(st.CWD, "file_0.go")}
		}
	}
	result := toolResult("write-after-cut", "wrote new content")
	result.FileMutationPaths = &[]string{filepath.Join(st.CWD, "file_0.go")}
	window = append(window, asstWrite("write-after-cut", "write", "file_0.go"), result)
	check(true)
	off := false
	ag.cfg.Compaction.ResultEviction.Enabled = &off
	check(false)
}

func TestPromptCacheSameSelectorImageOptOut(t *testing.T) {
	st := seededCompactState(t, 2)
	rows := st.GetMessages()
	rows[0].ImageParts = []llm.ImagePart{imagePart("prior.png")}
	st.ReplaceMessagesWithoutPersist(rows)
	ag := compactTestAgent(t, st, config.Compaction{}, nil)
	off := false
	ag.cfg.Compaction.AutoEnabled = &off
	ag.cfg.Models[0].Multimodal = true
	next := *ag.cfg
	next.Models = append([]config.ModelEntry(nil), ag.cfg.Models...)
	next.Models[0].Multimodal = false
	hasImages := func(msgs []llm.Message) bool {
		for _, msg := range msgs {
			if len(msg.ImageParts) > 0 {
				return true
			}
		}
		return false
	}
	var beforeReload session.TurnSend
	p := scripted(func(msgs []llm.Message, _ []llm.ToolDefinition, _ func(llm.StreamChunk)) *llm.Response {
		if !hasImages(msgs) {
			t.Error("fixture did not send the historical image before opt-out")
		}
		var ok bool
		beforeReload, ok = st.TurnSend()
		if !ok {
			t.Error("no turn snapshot before reload")
		}
		ag.cfg = &next // The config reload callback installs this snapshot in place.
		return &llm.Response{ToolCalls: []llm.ToolCall{{ID: "glob", Name: "glob", InputJSON: `{"pattern":"*.none"}`}}, StopReason: "tool_use"}
	}, answerStep("done"))
	ag.SetProviderFactory(func(llm.ProviderInput) (llm.Provider, error) { return p, nil })
	if _, err := ag.Run(t.Context(), []acp.ContentBlock{{Type: acp.ContentTypeText, Text: "check again"}}); err != nil {
		t.Fatal(err)
	}
	t.Run("main", func(t *testing.T) {
		if len(p.requests) != 2 || hasImages(p.requests[1]) {
			t.Fatal("next main request did not honor opt-out")
		}
	})
	t.Run("suggestion", func(t *testing.T) {
		fork, _, ok := st.PromptSuggestionFork()
		if !ok || len(fork.Messages) == 0 || hasImages(fork.Messages) {
			t.Fatal("suggestion fork did not honor opt-out")
		}
	})
	t.Run("cached fold", func(t *testing.T) {
		req := ag.cachedCompactionRequest(beforeReload, cachedFoldSpec{Window: st.GetMessages(), Cut: 2})
		if req == nil || hasImages(req) {
			t.Fatal("cached fold did not honor opt-out")
		}
	})
}

func TestPromptCacheEarlyInvalidationNeedsRecordedObservationAcrossWorkspaces(t *testing.T) {
	oldRoot, newRoot := t.TempDir(), t.TempDir()
	for _, kind := range []string{"read", "grep"} {
		t.Run(kind, func(t *testing.T) {
			path := "pkg/file.go"
			result := toolResult("observation", bigBody("relative observation"))
			call := asstRead("observation", path, 0, 0, true)
			scope := "pkg/file.go"
			if kind == "grep" {
				call = asstGrep("observation", "fixture", "pkg", true)
				scope = "pkg"
			}
			write := toolResult("write", "wrote new content")
			write.FileMutationPaths = &[]string{filepath.Join(newRoot, path)}
			opts := defaultOpts()
			opts.CWD = newRoot
			check := func(early, want bool) {
				t.Helper()
				opts.StaleReadGrepOnly = early
				out := pruneToolResults([]llm.Message{call, result, asstWrite("write", "write", path), write}, opts)
				if got := evicted(contentByID(out, "observation")); got != want {
					t.Errorf("early=%t: evicted=%t, want %t", early, got, want)
				}
			}
			check(true, false) // Legacy relative path belongs to an unknown workspace.
			check(false, true) // The open age gate preserves the old lexical fallback.
			result.FileObservationPaths = &[]string{filepath.Join(oldRoot, scope)}
			check(true, false)
			result.FileObservationPaths = &[]string{filepath.Join(newRoot, scope)}
			check(true, true)
		})
	}
}
