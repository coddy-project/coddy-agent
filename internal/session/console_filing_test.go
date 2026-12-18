package session

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"reflect"
	"sync/atomic"
	"testing"
	"time"

	"github.com/EvilFreelancer/coddy-agent/internal/acp"
	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/llm"
)

func filingManager(t *testing.T, store *FileStore) (*Manager, *State) {
	t.Helper()
	cwd := t.TempDir()
	cfg := &config.Config{Paths: config.Paths{Home: cwd, CWD: cwd}, Providers: []config.ProviderConfig{{Name: "test", Type: "openai", APIKey: "test"}}, Models: []config.ModelEntry{{Model: "test/model"}}, Agent: config.Agent{Model: "test/model"}}
	runner := func(context.Context, *State, []acp.ContentBlock, acp.UpdateSender) (string, error) {
		return "end_turn", nil
	}
	m := NewManager(cfg, mcpTestSender{}, runner, slog.New(slog.DiscardHandler), cwd, store)
	t.Cleanup(m.CloseMCP)
	result, err := m.HandleSessionNew(context.Background(), acp.SessionNewParams{CWD: cwd})
	if err != nil {
		t.Fatal(err)
	}
	return m, m.SessionByID(result.SessionID)
}

func filingPrompt(t *testing.T, m *Manager, st *State, text string, auto bool) {
	t.Helper()
	_, err := m.HandleSessionPromptWithSender(context.Background(), acp.SessionPromptParams{SessionID: st.ID, Prompt: []acp.ContentBlock{{Type: "text", Text: text}}}, nil, &PromptRunOpts{AutoDescribe: auto, SkipUsagePublish: true})
	if err != nil {
		t.Fatal(err)
	}
}

func waitFiling(t *testing.T, ch <-chan struct{}) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for filing worker")
	}
}

func TestConsoleFilingFirstPromptAndFollowups(t *testing.T) {
	m, st := filingManager(t, &FileStore{Root: t.TempDir()})
	started, release := make(chan struct{}), make(chan struct{})
	var calls atomic.Int32
	m.consoleFiling.describe = func(ctx context.Context, cfg *config.Config, model, cwd, text string) (string, []string, error) {
		calls.Add(1)
		if model != "test/model" || cwd != st.GetCWD() || text != "repair session naming" {
			t.Errorf("model=%q cwd=%q text=%q", model, cwd, text)
		}
		close(started)
		<-release
		return "Session naming repair", []string{"console", "sessions"}, nil
	}
	// Returning while the model is held proves the turn does not wait for naming.
	filingPrompt(t, m, st, "repair session naming", true)
	waitFiling(t, started)
	filingPrompt(t, m, st, "follow up", true)
	close(release)
	m.consoleFiling.wg.Wait()
	if got := calls.Load(); got != 1 {
		t.Fatalf("calls = %d, want 1", got)
	}
	if got := st.GetTitlePinned(); got != "Session naming repair" {
		t.Fatalf("title = %q", got)
	}
	if got := st.GetTags(); !reflect.DeepEqual(got, []string{"console", "sessions"}) {
		t.Fatalf("tags = %v", got)
	}
	snap, err := m.store.ReadSnapshot(st.ID)
	if err != nil {
		t.Fatal(err)
	}
	if snap.Meta.TitlePinned != "Session naming repair" || !reflect.DeepEqual(snap.Meta.Tags, []string{"console", "sessions"}) {
		t.Fatalf("persisted metadata = %+v", snap.Meta)
	}
}

func TestConsoleFilingPreservesConcurrentManualEdits(t *testing.T) {
	for _, tc := range []struct {
		name  string
		edit  func(*State)
		title string
		tags  []string
	}{
		{"both", func(s *State) { s.SetTitlePinned("Manual title"); s.SetTags([]string{"manual"}) }, "Manual title", []string{"manual"}},
		{"clear", func(s *State) { s.SetTitlePinned(""); s.SetTags(nil) }, "", nil},
		{"title only", func(s *State) { s.SetTitlePinned("Manual title") }, "Manual title", []string{"generated"}},
		{"tags only", func(s *State) { s.SetTags([]string{"manual"}) }, "Generated title", []string{"manual"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, st := filingManager(t, nil)
			started, release := make(chan struct{}), make(chan struct{})
			m.consoleFiling.describe = func(context.Context, *config.Config, string, string, string) (string, []string, error) {
				close(started)
				<-release
				return "Generated title", []string{"generated"}, nil
			}
			filingPrompt(t, m, st, "first prompt", true)
			waitFiling(t, started)
			tc.edit(st)
			close(release)
			m.consoleFiling.wg.Wait()
			if got := st.GetTitlePinned(); got != tc.title {
				t.Errorf("title = %q, want %q", got, tc.title)
			}
			if got := st.GetTags(); !reflect.DeepEqual(got, tc.tags) {
				t.Errorf("tags = %v, want %v", got, tc.tags)
			}
		})
	}
}

func TestConsoleFilingSkipsTurnAlreadyWrittenByOtherManager(t *testing.T) {
	store := &FileStore{Root: t.TempDir()}
	m, st := filingManager(t, store)
	other := NewManager(m.activeCfg(), mcpTestSender{}, nil, slog.New(slog.DiscardHandler), st.GetCWD(), &FileStore{Root: store.Root})
	defer other.CloseMCP()
	_, err := other.HandleSessionLoad(context.Background(), acp.SessionLoadParams{SessionID: st.ID, CWD: st.GetCWD()})
	if err != nil {
		t.Fatal(err)
	}
	other.SessionByID(st.ID).AddMessage(llm.Message{Role: llm.RoleUser, Content: "the first prompt"})
	var calls atomic.Int32
	m.consoleFiling.describe = func(context.Context, *config.Config, string, string, string) (string, []string, error) {
		calls.Add(1)
		return "Generated", nil, nil
	}
	filingPrompt(t, m, st, "a later prompt", true)
	m.consoleFiling.wg.Wait()
	if calls.Load() != 0 {
		t.Fatal("described a follow-up after another manager's first turn")
	}
}

func TestConsoleFilingPreservesOtherManagersMetadata(t *testing.T) {
	store := &FileStore{Root: t.TempDir()}
	m, st := filingManager(t, store)
	started, release := make(chan struct{}), make(chan struct{})
	m.consoleFiling.describe = func(context.Context, *config.Config, string, string, string) (string, []string, error) {
		close(started)
		<-release
		return "Generated title", []string{"generated"}, nil
	}
	filingPrompt(t, m, st, "first prompt", true)
	waitFiling(t, started)
	other := NewManager(m.activeCfg(), mcpTestSender{}, nil, slog.New(slog.DiscardHandler), st.GetCWD(), &FileStore{Root: store.Root})
	defer other.CloseMCP()
	_, err := other.HandleSessionLoad(context.Background(), acp.SessionLoadParams{SessionID: st.ID, CWD: st.GetCWD()})
	if err != nil {
		t.Fatal(err)
	}
	otherState := other.SessionByID(st.ID)
	otherState.SetTitlePinned("Manual title")
	otherState.SetTags([]string{"manual"})
	close(release)
	m.consoleFiling.wg.Wait()
	snap, err := store.ReadSnapshot(st.ID)
	if err != nil {
		t.Fatal(err)
	}
	if snap.Meta.TitlePinned != "Manual title" || !reflect.DeepEqual(snap.Meta.Tags, []string{"manual"}) {
		t.Fatalf("other manager's metadata overwritten: %+v", snap.Meta)
	}
}

func TestConsoleFilingPreservesOtherManagersClear(t *testing.T) {
	store := &FileStore{Root: t.TempDir()}
	m, st := filingManager(t, store)
	started, release := make(chan struct{}), make(chan struct{})
	m.consoleFiling.describe = func(context.Context, *config.Config, string, string, string) (string, []string, error) {
		close(started)
		<-release
		return "Generated", []string{"generated"}, nil
	}
	filingPrompt(t, m, st, "first prompt", true)
	waitFiling(t, started)
	other := NewManager(m.activeCfg(), mcpTestSender{}, nil, slog.New(slog.DiscardHandler), st.GetCWD(), &FileStore{Root: store.Root})
	defer other.CloseMCP()
	_, err := other.HandleSessionLoad(context.Background(), acp.SessionLoadParams{SessionID: st.ID, CWD: st.GetCWD()})
	if err != nil {
		t.Fatal(err)
	}
	otherState := other.SessionByID(st.ID)
	otherState.SetTitlePinned("temporary")
	otherState.SetTags([]string{"temporary"})
	otherState.SetTitlePinned("")
	otherState.SetTags(nil)
	close(release)
	m.consoleFiling.wg.Wait()
	snap, err := store.ReadSnapshot(st.ID)
	if err != nil {
		t.Fatal(err)
	}
	if snap.Meta.TitlePinned != "" || len(snap.Meta.Tags) != 0 {
		t.Fatalf("other manager's clear overwritten: %+v", snap.Meta)
	}
}

func TestConsoleFilingPreservesClearWithinOneClockTick(t *testing.T) {
	meta := func() diskStamp {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, sessionMetaFile), []byte(`{}`), 0o600); err != nil {
			t.Fatal(err)
		}
		return statMeta(dir)
	}
	before, after := meta(), meta()
	after.modTime = before.modTime
	st := &State{diskMeta: before, TitlePinned: "Generated", Tags: []string{"generated"},
		filingPendingTitle: true, filingPendingTags: true}
	st.reconcileConsoleFiling(SessionMeta{}, true, after)
	if st.TitlePinned != "" || len(st.Tags) != 0 {
		t.Fatal("generated metadata overwrote a manual clear within the same clock tick")
	}
}

func TestConsoleFilingErrorDoesNotFallback(t *testing.T) {
	m, st := filingManager(t, nil)
	m.consoleFiling.describe = func(context.Context, *config.Config, string, string, string) (string, []string, error) {
		return "fallback title", []string{"fallback"}, errors.New("provider failed")
	}
	filingPrompt(t, m, st, "first prompt", true)
	m.consoleFiling.wg.Wait()
	if st.GetTitlePinned() != "" || len(st.GetTags()) != 0 {
		t.Fatalf("failed call changed metadata: %q %v", st.GetTitlePinned(), st.GetTags())
	}
}

func TestConsoleFilingRequiresOptInAndNeverDescribesFollowup(t *testing.T) {
	m, st := filingManager(t, nil)
	var calls atomic.Int32
	m.consoleFiling.describe = func(context.Context, *config.Config, string, string, string) (string, []string, error) {
		calls.Add(1)
		return "Generated", nil, nil
	}
	filingPrompt(t, m, st, "first prompt", false)
	filingPrompt(t, m, st, "follow up", true)
	m.consoleFiling.wg.Wait()
	if calls.Load() != 0 {
		t.Fatalf("generated on a follow-up: %d calls", calls.Load())
	}
}

func TestConsoleFilingManagerShutdownCancelsCall(t *testing.T) {
	m, st := filingManager(t, nil)
	started := make(chan struct{})
	m.consoleFiling.describe = func(ctx context.Context, _ *config.Config, _, _, _ string) (string, []string, error) {
		close(started)
		<-ctx.Done()
		return "late title", []string{"late"}, nil
	}
	filingPrompt(t, m, st, "first prompt", true)
	waitFiling(t, started)
	m.CloseMCP()
	if st.GetTitlePinned() != "" || len(st.GetTags()) != 0 {
		t.Fatalf("shutdown accepted a late result")
	}
}

func TestConsoleFilingAttachmentOnlyDoesNotNameFollowup(t *testing.T) {
	m, st := filingManager(t, nil)
	var calls atomic.Int32
	m.consoleFiling.describe = func(context.Context, *config.Config, string, string, string) (string, []string, error) {
		calls.Add(1)
		return "Generated", nil, nil
	}
	_, err := m.HandleSessionPromptWithSender(context.Background(), acp.SessionPromptParams{
		SessionID: st.ID,
		Prompt:    []acp.ContentBlock{{Type: "image"}},
	}, nil, &PromptRunOpts{AutoDescribe: true, SkipUsagePublish: true})
	if err != nil {
		t.Fatal(err)
	}
	filingPrompt(t, m, st, "follow up", true)
	m.consoleFiling.wg.Wait()
	if calls.Load() != 0 {
		t.Fatal("an attachment-only first prompt was followed by a naming call")
	}
}

func TestConsoleFilingSettingsOnlyAndTurnModel(t *testing.T) {
	m, st := filingManager(t, nil)
	m.activeCfg().Models = append(m.activeCfg().Models, config.ModelEntry{Model: "test/other"})
	var calls atomic.Int32
	m.consoleFiling.describe = func(_ context.Context, _ *config.Config, model, _, text string) (string, []string, error) {
		calls.Add(1)
		if model != "test/other" || text != "actual work" {
			t.Errorf("describe model=%q text=%q", model, text)
		}
		return "Actual work", nil, nil
	}
	filingPrompt(t, m, st, "/model test/model", true)
	if calls.Load() != 0 {
		t.Fatal("settings-only submission started a description")
	}
	filingPrompt(t, m, st, "/model test/other --once actual work", true)
	m.consoleFiling.wg.Wait()
	if calls.Load() != 1 || st.GetTitlePinned() != "Actual work" {
		t.Fatalf("calls=%d title=%q", calls.Load(), st.GetTitlePinned())
	}
}

func TestConsoleFilingDoesNotDescribeReopenedEmptySession(t *testing.T) {
	m, st := filingManager(t, &FileStore{Root: t.TempDir()})
	id, cwd := st.ID, st.GetCWD()
	m.ForgetLiveSession(id)
	m.SetPreferredSessionID(id)
	result, err := m.HandleSessionNew(context.Background(), acp.SessionNewParams{CWD: cwd})
	if err != nil {
		t.Fatal(err)
	}
	reopened := m.SessionByID(result.SessionID)
	var calls atomic.Int32
	m.consoleFiling.describe = func(context.Context, *config.Config, string, string, string) (string, []string, error) {
		calls.Add(1)
		return "Generated", nil, nil
	}
	filingPrompt(t, m, reopened, "first prompt after reopen", true)
	m.consoleFiling.wg.Wait()
	if calls.Load() != 0 {
		t.Fatal("described a reopened empty session")
	}
}
