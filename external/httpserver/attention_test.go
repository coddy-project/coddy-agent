//go:build http

package httpserver

import (
	"context"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/acp"
	"github.com/EvilFreelancer/coddy-agent/internal/llm"
	"github.com/EvilFreelancer/coddy-agent/internal/session"
)

func TestAttentionDetachedPermission(t *testing.T) {
	srv, _ := newDetachedPermissionServer(t)
	id := session.NewSessionID()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan struct{})
	go func() { defer close(done); _, _ = srv.RequestDetachedPermission(ctx, detachedRequest(id, "call")) }()
	waitForDetachedPrompt(t, id)
	got := srv.mgr.Attention.Snapshot()
	cancel()
	<-done
	if !got.Active || got.Event != "permission" {
		t.Fatal(got)
	}
	if got := srv.mgr.Attention.Snapshot(); got.Active || got.Event != "idle" {
		t.Fatal(got)
	}
}

func TestAttentionCancelledResume(t *testing.T) {
	f := newResumeGoalFixture(t, "echo unused")
	st := f.srv.persistedSessionState(t.Context(), f.sid)
	st.AddMessage(llm.Message{Role: llm.RoleTool, ToolCallID: f.call, Content: "already answered"})
	f.srv.runPermissionResume(t.Context(), f.sid, f.call, &acp.PermissionResult{Outcome: "selected", OptionID: "reject"})
	if got := f.mgr.Attention.Snapshot(); got.Active || got.Event != "error" {
		t.Fatal(got)
	}
}
