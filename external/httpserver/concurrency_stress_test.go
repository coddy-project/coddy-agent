//go:build http

package httpserver

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/EvilFreelancer/coddy-agent/internal/acp"
	"github.com/EvilFreelancer/coddy-agent/internal/agent"
	"github.com/EvilFreelancer/coddy-agent/internal/bgtask"
	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/llm"
	"github.com/EvilFreelancer/coddy-agent/internal/session"
)

type stressProvider struct {
	child    bool
	identity stressChild
	arrived  chan<- stressChild
	release  <-chan struct{}
}

type stressChild struct{ parent, child string }

func (p *stressProvider) Complete(ctx context.Context, messages []llm.Message, tools []llm.ToolDefinition) (*llm.Response, error) {
	return p.Stream(ctx, messages, tools, func(llm.StreamChunk) {})
}
func (p *stressProvider) Stream(ctx context.Context, messages []llm.Message, _ []llm.ToolDefinition, emit func(llm.StreamChunk)) (*llm.Response, error) {
	if p.child {
		select {
		case p.arrived <- p.identity:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		select {
		case <-p.release:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		emit(llm.StreamChunk{TextDelta: "child finished"})
		return &llm.Response{Content: "child finished", StopReason: "end_turn"}, nil
	}
	for _, m := range messages {
		if m.Role == llm.RoleTool {
			if !strings.Contains(m.Content, "child finished") {
				return nil, fmt.Errorf("spawn failed: %s", m.Content)
			}
			emit(llm.StreamChunk{TextDelta: "parent finished"})
			return &llm.Response{Content: "parent finished", StopReason: "end_turn"}, nil
		}
	}
	tc := llm.ToolCall{ID: "spawn", Name: "spawn_agent", InputJSON: `{"agent":"general","prompt":"perform the child task"}`}
	emit(llm.StreamChunk{ToolCall: &tc})
	return &llm.Response{ToolCalls: []llm.ToolCall{tc}, StopReason: "tool_use"}, nil
}

// Run explicitly: CODDY_STRESS_100=1 go test -tags=http ./external/httpserver -run '^TestHundredSessionsWithSubagents$' -count=1 -v -timeout=5m
func TestHundredSessionsWithSubagents(t *testing.T) {
	if os.Getenv("CODDY_STRESS_100") != "1" {
		t.Skip("set CODDY_STRESS_100=1 to run the resource-intensive concurrency test")
	}
	const n = 100
	root := t.TempDir()
	cfg := &config.Config{Paths: config.Paths{Home: filepath.Join(root, "home"), CWD: root}, Providers: []config.ProviderConfig{{Name: "fake", Type: "openai", APIKey: "test"}}, Models: []config.ModelEntry{{Model: "fake/model", MaxTokens: 100}}, Agent: config.Agent{Model: "fake/model", MaxTurns: 8}}
	cfg.Tools.PermissionMode = config.PermModeBypass
	cfg.Subagents.MaxConcurrent = n
	cfg.Subagents.ApplyDefaults(cfg.Paths)
	cfg.Hooks.ApplyDefaults(cfg.Paths)
	cfg.Prompts.ApplyDefaults()
	arrived := make(chan stressChild, n)
	release := make(chan struct{})
	var once sync.Once
	unblock := func() { once.Do(func() { close(release) }) }
	defer unblock()
	log := slog.New(slog.DiscardHandler)
	var mgr *session.Manager
	runner := func(ctx context.Context, st *session.State, prompt []acp.ContentBlock, snd acp.UpdateSender) (string, error) {
		loop := agent.NewAgent(cfg, st, snd, log)
		loop.SetSubagentRuntime(mgr)
		var identity stressChild
		if meta := st.Subagent(); meta != nil {
			identity = stressChild{parent: meta.ParentSessionID, child: st.GetID()}
		}
		loop.SetProviderFactory(func(llm.ProviderInput) (llm.Provider, error) {
			return &stressProvider{child: st.IsSubagentRun(), identity: identity, arrived: arrived, release: release}, nil
		})
		return loop.Run(ctx, prompt)
	}
	mgr = session.NewManager(cfg, noopSender{}, runner, log, root, &session.FileStore{Root: filepath.Join(root, "sessions")})
	srv := New(cfg, mgr, log, root)
	ts := httptest.NewServer(srv.Handler())
	defer func() { unblock(); ts.Close(); srv.Drain() }()
	client := &http.Client{Timeout: 2 * time.Minute}
	closeBody := func(body io.ReadCloser) {
		if err := body.Close(); err != nil {
			t.Errorf("close response: %v", err)
		}
	}
	results := make(chan error, n)
	ids := make(chan string, n)
	start := time.Now()
	var before runtime.MemStats
	runtime.ReadMemStats(&before)
	for i := 0; i < n; i++ {
		go func() {
			res, err := client.Post(ts.URL+"/v1/responses", "application/json", bytes.NewBufferString(`{"model":"agent","stream":true,"input":"start child"}`))
			if err != nil {
				results <- err
				return
			}
			ids <- res.Header.Get("X-Coddy-Session-ID")
			b, err := io.ReadAll(res.Body)
			closeBody(res.Body)
			if err != nil {
				results <- err
				return
			}
			if res.StatusCode != http.StatusOK || !strings.Contains(string(b), "parent finished") || !strings.Contains(string(b), "[DONE]") {
				results <- fmt.Errorf("status %d response %s", res.StatusCode, b)
				return
			}
			results <- nil
		}()
	}
	deadline := time.NewTimer(90 * time.Second)
	defer deadline.Stop()
	parents, children := make(map[string]bool, n), make(map[string]bool, n)
	for i := 0; i < n; i++ {
		select {
		case identity := <-arrived:
			if identity.parent == "" || identity.child == "" || parents[identity.parent] || children[identity.child] {
				t.Fatalf("missing or duplicate child identity: %+v", identity)
			}
			parents[identity.parent], children[identity.child] = true, true
		case err := <-results:
			t.Fatalf("root finished before all children arrived (%d/%d): %v", i, n, err)
		case <-deadline.C:
			t.Fatalf("only %d/%d children reached barrier in 90s", i, n)
		}
	}
	checkListing := func(wantActive int) error {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, ts.URL+"/coddy/sessions?limit=200&include_activity=true", nil)
		if err != nil {
			return err
		}
		res, err := client.Do(req)
		if err != nil {
			return err
		}
		defer closeBody(res.Body)
		var page struct {
			Active   int `json:"active_count"`
			Sessions []struct {
				ID                string `json:"id"`
				TurnActive        bool   `json:"turnActive"`
				BackgroundRunning int    `json:"backgroundRunning"`
			} `json:"sessions"`
		}
		if err := json.NewDecoder(res.Body).Decode(&page); err != nil {
			return err
		}
		if res.StatusCode != http.StatusOK || page.Active != wantActive || len(page.Sessions) != n {
			return fmt.Errorf("listing status=%d active=%d rows=%d, want active=%d rows=%d", res.StatusCode, page.Active, len(page.Sessions), wantActive, n)
		}
		listed := make(map[string]bool, n)
		for _, row := range page.Sessions {
			if !parents[row.ID] || children[row.ID] || listed[row.ID] {
				return fmt.Errorf("unexpected or duplicate listing ID %q", row.ID)
			}
			listed[row.ID] = true
			if wantActive == 0 && (row.TurnActive || row.BackgroundRunning != 0) {
				return fmt.Errorf("root %s remains active", row.ID)
			}
		}
		return nil
	}
	if err := checkListing(n); err != nil {
		t.Fatalf("barrier listing: %v", err)
	}
	reached := time.Since(start)
	var mem runtime.MemStats
	runtime.ReadMemStats(&mem)
	probeStart := time.Now()
	for i := 0; i < 10; i++ {
		res, err := client.Get(ts.URL + "/v1/models")
		if err != nil {
			t.Fatal(err)
		}
		_, err = io.Copy(io.Discard, res.Body)
		closeBody(res.Body)
		if err != nil || res.StatusCode != http.StatusOK {
			t.Fatalf("probe: status %d, error %v", res.StatusCode, err)
		}
	}
	probe := time.Since(probeStart)
	unblock()
	for i := 0; i < n; i++ {
		if err := <-results; err != nil {
			t.Errorf("root: %v", err)
		}
	}
	close(ids)
	seen := make(map[string]bool, n)
	for id := range ids {
		if id == "" || seen[id] {
			t.Errorf("missing or duplicate root ID %q", id)
			continue
		}
		seen[id] = true
		tasks := bgtask.Default().List(id)
		if len(tasks) != 1 {
			t.Errorf("root %s has %d tasks, want one", id, len(tasks))
			continue
		}
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		task, err := bgtask.Default().Wait(ctx, id, tasks[0].ID, 0)
		cancel()
		if err != nil || task.Status != bgtask.StatusSucceeded {
			t.Errorf("root %s child cleanup: status %s, error %v", id, task.Status, err)
		}
	}
	if len(seen) != n {
		t.Errorf("got %d distinct roots, want %d", len(seen), n)
	}
	until := time.Now().Add(10 * time.Second)
	for {
		err := checkListing(0)
		if err == nil {
			break
		}
		if time.Now().After(until) {
			t.Fatalf("idle listing: %v", err)
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Logf("100 concurrent roots and children: barrier=%s, 10 interactive requests=%s, completed=%s, heap_before=%d MiB heap_barrier=%d MiB goroutines=%d", reached, probe, time.Since(start), before.HeapAlloc>>20, mem.HeapAlloc>>20, runtime.NumGoroutine())
}
