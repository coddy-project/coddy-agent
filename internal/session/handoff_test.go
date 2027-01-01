package session

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/EvilFreelancer/coddy-agent/internal/acp"
	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/workspace"
)

func handoffListed(m *Manager, cwd, id string) bool {
	return m.HandoffChatEligible(cwd, SessionListEntry{SessionID: id, bundleDir: filepath.Join(m.store.Root, id)})
}

func TestHandoffLiteralAndLifetime(t *testing.T) {
	cwd := t.TempDir()
	if err := os.WriteFile(filepath.Join(cwd, "secret.txt"), []byte("not for hydration"), 0o600); err != nil {
		t.Fatal(err)
	}
	seen := make(chan []acp.ContentBlock, 2)
	done := make(chan error, 1)
	type jobKey struct{}
	m := newHandoffTestManager(t, cwd, func(ctx context.Context, st *State, blocks []acp.ContentBlock, _ acp.UpdateSender) (string, error) {
		if ctx.Value(jobKey{}) != nil || st.EffectiveMode() != string(ModeAsk) || st.GetPermissionMode() != "ask" {
			done <- fmt.Errorf("handoff inherited job rights or changed target settings")
			return "", nil
		}
		seen <- blocks
		<-ctx.Done()
		done <- ctx.Err()
		return string(acp.StopReasonCancelled), nil
	})
	target := makeHandoffTestChat(t, m, cwd)
	target.SetMode(string(ModeAsk))
	target.SetPermissionMode("ask")
	mode := string(ModePlan)
	if _, err := m.ApplySessionSettings(t.Context(), target.ID, SettingsChange{Mode: &mode, Turns: 1}); err != nil {
		t.Fatal(err)
	}
	caller, cancelCaller := context.WithCancel(context.WithValue(t.Context(), jobKey{}, "job"))
	defer cancelCaller()
	daemon, cancelDaemon := context.WithCancel(context.WithValue(t.Context(), jobKey{}, "daemon values"))
	defer cancelDaemon()
	const text = "[Scheduled job delivery]\n/agent\n@secret.txt @plans"
	id, status, err := m.HandoffChat(caller, daemon, cwd, target.ID, text, mcpTestSender{}, nil)
	if err != nil || id != target.ID || status != "started" {
		t.Fatalf("got %q %q %v", id, status, err)
	}
	cancelCaller()
	if got := handoffReceive(t, seen); len(got) != 1 || got[0].Text != text {
		t.Fatalf("literal prompt changed: %#v", got)
	}
	select {
	case err := <-done:
		t.Fatalf("caller cancellation ended accepted turn: %v", err)
	default:
	}
	id, status, err = m.HandoffChat(t.Context(), daemon, cwd, target.ID, text, mcpTestSender{}, nil)
	if err != nil || id != target.ID || status != "queued" {
		t.Fatalf("got %q %q %v", id, status, err)
	}
	if q := target.QueuedMessages(); len(q) != 1 || q[0].Text != text || !q[0].Literal || q[0].Mode != QueueModeSteer {
		t.Fatalf("queue = %#v", q)
	}
	cancelDaemon()
	if err := handoffReceive(t, done); !errors.Is(err, context.Canceled) {
		t.Fatalf("daemon cancellation: %v", err)
	}
}

func TestHandoffEligibility(t *testing.T) {
	cwd, other := t.TempDir(), t.TempDir()
	m := newHandoffTestManager(t, cwd, nil)
	for _, tc := range []struct {
		name   string
		update func(*State)
	}{
		{"archived", func(s *State) { s.SetArchivedWithoutPersist(true, "") }},
		{"gateway", func(s *State) { s.SetOriginWithoutPersist("gateway:telegram") }},
		{"print", func(s *State) { s.SetOriginWithoutPersist(PrintOrigin) }},
		{"job", func(s *State) { s.SetSchedulerJobWithoutPersist("job") }},
		{"child", func(s *State) { s.SetSubagentMeta(SubagentMeta{ParentSessionID: "parent"}) }},
		{"workspace-tab", func(s *State) { s.restoreWorkspaceTab(&WorkspaceTab{}) }},
		{"extra-folder", func(s *State) { s.SetAdditionalDirectoriesWithoutPersist([]string{other}) }},
		{"group", func(s *State) { s.setGroupSnapshot(&workspace.Group{Folders: []workspace.Folder{{Path: other}}}) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			st := makeHandoffTestChat(t, m, cwd)
			tc.update(st)
			if handoffListed(m, cwd, st.ID) {
				t.Fatal("ineligible live target passed")
			}
			if err := m.store.Save(st); err != nil {
				t.Fatal(err)
			}
			m.ForgetLiveSession(st.ID)
			if handoffListed(m, cwd, st.ID) {
				t.Fatal("ineligible disk target passed")
			}
			if _, _, err := m.HandoffChat(t.Context(), t.Context(), cwd, st.ID, "Delivery", mcpTestSender{}, nil); err == nil || m.getSession(st.ID) != nil {
				t.Fatalf("ineligible target loaded or accepted: %v", err)
			}
		})
	}
	st := makeHandoffTestChat(t, m, cwd)
	m.ForgetLiveSession(st.ID)
	if !handoffListed(m, cwd, st.ID) || handoffListed(m, other, st.ID) {
		t.Fatal("incorrect workspace eligibility")
	}
	for _, id := range []string{"../escape", "nonexistent", " "} {
		if _, _, err := m.HandoffChat(t.Context(), t.Context(), cwd, id, "Delivery", mcpTestSender{}, nil); err == nil {
			t.Fatalf("accepted %q", id)
		}
	}
}

func TestHandoffForeignLiveChatNeverReachesAdmission(t *testing.T) {
	cwd := t.TempDir()
	m := newHandoffTestManager(t, cwd, nil)
	st := makeHandoffTestChat(t, m, cwd)
	attempted := false
	m.testHooks.beforeTurnAdmission = func(string) { attempted = true }
	if _, _, err := m.HandoffChat(t.Context(), t.Context(), t.TempDir(), st.ID, "Delivery", mcpTestSender{}, nil); err == nil || attempted {
		t.Fatalf("unauthorized target reached turn admission: attempted=%v, err=%v", attempted, err)
	}
}

func TestHandoffLockBoundary(t *testing.T) {
	cwd := t.TempDir()
	seen := make(chan string, 2)
	m := newHandoffTestManager(t, cwd, func(_ context.Context, _ *State, blocks []acp.ContentBlock, _ acp.UpdateSender) (string, error) {
		seen <- blocks[0].Text
		return string(acp.StopReasonEndTurn), nil
	})
	st := makeHandoffTestChat(t, m, cwd)
	unlock, err := m.AcquireComposerTurnLock(st.ID, st)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := m.HandoffChat(t.Context(), t.Context(), cwd, st.ID, "Not accepted", mcpTestSender{}, nil); !errors.Is(err, ErrSessionTurnBusy) {
		unlock()
		t.Fatalf("lock without a queue: %v", err)
	}
	// The first attempt must lose to the lock. Release only when the
	// bounded retry reaches its own admission.
	attempt := 0
	m.testHooks.beforeTurnAdmission = func(string) {
		attempt++
		if attempt == 2 {
			unlock()
		}
	}
	_, status, err := m.HandoffChat(t.Context(), t.Context(), cwd, st.ID, "Delivery after boundary", mcpTestSender{}, nil)
	if err != nil || status != "started" || attempt != 2 {
		t.Fatalf("retry: status %q, error %v, attempts %d", status, err, attempt)
	}
	if got := handoffReceive(t, seen); got != "Delivery after boundary" {
		t.Fatal(got)
	}
}

func newHandoffTestManager(t *testing.T, cwd string, run AgentRunner) *Manager {
	t.Helper()
	m := NewManager(&config.Config{Paths: config.Paths{Home: t.TempDir()}}, mcpTestSender{}, run, slog.New(slog.DiscardHandler), cwd, &FileStore{Root: t.TempDir()})
	t.Cleanup(func() {
		m.mu.RLock()
		states := make([]*State, 0, len(m.sessions))
		for _, st := range m.sessions {
			states = append(states, st)
		}
		m.mu.RUnlock()
		deadline := time.NewTimer(5 * time.Second)
		defer deadline.Stop()
		tick := time.NewTicker(time.Millisecond)
		defer tick.Stop()
		for _, st := range states {
			for m.PromptTurnLockHeld(st) || m.SessionTurnActiveInProcess(st.ID) {
				select {
				case <-deadline.C:
					t.Errorf("turn did not finish: %s", st.ID)
					return
				case <-tick.C:
				}
			}
		}
	})
	return m
}

func makeHandoffTestChat(t *testing.T, m *Manager, cwd string) *State {
	t.Helper()
	res, err := m.HandleSessionNew(t.Context(), acp.SessionNewParams{CWD: cwd})
	if err != nil {
		t.Fatal(err)
	}
	return m.getSession(res.SessionID)
}

func handoffReceive[T any](t *testing.T, c <-chan T) T {
	t.Helper()
	select {
	case got := <-c:
		return got
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for handoff")
	}
	var zero T
	return zero
}

func TestHandoffDiskAndFreshTargets(t *testing.T) {
	cwd := t.TempDir()
	seen := make(chan string, 2)
	m := newHandoffTestManager(t, cwd, func(_ context.Context, st *State, _ []acp.ContentBlock, _ acp.UpdateSender) (string, error) {
		seen <- st.ID
		return string(acp.StopReasonEndTurn), nil
	})
	st := makeHandoffTestChat(t, m, cwd)
	m.ForgetLiveSession(st.ID)
	m.SetPreferredSessionID("preferred")
	for _, requested := range []string{st.ID, ""} {
		id, status, err := m.HandoffChat(t.Context(), t.Context(), cwd, requested, "Delivery", mcpTestSender{}, nil)
		if err != nil || status != "started" || id == "preferred" || (requested != "" && id != requested) {
			t.Fatalf("handoff %q = %q %q %v", requested, id, status, err)
		}
		if read := handoffReceive(t, seen); read != id {
			t.Fatalf("runner received %q, want %q", read, id)
		}
		if !handoffListed(m, cwd, id) {
			t.Fatalf("delivered chat %q not eligible", id)
		}
	}
	if normal := makeHandoffTestChat(t, m, cwd); normal.ID != "preferred" {
		t.Fatalf("handoff consumed the interactive preferred ID: %q", normal.ID)
	}
}

func TestHandoffRejectsDeletionAtAdmission(t *testing.T) {
	cwd := t.TempDir()
	seen := make(chan struct{}, 1)
	m := newHandoffTestManager(t, cwd, func(context.Context, *State, []acp.ContentBlock, acp.UpdateSender) (string, error) {
		seen <- struct{}{}
		return string(acp.StopReasonEndTurn), nil
	})
	st := makeHandoffTestChat(t, m, cwd)
	m.testHooks.beforeTurnAdmissionRecheck = func(id string) { m.markDeleting([]string{id}, true) }
	if _, _, err := m.HandoffChat(t.Context(), t.Context(), cwd, st.ID, "Delivery", mcpTestSender{}, nil); !errors.Is(err, ErrSessionDeleting) {
		t.Fatalf("deleting target: %v", err)
	}
	if handoffListed(m, cwd, st.ID) || st.MessageQueueOpen() {
		t.Fatal("deleting target still accepts work")
	}
	select {
	case <-seen:
		t.Fatal("deleting target reached runner")
	default:
	}
}

func TestHandoffCallerCancelsBeforeAcceptance(t *testing.T) {
	cwd := t.TempDir()
	seen := make(chan struct{}, 1)
	m := newHandoffTestManager(t, cwd, func(context.Context, *State, []acp.ContentBlock, acp.UpdateSender) (string, error) {
		seen <- struct{}{}
		return string(acp.StopReasonEndTurn), nil
	})
	st := makeHandoffTestChat(t, m, cwd)
	entered, release := make(chan struct{}), make(chan struct{})
	m.testHooks.beforeTurnAdmissionRecheck = func(string) { close(entered); <-release }
	caller, cancel := context.WithCancel(t.Context())
	defer cancel()
	outcome := make(chan error, 1)
	go func() {
		_, _, err := m.HandoffChat(caller, t.Context(), cwd, st.ID, "Delivery", mcpTestSender{}, nil)
		outcome <- err
	}()
	handoffReceive(t, entered)
	cancel()
	err := handoffReceive(t, outcome)
	close(release)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled caller: %v", err)
	}
	deadline := time.NewTimer(5 * time.Second)
	defer deadline.Stop()
	tick := time.NewTicker(time.Millisecond)
	defer tick.Stop()
	for m.SessionTurnActiveInProcess(st.ID) {
		select {
		case <-deadline.C:
			t.Fatal("canceled admission did not release its turn")
		case <-tick.C:
		}
	}
	select {
	case <-seen:
		t.Fatal("canceled handoff reached runner")
	default:
	}
}

func TestHandoffQueuedLiteralReachesTurnBoundary(t *testing.T) {
	cwd := t.TempDir()
	if err := os.WriteFile(filepath.Join(cwd, "secret.txt"), []byte("not for hydration"), 0o600); err != nil {
		t.Fatal(err)
	}
	entered, release := make(chan struct{}), make(chan struct{})
	seen := make(chan []acp.ContentBlock, 2)
	effective := make(chan string, 1)
	m := newHandoffTestManager(t, cwd, func(_ context.Context, state *State, blocks []acp.ContentBlock, _ acp.UpdateSender) (string, error) {
		if blocks[0].Text == "Operator prompt" {
			close(entered)
			<-release
		} else {
			effective <- state.EffectivePermissionMode()
			seen <- blocks
		}
		return string(acp.StopReasonEndTurn), nil
	})
	st := makeHandoffTestChat(t, m, cwd)
	mode := config.PermModeAcceptEdits
	if _, err := m.ApplySessionSettings(t.Context(), st.ID, SettingsChange{PermissionMode: &mode, Turns: 1}); err != nil {
		t.Fatal(err)
	}
	finished := make(chan error, 1)
	go func() {
		_, err := m.HandleSessionPromptWithSender(t.Context(), acp.SessionPromptParams{SessionID: st.ID, Prompt: []acp.ContentBlock{{Type: acp.ContentTypeText, Text: "Operator prompt"}}}, mcpTestSender{}, nil)
		finished <- err
	}()
	handoffReceive(t, entered)
	const text = "Scheduled job delivery\n@secret.txt"
	_, status, err := m.HandoffChat(t.Context(), t.Context(), cwd, st.ID, text, mcpTestSender{}, nil)
	close(release)
	if err != nil || status != "queued" {
		t.Fatalf("handoff = %q %v", status, err)
	}
	if err := handoffReceive(t, finished); err != nil {
		t.Fatal(err)
	}
	if got := handoffReceive(t, seen); len(got) != 1 || got[0].Text != text {
		t.Fatalf("queued prompt was not literal: %#v", got)
	}
	if got := handoffReceive(t, effective); got != mode || st.EffectivePermissionMode() == mode {
		t.Fatalf("queued steer used %q, or the override outlived its turn", got)
	}
	if len(seen) != 0 || len(st.QueuedMessages()) != 0 || st.MessageQueueOpen() {
		t.Fatal("handoff was duplicated or left queued")
	}
}

func TestHandoffFreshCancellationCleansUp(t *testing.T) {
	cwd := t.TempDir()
	m := newHandoffTestManager(t, cwd, func(context.Context, *State, []acp.ContentBlock, acp.UpdateSender) (string, error) {
		return string(acp.StopReasonEndTurn), nil
	})
	entered, release := make(chan string, 1), make(chan struct{})
	m.testHooks.beforeTurnAdmissionRecheck = func(id string) { entered <- id; <-release }
	caller, cancel := context.WithCancel(t.Context())
	defer cancel()
	outcome := make(chan error, 1)
	go func() {
		_, _, err := m.HandoffChat(caller, t.Context(), cwd, "", "Delivery", mcpTestSender{}, nil)
		outcome <- err
	}()
	id := handoffReceive(t, entered)
	cancel()
	close(release)
	if err := handoffReceive(t, outcome); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled caller: %v", err)
	}
	if m.getSession(id) != nil || m.store.HasPersistedSnapshot(id) {
		t.Fatal("canceled fresh handoff left a provisional chat")
	}
	retry, status, err := m.HandoffChat(t.Context(), t.Context(), cwd, "", "Retry", mcpTestSender{}, nil)
	if err != nil || status != "started" || retry == id {
		t.Fatalf("retry: %q %q %v", retry, status, err)
	}
}

func TestHandoffStartedQueueAndFinalAuthorization(t *testing.T) {
	cwd := t.TempDir()
	release := make(chan struct{})
	defer close(release)
	m := newHandoffTestManager(t, cwd, func(_ context.Context, _ *State, blocks []acp.ContentBlock, _ acp.UpdateSender) (string, error) {
		if blocks[0].Text == "First" {
			<-release
		}
		return string(acp.StopReasonEndTurn), nil
	})
	st := makeHandoffTestChat(t, m, cwd)
	revoked := errors.New("grant revoked")
	var admitted bool
	m.testHooks.beforeTurnAdmissionRecheck = func(string) { admitted = true }
	auth := func() error {
		if !admitted {
			return errors.New("grant checked before admission")
		}
		// The grant callback must not run under the manager lock.
		m.mu.Lock()
		defer m.mu.Unlock()
		if m.sessions[st.ID] != st {
			return errors.New("target changed during authorization")
		}
		return revoked
	}
	if _, _, err := m.HandoffChat(t.Context(), t.Context(), cwd, st.ID, "Denied", mcpTestSender{}, auth); !errors.Is(err, revoked) {
		t.Fatalf("idle denial: %v", err)
	}
	if st.MessageQueueOpen() {
		t.Fatal("rejected admission opened queue")
	}
	if _, status, err := m.HandoffChat(t.Context(), t.Context(), cwd, st.ID, "First", mcpTestSender{}, nil); err != nil || status != "started" {
		t.Fatalf("first admission: %q %v", status, err)
	}
	if !st.MessageQueueOpen() {
		t.Fatal("started was reported before the queue opened")
	}
	if _, _, err := m.HandoffChat(t.Context(), t.Context(), cwd, st.ID, "Denied steer", mcpTestSender{}, auth); !errors.Is(err, revoked) {
		t.Fatalf("queued denial: %v", err)
	}
	if len(st.QueuedMessages()) != 0 {
		t.Fatal("revoked grant appended a steer")
	}
	if _, status, err := m.HandoffChat(t.Context(), t.Context(), cwd, st.ID, "Second", mcpTestSender{}, nil); err != nil || status != "queued" {
		t.Fatalf("immediate second sender: %q %v", status, err)
	}
}
