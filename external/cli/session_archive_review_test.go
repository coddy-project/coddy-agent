//go:build cli

package cli

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/EvilFreelancer/coddy-agent/internal/acp"
	"github.com/EvilFreelancer/coddy-agent/internal/session"
)

type gatedResumeBackend struct {
	backend
	release chan struct{}
	loadErr error
	prompts chan acp.SessionPromptParams
}

func (b gatedResumeBackend) HandleSessionLoad(context.Context, acp.SessionLoadParams) (*acp.SessionLoadResult, error) {
	<-b.release
	return nil, b.loadErr
}
func (b gatedResumeBackend) HandleSessionPromptWithSender(_ context.Context, p acp.SessionPromptParams, _ acp.UpdateSender, _ *session.PromptRunOpts) (*acp.SessionPromptResult, error) {
	b.prompts <- p
	return &acp.SessionPromptResult{StopReason: acp.StopReasonEndTurn}, nil
}

func TestCLIDirectResumeSuspendsMenuPrompts(t *testing.T) {
	for _, tc := range []struct {
		name    string
		held    bool
		loadErr error
	}{
		{name: "held discarded on success", held: true},
		{name: "held flushed on failure", held: true, loadErr: errors.New("no such session")},
		{name: "direct menu suspended", loadErr: errors.New("no such session")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := gatedResumeBackend{release: make(chan struct{}), loadErr: tc.loadErr, prompts: make(chan acp.SessionPromptParams, 1)}
			a := newReasoningAppOver(t, func(inner backend) backend {
				b.backend = inner
				return b
			})
			outgoing := a.sessionID
			released := false
			defer func() {
				if !released {
					close(b.release)
				}
			}()
			a.turnActive, a.turnSessionID = true, outgoing
			const prompt = "/goal resume"
			if tc.held {
				a.promptAfterTurn(prompt)
			}
			a.dispatchSlash("/resume sess_target")
			a.applyLoopMessage(updateMsg{sessionID: outgoing, update: turnDone{sessionID: outgoing, stop: "cancelled"}})
			if !tc.held {
				a.submitMenuPrompt(prompt)
			}
			if a.turnActive || len(a.promptsAfterTurn) != 1 {
				t.Fatalf("menu prompt escaped explicit switch: active=%t held=%v", a.turnActive, a.promptsAfterTurn)
			}
			close(b.release)
			released = true
			applyUntil(t, a, func() bool { return a.pendingResume == nil })
			if len(a.promptsAfterTurn) != 0 {
				t.Fatal("resume result left stale held prompts")
			}
			if tc.loadErr == nil {
				if a.sessionID != "sess_target" || a.turnActive {
					t.Fatal("successful resume did not discard outgoing prompt")
				}
				return
			}
			select {
			case p := <-b.prompts:
				if p.SessionID != outgoing || p.Prompt[0].Text != prompt {
					t.Fatalf("wrong replayed prompt: %+v", p)
				}
			case <-time.After(time.Second):
				t.Fatal("failed resume did not flush its held prompt")
			}
		})
	}
}

func applyUntil(t *testing.T, a *App, done func() bool) {
	t.Helper()
	timeout := time.After(time.Second)
	for !done() {
		select {
		case msg := <-a.updatesCh:
			a.applyLoopMessage(msg)
		case <-timeout:
			t.Fatal("UI update did not arrive")
		}
	}
}

type gatedArchiveReplay struct {
	backend
	archiveBackend
	started chan struct{}
	release chan struct{}
}

func (b gatedArchiveReplay) MergeSessionArchive(context.Context, string, io.Reader) (session.ArchiveInfo, error) {
	return session.ArchiveInfo{}, nil
}
func (b gatedArchiveReplay) ReplaySessionArchiveHistory(ctx context.Context, _ string, _ func()) error {
	close(b.started)
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-b.release:
		return errors.New("test stopped replay")
	}
}

func TestCLIArchiveEscapeCancelsCommittedImportReplay(t *testing.T) {
	b := gatedArchiveReplay{started: make(chan struct{}), release: make(chan struct{})}
	defer close(b.release)
	a := newReasoningAppOver(t, func(inner backend) backend {
		b.backend = inner
		return b
	})
	path := filepath.Join(t.TempDir(), "team.zip")
	if err := os.WriteFile(path, []byte("archive"), 0600); err != nil {
		t.Fatal(err)
	}
	a.startArchive("import", path, "")
	select {
	case <-b.started:
	case <-time.After(time.Second):
		t.Fatal("history replay did not start")
	}
	if !a.handleGlobalKey([]byte("\x1b")) {
		t.Fatal("Escape did not reach archive operation")
	}
	applyUntil(t, a, func() bool { return a.archiveStop == nil })
	if text := transcriptText(a); !strings.Contains(strings.Join(strings.Fields(text), " "), "archive imported, but history could not be refreshed: context canceled") {
		t.Fatalf("missing committed-import warning: %s", text)
	}
}
