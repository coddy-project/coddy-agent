package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/tidwall/gjson"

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

func TestPromptCacheCodexDiagnosticConsecutiveUserTurns(t *testing.T) {
	srv, bodies := newWireCapture(t, "codex")
	provider := newPairingWireProvider(t, "codex", srv.URL)
	cfg := &config.Config{
		Providers: []config.ProviderConfig{{Name: "codex", Type: "codex", Proxy: "none"}},
		Models:    []config.ModelEntry{{Model: "codex/test-model", MaxContextTokens: 128000}},
		Agent:     config.Agent{Model: "codex/test-model", MaxTurns: 2},
	}
	cfg.Prompts.ApplyDefaults()
	var logs bytes.Buffer
	log := slog.New(slog.NewJSONHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	cwd := t.TempDir()
	for _, enabled := range []string{"", "1"} {
		t.Setenv("CODDY_CODEX_CACHE_DIAGNOSTICS", enabled)
		state := &session.State{ID: "private-session", Mode: session.ModeAgent, CWD: cwd}
		newAgent := func(st *session.State) *Agent {
			ag := NewAgent(cfg, st, resumePermissionSender{}, log)
			ag.clock = func() time.Time { return time.Unix(1, 0) }
			ag.SetProviderFactory(func(llm.ProviderInput) (llm.Provider, error) { return provider, nil })
			return ag
		}
		run := func(st *session.State, text string) {
			t.Helper()
			if _, err := newAgent(st).Run(t.Context(), []acp.ContentBlock{{Type: acp.ContentTypeText, Text: text}}); err != nil {
				t.Fatal(err)
			}
		}
		run(state, "private-first")
		// Even a parallel consumer using the exact same provider must not enter
		// this session's diagnostic sequence. A fresh State also cannot inherit it.
		if _, err := provider.Complete(t.Context(), []llm.Message{{Role: llm.RoleUser, Content: "private-auxiliary"}}, nil); err != nil {
			t.Fatal(err)
		}
		run(&session.State{ID: state.ID, Mode: state.Mode, CWD: cwd}, "private-other")
		run(state, "private-second")
	}
	wire := bodies()
	if len(wire) != 8 {
		t.Fatalf("got %d requests, want 8", len(wire))
	}
	for i := range 4 {
		if !bytes.Equal(wire[i], wire[i+4]) {
			t.Errorf("diagnostics changed outgoing body %d", i)
		}
	}
	type wireRecord struct {
		Message  string `json:"msg"`
		CallID   uint64 `json:"call_id"`
		Previous uint64 `json:"previous_call_id"`
		Scope    string `json:"comparison_scope"`
		Reason   string `json:"baseline_reason"`
		Elapsed  *int64 `json:"elapsed_ms"`
		Common   int    `json:"common_items"`
	}
	var records []wireRecord
	for _, line := range bytes.Split(bytes.TrimSpace(logs.Bytes()), []byte("\n")) {
		var r wireRecord
		if err := json.Unmarshal(line, &r); err != nil {
			t.Fatal(err)
		}
		if r.Message == "codex cache wire" {
			if bytes.Contains(line, []byte("private-")) {
				t.Fatal("private request data in diagnostic record")
			}
			records = append(records, r)
		}
	}

	if len(records) != 3 || records[0].Reason != "no_retained_baseline" || records[1].Previous != 0 {
		t.Fatalf("expected isolated first requests and no side-call record; got %+v", records)
	}
	if next := records[2]; next.Previous != records[0].CallID || next.Scope != "turn" || next.Elapsed == nil || *next.Elapsed < 0 || next.Common < 1 {
		t.Fatalf("second user turn did not compare to the first: %+v", next)
	}
}

func TestPromptCacheCodexDiagnosticManagedTurns(t *testing.T) {
	t.Setenv("CODDY_CODEX_CACHE_DIAGNOSTICS", "1")
	srv, _ := newWireCapture(t, "codex")
	provider := newPairingWireProvider(t, "codex", srv.URL)
	off := false
	root, cwd := t.TempDir(), t.TempDir()
	cfg := &config.Config{
		Paths:     config.Paths{Home: t.TempDir(), CWD: cwd},
		Providers: []config.ProviderConfig{{Name: "codex", Type: "codex", Proxy: "none", UsageLimitsPanel: &off}},
		Models:    []config.ModelEntry{{Model: "codex/test-model", MaxContextTokens: 128000, ReasoningLevels: &[]string{}}},
		Agent:     config.Agent{Model: "codex/test-model", MaxTurns: 2},
	}
	cfg.Prompts.ApplyDefaults()
	var logs bytes.Buffer
	log := slog.New(slog.NewJSONHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	sender := resumePermissionSender{}
	var first, other *session.Manager
	runner := func(ctx context.Context, st *session.State, prompt []acp.ContentBlock, sender acp.UpdateSender) (string, error) {
		ag := NewAgent(cfg, st, sender, log)
		ag.SetProviderFactory(func(llm.ProviderInput) (llm.Provider, error) { return provider, nil })
		ag.SetSubagentRuntime(first)
		if prompt[0].Text == "another human prompt" {
			// The queue is open, but the new turn has not sent anything yet.
			// The first request will consume this steer inside the ReAct loop.
			if _, err := st.EnqueueMessage("early steer"); err != nil {
				return "", err
			}
		}
		stop, err := ag.Run(ctx, prompt)
		if prompt[0].Text == "wake prompt" {
			if _, queueErr := st.EnqueueMessage("late wake steer"); queueErr != nil {
				return stop, queueErr
			}
		}
		if prompt[0].Text == "queue follow-ups" {
			// Enqueue after the last LLM step so the manager runs both branches
			// of its boundary drain: a late steer, then a distinct after_turn.
			for _, mode := range []session.QueueMode{session.QueueModeSteer, session.QueueModeAfterTurn} {
				if _, queueErr := st.EnqueueMessageWithMode(string(mode), mode, nil); queueErr != nil {
					return stop, queueErr
				}
			}
		}
		return stop, err
	}
	first = session.NewManager(cfg, sender, runner, slog.Default(), cwd, &session.FileStore{Root: root})
	other = session.NewManager(cfg, sender, runner, slog.Default(), cwd, &session.FileStore{Root: root})
	t.Cleanup(first.CloseMCP)
	t.Cleanup(other.CloseMCP)
	res, err := first.HandleSessionNew(t.Context(), acp.SessionNewParams{CWD: cwd})
	if err != nil {
		t.Fatal(err)
	}
	prompt := func(m *session.Manager, text string, opts *session.PromptRunOpts) {
		t.Helper()
		if _, err := m.HandleSessionPromptWithSender(t.Context(), acp.SessionPromptParams{
			SessionID: res.SessionID, Prompt: []acp.ContentBlock{{Type: acp.ContentTypeText, Text: text}},
		}, sender, opts); err != nil {
			t.Fatal(err)
		}
	}
	ordinary := &session.PromptRunOpts{SkipUsagePublish: true}
	prompt(first, "queue follow-ups", ordinary) // call IDs A, B (steer), C (after_turn)
	st := first.SessionByID(res.SessionID)
	ext := NewAgent(cfg, st, sender, log)
	ext.SetSubagentRuntime(first)
	if _, err := ext.promptExtensionSession(t.Context(), res.SessionID, "extension prompt"); err != nil {
		t.Fatal(err)
	}
	prompt(first, "wake prompt", &session.PromptRunOpts{
		SkipUsagePublish: true,
		BackgroundWake:   &llm.BackgroundWake{Tasks: []llm.BackgroundWakeTask{{ID: "bg_fixture", Kind: "command"}}},
	}) // Must compare with C, not with the extension.
	prompt(first, "another human prompt", ordinary) // Must compare with the wake's final step.
	if _, err := other.EnsureHTTPSession(t.Context(), res.SessionID, cwd); err != nil {
		t.Fatal(err)
	}
	prompt(other, "external human prompt", ordinary)
	prompt(first, "after disk refresh", ordinary)
	if first.SessionByID(res.SessionID) != st {
		t.Fatal("test must exercise a disk refresh in the same live state")
	}
	var wire []gjson.Result
	for _, line := range strings.Split(logs.String(), "\n") {
		r := gjson.Parse(line)
		if r.Get("msg").Str == "codex cache wire" {
			wire = append(wire, r)
		}
	}
	if len(wire) != 9 {
		t.Fatalf("got %d diagnostic records, want 9", len(wire))
	}
	for i, want := range []struct {
		scope, reason, kind, prevKind string
		prev                          int
	}{
		{"turn", "no_retained_baseline", "user", "", -1},
		{"step", "", "", "", 0},
		{"turn", "", "user", "user", 1},
		{"step", "no_retained_baseline", "", "", -1},
		{"turn", "", "background_wake", "user", 2},
		{"step", "", "", "", 4},
		{"turn", "", "user", "background_wake", 5},
		{"turn", "no_retained_baseline", "user", "", -1},
		{"turn", "external_history_change", "user", "", -1},
	} {
		got := wire[i]
		var prev uint64
		if want.prev >= 0 {
			prev = wire[want.prev].Get("call_id").Uint()
		}
		if got.Get("comparison_scope").Str != want.scope || got.Get("baseline_reason").Str != want.reason || got.Get("previous_call_id").Uint() != prev ||
			got.Get("turn_kind").Str != want.kind || got.Get("previous_turn_kind").Str != want.prevKind {
			t.Errorf("record %d: want %s, %q, kind %q, previous %d (%q); got %s", i, want.scope, want.reason, want.kind, prev, want.prevKind, got.Raw)
		}
	}
}

func TestPromptCacheCodexDiagnosticModelGoalKeepsOperatorBaseline(t *testing.T) {
	for _, tc := range []struct {
		name      string
		command   session.GoalCommandKind
		interrupt bool
		steer     bool
	}{
		{name: "after-turn set", command: session.GoalCommandSet},
		{name: "interrupt resume", command: session.GoalCommandResume, interrupt: true},
		{name: "interrupt with a user steer before the goal", command: session.GoalCommandSet, interrupt: true, steer: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("CODDY_CODEX_CACHE_DIAGNOSTICS", "1")
			srv, bodies := newWireCapture(t, "codex")
			provider := newPairingWireProvider(t, "codex", srv.URL)
			off := false
			cwd := t.TempDir()
			cfg := &config.Config{
				Paths:      config.Paths{Home: t.TempDir(), CWD: cwd},
				Providers:  []config.ProviderConfig{{Name: "codex", Type: "codex", Proxy: "none", UsageLimitsPanel: &off}},
				Models:     []config.ModelEntry{{Model: "codex/test-model", MaxContextTokens: 128000, ReasoningLevels: &[]string{}}},
				Agent:      config.Agent{Model: "codex/test-model", MaxTurns: 2, PromptSuggestions: &off},
				Compaction: config.Compaction{AutoEnabled: &off},
			}
			var logs bytes.Buffer
			log := slog.New(slog.NewJSONHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
			sender := resumePermissionSender{}
			var mgr *session.Manager
			runner := func(ctx context.Context, st *session.State, prompt []acp.ContentBlock, sender acp.UpdateSender) (string, error) {
				ag := NewAgent(cfg, st, sender, log)
				ag.SetProviderFactory(func(llm.ProviderInput) (llm.Provider, error) { return provider, nil })
				stop, err := ag.Run(ctx, prompt)
				if err != nil || prompt[0].Text != "initial operator request" {
					return stop, err
				}
				if tc.steer {
					if _, err := st.EnqueueMessage("ordinary interrupted steer"); err != nil {
						return stop, err
					}
				}
				if _, err := mgr.ControlGoal(ctx, st.ID, session.GoalCommand{Kind: tc.command, Objective: "model objective"}); err != nil {
					return stop, err
				}
				for _, text := range []string{"ordinary queued message", "/goal queued operator objective"} {
					if _, err := st.EnqueueMessageWithMode(text, session.QueueModeAfterTurn, nil); err != nil {
						return stop, err
					}
				}
				if tc.interrupt {
					if !mgr.TryInterruptQueuedTurn(st.ID) {
						return stop, fmt.Errorf("could not reserve a queued goal interrupt")
					}
					return string(acp.StopReasonCancelled), ctx.Err()
				}
				return stop, nil
			}
			mgr = session.NewManager(cfg, sender, runner, log, cwd, &session.FileStore{Root: t.TempDir()})
			t.Cleanup(mgr.CloseMCP)
			mgr.SetGoalJudge(func(context.Context, *config.Config, *session.State, session.GoalCheckRequest) (session.GoalCheckResult, error) {
				return session.GoalCheckResult{Verdict: session.GoalVerdictNeedsUser, Reason: "fixture requires no further calls"}, nil
			})
			created, err := mgr.HandleSessionNew(t.Context(), acp.SessionNewParams{CWD: cwd})
			if err != nil {
				t.Fatal(err)
			}
			st := mgr.SessionByID(created.SessionID)
			wantModelMarker := acp.GoalTurnKickoff
			if tc.command == session.GoalCommandResume {
				goal, err := session.NewGoal("model objective")
				if err != nil {
					t.Fatal(err)
				}
				goal.Status = session.GoalPaused
				st.SetGoal(goal)
				wantModelMarker = acp.GoalTurnResume
			}
			prompt := func(text string, opts *session.PromptRunOpts) {
				t.Helper()
				opts.SkipUsagePublish = true
				if _, err := mgr.HandleSessionPromptWithSender(t.Context(), acp.SessionPromptParams{
					SessionID: st.ID, Prompt: []acp.ContentBlock{{Type: acp.ContentTypeText, Text: text}},
				}, sender, opts); err != nil {
					t.Fatal(err)
				}
			}
			prompt("initial operator request", &session.PromptRunOpts{})
			prompt("automatic wake", &session.PromptRunOpts{
				BackgroundWake: &llm.BackgroundWake{Tasks: []llm.BackgroundWakeTask{{ID: "bg_fixture", Kind: "command"}}},
			})
			prompt("/goal", &session.PromptRunOpts{}) // A notice without a model call must not change the baseline.
			prompt("/goal direct operator objective", &session.PromptRunOpts{SurfaceSystemPrompt: "Changed standing fixture guidance."})

			var goalKinds []string
			for _, row := range st.GetMessages() {
				if row.GoalTurn != nil {
					goalKinds = append(goalKinds, row.GoalTurn.Kind)
				}
			}
			if want := []string{wantModelMarker, acp.GoalTurnKickoff, acp.GoalTurnKickoff}; !reflect.DeepEqual(goalKinds, want) {
				t.Fatalf("goal runners = %v, want %v", goalKinds, want)
			}
			var wire []gjson.Result
			for _, line := range strings.Split(logs.String(), "\n") {
				if row := gjson.Parse(line); row.Get("msg").Str == "codex cache wire" {
					wire = append(wire, row)
				}
			}
			type expectation struct {
				scope, kind, previousKind string
				previous                  int
			}
			want := []expectation{{"turn", "user", "", -1}}
			if tc.steer {
				want = append(want, expectation{"step", "", "", 0})
			}
			lastOperator := len(want) - 1
			ordinaryQueued := len(want) + 1
			want = append(want,
				expectation{"step", "", "", -1}, // Model goal kickoff or resume.
				expectation{"turn", "user", "user", lastOperator},
				expectation{"turn", "user", "user", ordinaryQueued}, // Queued operator /goal.
				expectation{"turn", "background_wake", "user", ordinaryQueued + 1},
				expectation{"turn", "user", "background_wake", ordinaryQueued + 2}, // Direct operator /goal.
			)
			if len(wire) != len(want) {
				t.Fatalf("got %d wire records, want %d: %v", len(wire), len(want), wire)
			}
			for i, w := range want {
				var prev uint64
				if w.previous >= 0 {
					prev = wire[w.previous].Get("call_id").Uint()
				}
				row := wire[i]
				if row.Get("comparison_scope").Str != w.scope || row.Get("turn_kind").Str != w.kind || row.Get("previous_call_id").Uint() != prev ||
					row.Get("previous_turn_kind").Str != w.previousKind {
					t.Errorf("record %d: want %s %q after call %d (%q), got %s", i, w.scope, w.kind, prev, w.previousKind, row.Raw)
				}
			}
			if sent := bodies(); len(sent) != len(want) || !bytes.Contains(sent[ordinaryQueued], []byte("model objective")) {
				t.Fatal("the queued operator request must still include the goal's conversation history")
			}
			if last := wire[len(wire)-1]; !last.Get("instructions_changed").Bool() || !last.Get("stable_prefix_changed").Bool() {
				t.Errorf("real standing prompt changes must be reported: %s", last.Raw)
			}
		})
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
					projected, _ := ag.codexProjection(ctx, d, transport, history[:n], id)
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
