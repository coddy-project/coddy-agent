package session

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/llm"
)

const (
	bundleRuntimeUTC = "2026-01-01T10:00:00Z"
	bundleReasoning  = `{"type":"reasoning","id":"rs_fixture","summary":[],"encrypted_content":"fixture-opaque","provider_extra":true}`
	bundleAssistant  = `{"type":"message","id":"msg_fixture","role":"assistant","status":"completed","phase":"commentary","content":[{"type":"output_text","text":"Checking","annotations":[]}]}`
)

type bundleResponsesRequest struct {
	Input   []json.RawMessage `json:"input"`
	Include []string          `json:"include"`
}

func bundleResponsesProvider(t *testing.T, id string) (llm.Provider, <-chan bundleResponsesRequest) {
	t.Helper()
	requests := make(chan bundleResponsesRequest, 8)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request bundleResponsesRequest
		if r.Method != http.MethodPost || r.URL.Path != "/responses" || r.Header.Get("Authorization") != "Bearer fixture-key" {
			t.Error("unexpected Responses route, method, or fixture authorization")
			http.Error(w, "unexpected request", http.StatusBadRequest)
			return
		}
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Errorf("decode Responses request: %v", err)
			http.Error(w, "invalid JSON", http.StatusBadRequest)
			return
		}
		select {
		case requests <- request:
		default:
			t.Error("too many Responses requests")
			http.Error(w, "too many requests", http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if _, err := io.WriteString(w, `{"status":"completed","output":[`+bundleReasoning+`,`+bundleAssistant+`]}`); err != nil {
			t.Errorf("write Responses fixture: %v", err)
		}
	}))
	t.Cleanup(server.Close)
	dynamic, lossless := false, true
	p, err := llm.NewProvider(llm.ProviderInput{
		Type: "openai", Name: "fixture", Model: "fixture", BaseURL: server.URL,
		APIKey: "fixture-key", ProxyURL: "none", SessionID: id, RetryDisabled: true,
		Responses: config.ResponsesModelOptions{UseAPI: true, DynamicInstructions: &dynamic, LosslessReplay: &lossless},
	})
	if err != nil {
		t.Fatal(err)
	}
	return p, requests
}

func bundleResponsesComplete(t *testing.T, p llm.Provider, requests <-chan bundleResponsesRequest, history []llm.Message) (llm.Message, bundleResponsesRequest) {
	t.Helper()
	resp, err := p.Complete(t.Context(), history, nil)
	if err != nil {
		t.Fatalf("complete Responses fixture: %v", err)
	}
	if resp == nil || resp.Content != "Checking" || resp.ResponsesReplay == nil || resp.ReasoningSignature != "" {
		t.Fatalf("fixture did not return a canonical answer with private replay: %#v", resp)
	}
	row := llm.Message{Role: llm.RoleAssistant, Content: resp.Content, Reasoning: resp.Reasoning, ToolCalls: resp.ToolCalls, ResponsesReplay: resp.ResponsesReplay}
	select {
	case request := <-requests:
		return row, request
	default:
		t.Fatal("fixture did not capture a Responses request")
		return llm.Message{}, bundleResponsesRequest{}
	}
}

func bundleRuntimeTail() llm.Message {
	return llm.Message{Role: llm.RoleUser, Ephemeral: true, Content: "legacy", Runtime: &llm.RuntimeContext{
		AppendOnly: &llm.ResponsesRuntimeState{Workspace: llm.ResponsesRuntimeWorkspace{UTC: bundleRuntimeUTC, CWD: "/synthetic"}},
	}}
}

func bundleColdMessages(t *testing.T, fs *FileStore, id string) []llm.Message {
	t.Helper()
	cold := &FileStore{Root: fs.Root}
	snapshot, err := cold.ReadSnapshot(id)
	if err != nil {
		t.Fatalf("cold ReadSnapshot: %v", err)
	}
	return snapshot.Messages
}

func bundleAssertPublic(t *testing.T, data []byte) {
	t.Helper()
	for _, forbidden := range []string{"responses_replay", "runtime_before", "encrypted_content", "fixture-opaque", bundleRuntimeUTC} {
		if strings.Contains(string(data), forbidden) {
			t.Fatalf("public JSON exposed %q: %s", forbidden, data)
		}
	}
}

func bundleAssertWireItem(t *testing.T, got json.RawMessage, want string) {
	t.Helper()
	var gotValue, wantValue any
	if err := json.Unmarshal(got, &gotValue); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(want), &wantValue); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(gotValue, wantValue) {
		t.Fatalf("wire item = %s, want %s", got, want)
	}
}

func TestPromptCacheResponsesRuntimeBundle(t *testing.T) {
	const id = "responses-runtime-bundle"
	p, requests := bundleResponsesProvider(t, id)
	mgr, fs := newTestManager(t)
	user := llm.Message{Role: llm.RoleUser, Content: "first question"}
	st := newRewindState(t, mgr, fs, id, []llm.Message{user})
	st.ID = id
	if err := fs.Save(st); err != nil {
		t.Fatal(err)
	}

	row, initial := bundleResponsesComplete(t, p, requests, []llm.Message{user, bundleRuntimeTail()})
	if !reflect.DeepEqual(initial.Include, []string{"reasoning.encrypted_content"}) || len(initial.Input) < 2 || !strings.Contains(string(initial.Input[0]), user.Content) {
		t.Fatalf("initial wire did not start with the user and request lossless output: %+v", initial)
	}
	runtime, err := json.Marshal(initial.Input[1:])
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(runtime), bundleRuntimeUTC) || !strings.Contains(string(runtime), "/synthetic") || strings.Contains(string(runtime), "legacy") {
		t.Fatalf("initial request did not project the structured runtime: %s", runtime)
	}
	st.AddMessage(row)
	if st.LatestReplayPersisted(row.ResponsesReplay) {
		t.Fatal("an in-memory replay was reported as persisted before Save")
	}
	if err := fs.Save(st); err != nil {
		t.Fatal(err)
	}
	if !st.LatestReplayPersisted(row.ResponsesReplay) {
		t.Fatal("the replay persisted by Save was not recognized")
	}

	data, err := os.ReadFile(filepath.Join(st.SessionDir, MessagesFileName))
	if err != nil {
		t.Fatal(err)
	}
	var stored struct {
		Messages []struct {
			Role    llm.Role        `json:"role"`
			Content string          `json:"content"`
			Replay  json.RawMessage `json:"responses_replay"`
		} `json:"messages"`
	}
	if err := json.Unmarshal(data, &stored); err != nil {
		t.Fatal(err)
	}
	if len(stored.Messages) != 2 || stored.Messages[0].Role != llm.RoleUser || stored.Messages[0].Content != user.Content || len(stored.Messages[0].Replay) != 0 ||
		stored.Messages[1].Role != llm.RoleAssistant || stored.Messages[1].Content != "Checking" {
		t.Fatalf("bundle did not keep exactly the canonical user and assistant rows: %s", data)
	}
	for _, want := range []string{`"runtime_before"`, bundleRuntimeUTC, "/synthetic", "encrypted_content", "fixture-opaque"} {
		if !strings.Contains(string(stored.Messages[1].Replay), want) {
			t.Fatalf("assistant bundle replay missing %q: %s", want, stored.Messages[1].Replay)
		}
	}
	loaded := bundleColdMessages(t, fs, id)
	if len(loaded) != 2 || loaded[0].ResponsesReplay != nil || !loaded[1].ResponsesReplay.MatchesMessage(loaded[1]) {
		t.Fatalf("cold snapshot did not load exactly one compatible replay row: %+v", loaded)
	}
	public, err := json.Marshal(loaded)
	if err != nil {
		t.Fatal(err)
	}
	bundleAssertPublic(t, public)

	followup := llm.Message{Role: llm.RoleUser, Content: "next question"}
	_, continued := bundleResponsesComplete(t, p, requests, append(loaded, followup, bundleRuntimeTail()))
	n := len(initial.Input)
	if len(continued.Input) != n+3 {
		t.Fatalf("continued input has %d items, want %d", len(continued.Input), n+3)
	}
	for i, item := range initial.Input {
		bundleAssertWireItem(t, continued.Input[i], string(item))
	}
	bundleAssertWireItem(t, continued.Input[n], bundleReasoning)
	bundleAssertWireItem(t, continued.Input[n+1], bundleAssistant)
	if !strings.Contains(string(continued.Input[n+2]), followup.Content) {
		t.Fatalf("continued input did not end with the new user: %s", continued.Input[n+2])
	}
}

func TestPromptCacheResponsesRuntimeBundleReadsLegacyRows(t *testing.T) {
	const id = "responses-runtime-legacy"
	p, requests := bundleResponsesProvider(t, id)
	user := llm.Message{Role: llm.RoleUser, Content: "old question"}
	row, _ := bundleResponsesComplete(t, p, requests, []llm.Message{user})
	replay, err := json.Marshal(row.ResponsesReplay)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(replay), `"version":2`) || strings.Contains(string(replay), "runtime_before") {
		t.Fatalf("no-runtime response did not produce the legacy replay format: %s", replay)
	}

	fs := &FileStore{Root: t.TempDir()}
	dir, err := fs.EnsureLayout(id)
	if err != nil {
		t.Fatal(err)
	}
	legacy := `{"version":1,"messages":[{"role":"user","content":"old question"},{"role":"assistant","content":"Checking","responses_replay":` + string(replay) + `}]}`
	if err := os.WriteFile(filepath.Join(dir, MessagesFileName), []byte(legacy), 0o600); err != nil {
		t.Fatal(err)
	}
	rows := bundleColdMessages(t, fs, id)
	if len(rows) != 2 || rows[0].Role != llm.RoleUser || rows[0].Content != "old question" || rows[0].ResponsesReplay != nil ||
		rows[1].Role != llm.RoleAssistant || rows[1].Content != row.Content || !rows[1].ResponsesReplay.MatchesMessage(rows[1]) {
		t.Fatalf("legacy bundle did not load its canonical rows: %+v", rows)
	}
	_, continued := bundleResponsesComplete(t, p, requests, rows)
	if len(continued.Input) != 3 {
		t.Fatalf("legacy replay did not project exactly three input items: %s", continued.Input)
	}
	bundleAssertWireItem(t, continued.Input[1], bundleReasoning)
	bundleAssertWireItem(t, continued.Input[2], bundleAssistant)
}

func TestPromptCacheResponsesRuntimeBundleRewindAndClientReplacement(t *testing.T) {
	const id = "responses-runtime-rewind"
	p, requests := bundleResponsesProvider(t, id)
	mgr, fs := newTestManager(t)
	first := llm.Message{Role: llm.RoleUser, Content: "first question"}
	second := llm.Message{Role: llm.RoleUser, Content: "cut question"}
	a, initial := bundleResponsesComplete(t, p, requests, []llm.Message{first, bundleRuntimeTail()})
	cutRuntime := bundleRuntimeTail()
	cutRuntime.Runtime.AppendOnly.Workspace.UTC = "2026-01-01T11:00:00Z"
	b, _ := bundleResponsesComplete(t, p, requests, []llm.Message{first, a, second, cutRuntime})
	st := newRewindState(t, mgr, fs, id, []llm.Message{first, a, second, b})
	st.ID = id
	if err := fs.Save(st); err != nil {
		t.Fatal(err)
	}
	before := bundleColdMessages(t, fs, id)
	if len(before) != 4 || !before[1].ResponsesReplay.MatchesMessage(before[1]) || !before[3].ResponsesReplay.MatchesMessage(before[3]) {
		t.Fatalf("expected two stored replay rows before rewind: %+v", before)
	}
	if _, err := mgr.RewindSession(id, 1); err != nil {
		t.Fatal(err)
	}
	cut := bundleColdMessages(t, fs, id)
	if len(cut) != 2 || !cut[1].ResponsesReplay.MatchesMessage(cut[1]) {
		t.Fatalf("rewind did not keep replay on the surviving assistant: %+v", cut)
	}
	tail, err := os.ReadFile(filepath.Join(st.SessionDir, rewindUndoDirName, "tail.json"))
	if err != nil {
		t.Fatal(err)
	}
	bundleAssertPublic(t, tail)
	if _, err := mgr.UndoRewind(id); err != nil {
		t.Fatal(err)
	}
	undone := bundleColdMessages(t, fs, id)
	if len(undone) != 4 || !undone[1].ResponsesReplay.MatchesMessage(undone[1]) || undone[2].Content != second.Content || undone[3].Content != b.Content || undone[3].ResponsesReplay != nil {
		t.Fatalf("undo did not restore just the canonical cut rows and retain surviving replay: %+v", undone)
	}
	_, wire := bundleResponsesComplete(t, p, requests, append(undone, bundleRuntimeTail()))
	n := len(initial.Input)
	if len(wire.Input) != n+4 {
		t.Fatalf("undone request has %d items, want %d", len(wire.Input), n+4)
	}
	for i, item := range initial.Input {
		bundleAssertWireItem(t, wire.Input[i], string(item))
	}
	bundleAssertWireItem(t, wire.Input[n], bundleReasoning)
	bundleAssertWireItem(t, wire.Input[n+1], bundleAssistant)
	if strings.Contains(string(wire.Input[n+3]), "msg_fixture") || !strings.Contains(string(wire.Input[n+3]), b.Content) {
		t.Fatalf("restored assistant did not project canonically: %s", wire.Input[n+3])
	}

	replay, err := json.Marshal(a.ResponsesReplay)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, text string
		state      *State
	}{
		{name: "injected on a replacement", text: a.Content, state: &State{}},
		{name: "injected on an edit", text: "changed answer", state: st},
	} {
		t.Run(tc.name, func(t *testing.T) {
			payload, err := json.Marshal(map[string]any{"role": llm.RoleAssistant, "content": tc.text, "responses_replay": json.RawMessage(replay)})
			if err != nil {
				t.Fatal(err)
			}
			var client llm.Message
			if err := json.Unmarshal(payload, &client); err != nil {
				t.Fatal(err)
			}
			tc.state.ReplaceMessagesFromClient([]llm.Message{first, client})
			replaced := tc.state.GetMessages()
			if len(replaced) != 2 || replaced[1].Content != tc.text || replaced[1].ResponsesReplay != nil {
				t.Fatalf("replacement imported private replay or dropped the edit: %+v", replaced)
			}
			_, wire := bundleResponsesComplete(t, p, requests, append(replaced, bundleRuntimeTail()))
			if len(wire.Input) != 3 || !strings.Contains(string(wire.Input[1]), tc.text) || strings.Contains(string(wire.Input[1]), "msg_fixture") || !strings.Contains(string(wire.Input[2]), bundleRuntimeUTC) {
				t.Fatalf("client assistant did not project canonically: %s", wire.Input)
			}
		})
	}
}
