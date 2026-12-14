package session_test

import (
	"context"
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/acp"
	"github.com/EvilFreelancer/coddy-agent/internal/llm"
	"github.com/EvilFreelancer/coddy-agent/internal/session"
)

// twoProcesses is one sessions root served by two Managers with stores of their
// own: an HTTP client and the Telegram gateway that /resume'd the same session.
type twoProcesses struct {
	root, cwd string
	a, b      *session.Manager
	mu        sync.Mutex
	// seen is how many messages each turn found in its session when it began.
	seen map[string]int
}

func newTwoProcesses(t *testing.T) *twoProcesses {
	t.Helper()
	p := &twoProcesses{root: t.TempDir(), cwd: t.TempDir(), seen: map[string]int{}}
	runner := func(name string) session.AgentRunner {
		return func(ctx context.Context, st *session.State, prompt []acp.ContentBlock, _ acp.UpdateSender) (string, error) {
			text := prompt[0].Text
			p.mu.Lock()
			p.seen[text] = len(st.GetMessages())
			p.mu.Unlock()
			if record := st.HTTPModelTurnRecorder(ctx); record != nil {
				record()
			}
			st.AddMessage(llm.Message{Role: llm.RoleUser, Content: text})
			st.AddMessage(llm.Message{Role: llm.RoleAssistant, Content: name + ": " + text})
			return string(acp.StopReasonEndTurn), nil
		}
	}
	p.a = session.NewManager(testConfig(), noopSender{}, runner("a"), slog.Default(), p.cwd, &session.FileStore{Root: p.root})
	p.b = session.NewManager(testConfig(), noopSender{}, runner("b"), slog.Default(), p.cwd, &session.FileStore{Root: p.root})
	return p
}

func (p *twoProcesses) prompt(t *testing.T, m *session.Manager, id, text string) {
	t.Helper()
	_, err := m.HandleSessionPromptWithSender(context.Background(), acp.SessionPromptParams{
		SessionID: id,
		Prompt:    []acp.ContentBlock{{Type: acp.ContentTypeText, Text: text}},
	}, noopSender{}, nil)
	if err != nil {
		t.Fatalf("prompt %q: %v", text, err)
	}
}

func (p *twoProcesses) seenAtStart(text string) int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.seen[text]
}

// onDisk returns the contents of the messages.json of a session, in order.
func onDisk(t *testing.T, root, id string) []string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(root, id, session.MessagesFileName))
	if err != nil {
		t.Fatal(err)
	}
	var wrap struct {
		Messages []llm.Message `json:"messages"`
	}
	if err := json.Unmarshal(b, &wrap); err != nil {
		t.Fatal(err)
	}
	out := make([]string, 0, len(wrap.Messages))
	for _, m := range wrap.Messages {
		out = append(out, m.Content)
	}
	return out
}

// startShared opens a session in a, runs one turn there, and loads it into b.
func (p *twoProcesses) startShared(t *testing.T) string {
	t.Helper()
	ctx := context.Background()
	res, err := p.a.HandleSessionNew(ctx, acp.SessionNewParams{CWD: p.cwd})
	if err != nil {
		t.Fatal(err)
	}
	id := res.SessionID
	p.prompt(t, p.a, id, "one")
	if _, err := p.b.EnsureHTTPSession(ctx, id, p.cwd); err != nil {
		t.Fatal(err)
	}
	return id
}

func TestTurnRereadsASessionAnotherProcessChanged(t *testing.T) {
	p := newTwoProcesses(t)
	id := p.startShared(t)
	liveB, err := p.b.EnsureHTTPSession(context.Background(), id, p.cwd)
	if err != nil {
		t.Fatal(err)
	}

	p.prompt(t, p.a, id, "two")
	p.prompt(t, p.b, id, "three")

	if got := p.seenAtStart("three"); got != 4 {
		t.Fatalf("b began its turn on %d messages, want the 4 a had written", got)
	}
	want := []string{"one", "a: one", "two", "a: two", "three", "b: three"}
	if got := onDisk(t, p.root, id); strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("messages.json = %q, want %q", got, want)
	}
	again, err := p.b.EnsureHTTPSession(context.Background(), id, p.cwd)
	if err != nil {
		t.Fatal(err)
	}
	if again != liveB {
		t.Fatal("the refresh replaced the live State; the turn, its MCP clients and its sender hold the old one")
	}

	p.prompt(t, p.a, id, "four")
	if got := p.seenAtStart("four"); got != 6 {
		t.Fatalf("a began its turn on %d messages, want the 6 on disk", got)
	}
}

func TestTurnDetectsReplacedMetaWithSameSizeAndTime(t *testing.T) {
	p := newTwoProcesses(t)
	id := p.startShared(t)
	path := filepath.Join(p.root, id, "session.json")
	before, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	// Simulate a second atomic save within one filesystem clock tick.
	updated := strings.Replace(string(data), `"mode": "agent"`, `"mode": "plan" `, 1)
	if updated == string(data) {
		t.Fatal("missing initial agent mode")
	}
	tmp := path + ".new"
	if err := os.WriteFile(tmp, []byte(updated), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(tmp, before.ModTime(), before.ModTime()); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(tmp, path); err != nil {
		t.Fatal(err)
	}
	after, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if before.Size() != after.Size() || !before.ModTime().Equal(after.ModTime()) {
		t.Fatal("replacement must preserve metadata size and modification time")
	}
	live := p.b.SessionByID(id)
	unlock, err := p.b.AcquireComposerTurnLock(id, live)
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()
	if got := live.GetMode(); got != "plan" {
		t.Fatalf("mode after metadata replacement = %q, want plan", got)
	}
}

func TestTurnRefreshesHTTPWakeProfileDespiteAnUnrelatedSave(t *testing.T) {
	p := newTwoProcesses(t)
	id := p.startShared(t)
	ctx := context.Background()
	liveB := p.b.SessionByID(id)
	postOnA := func(profile session.HTTPWakeProfile) {
		t.Helper()
		_, err := p.a.HandleSessionPromptWithSender(ctx, acp.SessionPromptParams{
			SessionID: id,
			Prompt:    []acp.ContentBlock{{Type: acp.ContentTypeText, Text: "switch HTTP client"}},
		}, noopSender{}, &session.PromptRunOpts{HTTPWakeProfile: &profile})
		if err != nil {
			t.Fatal(err)
		}
	}
	for _, profile := range []session.HTTPWakeProfile{{WebUI: true, Worktree: true}, {}} {
		postOnA(profile)
		for _, mode := range []string{"plan", "agent"} {
			if err := p.b.HandleSessionSetMode(ctx, acp.SessionSetModeParams{SessionID: id, ModeID: mode}); err != nil {
				t.Fatal(err)
			}
		}
		unlock, err := p.b.AcquireComposerTurnLock(id, liveB)
		if err != nil {
			t.Fatal(err)
		}
		got := liveB.HTTPWakeProfile()
		unlock()
		if got != profile {
			t.Fatalf("profile after refresh = %+v, want %+v", got, profile)
		}
	}
}

func TestStaleSaveLeavesTheNewerHistoryOnDisk(t *testing.T) {
	p := newTwoProcesses(t)
	id := p.startShared(t)

	p.prompt(t, p.a, id, "two")
	if err := p.b.HandleSessionSetMode(context.Background(), acp.SessionSetModeParams{SessionID: id, ModeID: "plan"}); err != nil {
		t.Fatal(err)
	}

	want := []string{"one", "a: one", "two", "a: two"}
	if got := onDisk(t, p.root, id); strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("a stale save rewrote messages.json to %q, want %q", got, want)
	}
	meta, err := (&session.FileStore{Root: p.root}).ReadMeta(id)
	if err != nil {
		t.Fatal(err)
	}
	if meta.Mode != "plan" {
		t.Fatalf("the stale save still owes the meta its change: mode = %q", meta.Mode)
	}
}

func TestStaleSaveWritesChangedSidecarsWithoutReplacingUntouchedOnes(t *testing.T) {
	p := newTwoProcesses(t)
	id := p.startShared(t)
	a, err := p.a.EnsureHTTPSession(context.Background(), id, p.cwd)
	if err != nil {
		t.Fatal(err)
	}
	b, err := p.b.EnsureHTTPSession(context.Background(), id, p.cwd)
	if err != nil {
		t.Fatal(err)
	}

	p.prompt(t, p.a, id, "two")
	a.SetPlan([]acp.PlanEntry{{Content: "newer plan", Status: "pending"}})
	b.AppendUILogNotice(1, "gateway notice")
	b.AddCommandGrantIfNew("go test")

	snap, err := (&session.FileStore{Root: p.root}).ReadSnapshot(id)
	if err != nil {
		t.Fatal(err)
	}
	if len(snap.Plan) != 1 || snap.Plan[0].Content != "newer plan" {
		t.Fatalf("stale save replaced the other process's plan: %v", snap.Plan)
	}
	if len(snap.UILog) != 1 || snap.UILog[0].Message != "gateway notice" {
		t.Fatalf("stale save lost its UI notice: %v", snap.UILog)
	}
	if len(snap.PermissionCommands) != 1 || snap.PermissionCommands[0] != "go test" {
		t.Fatalf("stale save lost its command grant: %v", snap.PermissionCommands)
	}
}

// A history the caller replaced in memory before the turn is the one the turn
// must run on, even when the file moved underneath it.
func TestTurnKeepsAHistoryReplacedInMemory(t *testing.T) {
	p := newTwoProcesses(t)
	id := p.startShared(t)
	liveB, err := p.b.EnsureHTTPSession(context.Background(), id, p.cwd)
	if err != nil {
		t.Fatal(err)
	}

	p.prompt(t, p.a, id, "two")
	liveB.ReplaceMessagesWithoutPersist([]llm.Message{{Role: llm.RoleUser, Content: "client prefix"}})
	p.prompt(t, p.b, id, "three")

	if got := p.seenAtStart("three"); got != 1 {
		t.Fatalf("b began its turn on %d messages, want the 1 its caller put there", got)
	}
}

// An older build without these guards writes its stale copy back over the
// bundle. That copy is a prefix of the history this process holds, so the turn
// keeps its own history instead of rolling the conversation back.
func TestTurnKeepsItsHistoryOverAnOlderCopyOnDisk(t *testing.T) {
	p := newTwoProcesses(t)
	id := p.startShared(t)
	p.prompt(t, p.a, id, "two")

	msgPath := filepath.Join(p.root, id, session.MessagesFileName)
	older, err := json.Marshal(map[string]any{
		"version":  1,
		"messages": []llm.Message{{Role: llm.RoleUser, Content: "one"}, {Role: llm.RoleAssistant, Content: "a: one"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(msgPath, older, 0o644); err != nil {
		t.Fatal(err)
	}

	p.prompt(t, p.a, id, "three")
	if got := p.seenAtStart("three"); got != 4 {
		t.Fatalf("a began its turn on %d messages, want its own 4 over the older copy", got)
	}
	want := []string{"one", "a: one", "two", "a: two", "three", "a: three"}
	if got := onDisk(t, p.root, id); strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("messages.json = %q, want %q", got, want)
	}
}

func TestTurnRereadsARewindAnotherProcessWrote(t *testing.T) {
	p := newTwoProcesses(t)
	id := p.startShared(t)
	if _, err := p.a.RewindSession(id, 0); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(p.root, id, session.MessagesFileName))
	if err != nil {
		t.Fatal(err)
	}
	var written struct {
		RewriteID string `json:"rewriteId"`
	}
	if err := json.Unmarshal(raw, &written); err != nil {
		t.Fatal(err)
	}
	if written.RewriteID == "" {
		t.Fatalf("rewind left no rewrite identity in messages.json: %s", raw)
	}

	p.prompt(t, p.b, id, "after rewind")
	if got := p.seenAtStart("after rewind"); got != 0 {
		t.Fatalf("b began after a's rewind on %d messages, want 0", got)
	}
	want := []string{"after rewind", "b: after rewind"}
	if got := onDisk(t, p.root, id); strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("messages.json = %q, want %q", got, want)
	}
}
