package session_test

import (
	"github.com/EvilFreelancer/coddy-agent/internal/acp"
	"github.com/EvilFreelancer/coddy-agent/internal/session"
	"testing"
)

func TestWorkspaceTabPersistsAndIntersects(t *testing.T) {
	for _, tools := range [][]string{nil, {}, {"read", "grep"}} {
		l := newLifecycleManager(t)
		ctx := t.Context()
		res, err := l.mgr.HandleSessionNew(ctx, acp.SessionNewParams{CWD: l.root})
		if err != nil {
			t.Fatal(err)
		}
		st := l.mgr.SessionByID(res.SessionID)
		tab := session.WorkspaceTab{Key: "demo/code", Tools: tools}
		if err = l.mgr.BindWorkspaceTab(ctx, st, l.root, tab); err != nil {
			t.Fatal(err)
		}
		if err = l.mgr.BindWorkspaceTab(ctx, st, l.root, tab); err == nil {
			t.Fatal("replaced existing tab")
		}
		l.mgr.ForgetLiveSession(st.ID)
		if _, err = l.mgr.HandleSessionLoad(ctx, acp.SessionLoadParams{SessionID: st.ID, CWD: l.root}); err != nil {
			t.Fatal(err)
		}
		st = l.mgr.SessionByID(res.SessionID)
		if got := st.WorkspaceTab(); got == nil || got.Key != tab.Key || (got.Tools == nil) != (tools == nil) {
			t.Fatalf("restored %+v", got)
		}
		if st.GetTurnRestriction().Allows("write") != (tools == nil) {
			t.Fatal("tool restriction lost")
		}
		st.SetTurnRestriction(&session.TurnRestriction{AllowedTools: []string{"read", "write"}, AskAlways: true, ConfineToWorkspace: true})
		r := st.GetTurnRestriction()
		if !r.AskAlways || !r.ConfineToWorkspace || r.Allows("grep") || r.Allows("read") != (len(tools) > 0 || tools == nil) {
			t.Fatalf("incorrect intersection: %+v", r)
		}
	}
}
