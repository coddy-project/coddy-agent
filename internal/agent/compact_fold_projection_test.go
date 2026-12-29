package agent

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/llm"
	"github.com/EvilFreelancer/coddy-agent/internal/session"
	"github.com/cucumber/godog"
)

func TestPromptCacheFoldAcceptedProjection(t *testing.T) {
	suite := godog.TestSuite{
		Name:    "fold_accepted_projection",
		Options: &godog.Options{Format: "progress", Paths: []string{"../../features/prompt_cache_fold_projection.feature"}, TestingT: t},
		ScenarioInitializer: func(sc *godog.ScenarioContext) {
			var f *foldProjectionFixture
			sc.Step(`^a Responses turn has accepted a request containing an old file read$`, func() {
				f = newFoldProjectionFixture(t)
			})
			sc.Step(`^a later tool result modifies that file before the ordinary fold$`, func() { f.modify(t) })
			sc.Step(`^the fold sends the original accepted prefix before its instruction$`, func() error {
				if !f.fold(t) {
					return errors.New("ordinary fold lost the accepted prefix")
				}
				f.mu.Lock()
				defer f.mu.Unlock()
				if len(f.requests) != 2 || len(f.requests[1]) != len(f.requests[0])+1 ||
					!reflect.DeepEqual(f.requests[1][:len(f.requests[0])], f.requests[0]) ||
					!strings.Contains(string(f.requests[1][len(f.requests[0])]), cachedCompactionMarker) {
					return errors.New("fold did not send the accepted input followed by its instruction")
				}
				return nil
			})
		},
	}
	if suite.Run() != 0 {
		t.Fail()
	}
}

const foldProjectionModel = "fixture/model"

type foldProjectionFixture struct {
	ag       *Agent
	st       *session.State
	send     session.TurnSend
	spec     cachedFoldSpec
	mu       sync.Mutex
	requests [][]json.RawMessage
}

func newFoldProjectionFixture(t *testing.T) *foldProjectionFixture {
	t.Helper()
	window := []llm.Message{
		{Role: llm.RoleUser, Content: "Read the file."},
		asstRead("read", "big.go", 1, 500, true),
		toolResult("read", bigBody("ORIGINAL-FILE")),
	}
	return acceptedProjection(t, window, false)
}

func acceptedProjection(t *testing.T, window []llm.Message, transformMerge bool) *foldProjectionFixture {
	t.Helper()
	f := &foldProjectionFixture{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct{ Input []json.RawMessage }
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Error(err)
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		f.mu.Lock()
		f.requests = append(f.requests, req.Input)
		transform := transformMerge && len(f.requests) > 1
		f.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		fields := ""
		if transform {
			fields = `"input_transformations":[{"type":"reasoning"}],`
		}
		_, _ = io.WriteString(w, `{`+fields+`"id":"resp_fixture","status":"completed","output":[{"type":"message","id":"msg_fixture","status":"completed","role":"assistant","content":[{"type":"output_text","text":"folded summary","annotations":[]}]}]}`)
	}))
	t.Cleanup(srv.Close)
	on, off, start, minResult := true, false, 1, 10
	cfg := &config.Config{
		Paths: config.Paths{Home: t.TempDir()}, Agent: config.Agent{Model: foldProjectionModel},
		Providers: []config.ProviderConfig{{Name: "fixture", Type: "openai", APIBase: srv.URL + "/v1", APIKey: "fixture", Proxy: "none"}},
		Models: []config.ModelEntry{{Model: foldProjectionModel, MaxContextTokens: 8192, MaxTokens: 1024,
			Responses: &config.ResponsesModelOptions{UseAPI: true, DynamicInstructions: &off, LosslessReplay: &on}}},
		Compaction: config.Compaction{ResultEviction: config.ResultEviction{Enabled: &on, StartPercent: &start, MinResultBytes: &minResult}},
	}
	f.st = stateOf(t, window, nil)
	f.ag = NewAgent(cfg, f.st, resumePermissionSender{}, nil)
	transport, err := f.ag.getProvider(string(session.ModeAgent))
	if err != nil {
		t.Fatal(err)
	}
	f.spec = cachedFoldSpec{Window: window, Cut: len(window)}
	system := llm.Message{Role: llm.RoleSystem, Content: "standing prompt"}
	messages := f.ag.cachedCompactionRequest(session.TurnSend{Model: foldProjectionModel, System: system}, f.spec)
	if len(messages) < 2 {
		t.Fatal("missing projected history")
	}
	messages = messages[:len(messages)-1]
	main, err := transport.provider.Complete(t.Context(), messages, nil)
	if err != nil || !main.ResponsesProjection.CanReuse() {
		t.Fatalf("no accepted main projection: %v", err)
	}
	f.ag.noteTurnSend(transport, messages, nil, string(session.ModeAgent), f.ag.captureAuxiliary(transport, true), false)
	f.ag.noteAcceptedResponsesProjection(main.ResponsesProjection)
	f.send, _ = f.ag.turnSend()
	return f
}

func (f *foldProjectionFixture) modify(t *testing.T) {
	t.Helper()
	f.spec.Window = append(f.spec.Window, asstWrite("write", "write", "big.go"), toolResult("write", "modified"))
	req := f.ag.cachedCompactionRequest(f.send, f.spec)
	if !evicted(contentByID(req, "read")) {
		t.Fatal("fixture did not change the outbound projection of the read")
	}
}

func (f *foldProjectionFixture) fold(t *testing.T) bool {
	t.Helper()
	_, _, ok := f.ag.cachedFold(t.Context(), []compactionCandidate{{modelID: foldProjectionModel}}, f.spec)
	return ok
}

func TestPromptCacheFoldAcceptedProjectionGuards(t *testing.T) {
	for _, reason := range []string{"input budget", "changed permission", "no accepted prefix", "merge"} {
		t.Run(reason, func(t *testing.T) {
			f := newFoldProjectionFixture(t)
			f.modify(t)
			switch reason {
			case "input budget":
				f.ag.cfg.Models[0].MaxContextTokens = f.ag.cfg.Models[0].MaxTokens + 1
			case "changed permission":
				f.st.SetPermissionMode("bypass")
			case "no accepted prefix":
				f.spec.Window[0].Content = "A different prompt."
			case "merge":
				f.spec.Merge = true
			}
			if f.fold(t) {
				t.Fatal("unexpected cached fold")
			}
			f.mu.Lock()
			defer f.mu.Unlock()
			if len(f.requests) != 1 {
				t.Fatalf("sent %d HTTP requests with invalid prefix, policy or budget", len(f.requests)-1)
			}
		})
	}
}

func TestPromptCacheTransformedMergeIsNotReplayed(t *testing.T) {
	rows := []llm.Message{
		session.NewCompactionSummaryMessage(strings.Repeat("a", 4800), foldProjectionModel),
		session.NewCompactionBlockMessage(strings.Repeat("b", 4800), foldProjectionModel, true),
		session.NewCompactionBlockMessage(strings.Repeat("c", 4800), foldProjectionModel, true),
	}
	f := acceptedProjection(t, rows, true)
	f.st.InsertCompactionSummary(len(rows), session.NewCompactionBlockMessage("new block", foldProjectionModel, true))
	before := windowOf(f.st)
	transport, err := f.ag.getProvider(string(session.ModeAgent))
	if err != nil {
		t.Fatal(err)
	}
	chain := []compactionCandidate{{modelID: foldProjectionModel, provider: transport.provider}}
	n, err := f.ag.mergeChain(t.Context(), chain, "", "", nil)
	f.mu.Lock()
	defer f.mu.Unlock()
	if n != 0 || !errors.Is(err, llm.ErrResponsesAuxiliaryIncompatible) || len(f.requests) != 2 || !reflect.DeepEqual(before, windowOf(f.st)) {
		t.Fatalf("merged=%d err=%v requests=%d", n, err, len(f.requests))
	}
}
