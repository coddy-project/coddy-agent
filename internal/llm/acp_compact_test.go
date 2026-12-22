package llm

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/llm/acptest"
)

func TestACPNativeCompactEarlyOfferAndRevocation(t *testing.T) {
	p := &acpProcess{states: map[string]*acpSessionState{}, defaults: map[string]acpSessionDefaults{}, sent: map[string]acpSentRequest{}}
	defer p.beginSetup("")()
	p.noteRequest([]byte(`{"id":1,"method":"session/new"}`))
	p.route([]byte(`{"id":1,"result":{"sessionId":"one"}}`))
	p.routeUpdate([]byte(`{"sessionId":"one","update":{"sessionUpdate":"available_commands_update","availableCommands":[{"name":"compact"}]}}`))
	p.rememberSession(acpSessionState{SessionID: "one"})
	p.rememberSession(acpSessionState{SessionID: "two"})
	p.routeUpdate([]byte(`{"sessionId":"one","update":{"sessionUpdate":"usage_update","used":96,"size":101}}`))
	if !p.compactReady("one", false, 95, false) || p.compactReady("two", true, 95, false) || p.compactReady("one", false, 96, false) {
		t.Fatal("wrong threshold, early command dropped or crossed sessions")
	}
	conv := &Conversation{AutoCompactPercent: 95, BeforeCompact: func(context.Context, bool) error {
		p.routeUpdate([]byte(`{"sessionId":"one","update":{"sessionUpdate":"available_commands_update","availableCommands":[]}}`))
		return nil
	}}
	if ok, err := p.prepareCompact(t.Context(), "one", conv); ok || err != nil {
		t.Fatalf("revoked command: %v, %v", ok, err)
	}
}

func TestACPNativeCompactCancelledBeforeDispatch(t *testing.T) {
	in, log := acpRow(t, acptest.Script{Turns: []acptest.Turn{
		{Text: []string{"reply"}, Updates: []map[string]any{
			{"sessionUpdate": "available_commands_update", "availableCommands": []any{map[string]string{"name": "compact"}}},
			{"sessionUpdate": "usage_update", "used": 99, "size": 100},
		}}, {Quiet: true, StopReason: "cancelled"}, {Text: []string{"ok"}},
	}})
	dir := t.TempDir()
	ctx := conversation(t, "compact", func(c *Conversation) { c.AutoCompactPercent = 95; c.SessionDir = dir })
	p := newACPTestProvider(t, in)
	if _, err := p.Complete(ctx, sys(u("one")), nil); err != nil {
		t.Fatal(err)
	}
	journal := func() []byte {
		b, err := os.ReadFile(filepath.Join(dir, "acp-session.json"))
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	before := journal()
	sent := false
	ctx = WithModelRequestDispatch(ctx, func() { sent = true })
	question := sys(u("one"), a("reply"), u("pending"))
	_, err := p.Complete(ctx, question, nil)
	var ae *ACPError
	if !errors.As(err, &ae) || ae.Kind != ACPErrorCancelled || sent || !bytes.Equal(before, journal()) {
		t.Fatalf("cancelled maintenance affected unsent question: %v, sent=%t", err, sent)
	}
	if _, err = p.Complete(ctx, question, nil); err != nil || !sent {
		t.Fatalf("unsent question did not run: %v, sent=%t", err, sent)
	}
	calls := acptest.Methods(acptest.ReadLog(t, log), "session/prompt")
	if len(calls) != 3 || decodePrompt(t, calls[1]).Prompt[0].Text != "/compact" || decodePrompt(t, calls[2]).Prompt[0].Text != "pending" {
		t.Fatalf("unexpected calls: %v", calls)
	}
}

func TestACPNativeCompactDoesNotTrustLoadedUsage(t *testing.T) {
	in, ctx, log := acpRestoreFixture(t, "old-usage")
	ConversationFrom(ctx).AutoCompactPercent = 95
	if _, err := newACPTestProvider(t, in).Complete(ctx, sys(u("one")), nil); err != nil {
		t.Fatal(err)
	}
	StopACPAgents()
	if _, err := newACPTestProvider(t, in).Complete(ctx, sys(u("one"), a("answer"), u("next")), nil); err != nil {
		t.Fatal(err)
	}
	rows := readACPRestoreLog(t, log)
	if len(rows) != 6 || rows[4].Method != "session/load" || bytes.Contains(rows[5].Params, []byte("/compact")) {
		t.Fatalf("unexpected replay, got %d calls", len(rows))
	}
}

func TestACPCompactLateOpenIsDiscarded(t *testing.T) {
	p := &acpProcess{sent: map[string]acpSentRequest{}}
	finish := p.beginSetup("")
	p.noteRequest([]byte(`{"id":1,"method":"session/new"}`))
	finish()
	// The caller has stopped waiting. No live setup owns this response.
	p.route([]byte(`{"id":1,"result":{"sessionId":"gone"}}`))
	if len(p.opening) != 0 {
		t.Fatal("kept an unclaimed late response")
	}
}

func TestACPCompactNeedsMatchingSession(t *testing.T) {
	in, log := acpRow(t, acptest.Script{})
	ctx := conversation(t, "blank", func(c *Conversation) { c.CompactAgent = true })
	_, err := newACPTestProvider(t, in).Complete(ctx, sys(u("/compact --agent")), nil)
	if err == nil || !bytes.Contains([]byte(err.Error()), []byte("matching")) || len(acptest.Methods(acptest.ReadLog(t, log), "session/new")) != 0 {
		t.Fatalf("expected a matching session error and no session/new; got %v", err)
	}
}

func TestACPNativeCompactLoadBoundary(t *testing.T) {
	for _, tc := range []struct {
		name                       string
		liveOffer, liveUsage, late bool
	}{
		{"historical usage", true, false, false}, {"historical offer", false, true, false},
		{"both live", true, true, false}, {"old reply after live state", true, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := &acpProcess{states: map[string]*acpSessionState{}, defaults: map[string]acpSessionDefaults{}, sent: map[string]acpSentRequest{}}
			defer p.beginSetup("")()
			if tc.late {
				p.noteRequest([]byte(`{"id":1,"method":"session/load","params":{"sessionId":"one"}}`))
			}
			p.noteRequest([]byte(`{"id":2,"method":"session/load","params":{"sessionId":"one"}}`))
			commands := []byte(`{"sessionId":"one","update":{"sessionUpdate":"available_commands_update","availableCommands":[{"name":"compact"}]}}`)
			usage := []byte(`{"sessionId":"one","update":{"sessionUpdate":"usage_update","used":99,"size":100}}`)
			p.routeUpdate(commands)
			p.routeUpdate(usage)
			p.route([]byte(`{"id":2,"result":{}}`))
			if tc.liveOffer {
				p.routeUpdate(commands)
			}
			if tc.liveUsage {
				p.routeUpdate(usage)
			}
			if tc.late {
				p.route([]byte(`{"id":1,"result":{}}`))
			}
			p.rememberSession(acpSessionState{SessionID: "one"})
			if got := p.compactReady("one", false, 95, false); got != (tc.liveOffer && tc.liveUsage) {
				t.Fatalf("compactReady=%v", got)
			}
		})
	}
}
