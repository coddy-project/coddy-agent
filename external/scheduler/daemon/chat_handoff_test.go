//go:build scheduler

package daemon

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	schedservice "github.com/EvilFreelancer/coddy-agent/external/scheduler/service"
	"github.com/EvilFreelancer/coddy-agent/external/scheduler/storage"
	"github.com/EvilFreelancer/coddy-agent/internal/session"
	"github.com/EvilFreelancer/coddy-agent/internal/tools"
)

func chatJob(t *testing.T, project bool) (*schedulerRunsState, storage.JobSnapshot) {
	t.Helper()
	s := &schedulerRunsState{}
	if err := s.reset(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.close)
	if project {
		if err := s.committedProjectJob("ci", "0 4 * * *"); err != nil {
			t.Fatal(err)
		}
	} else if err := s.jobWithInstruction("ci", "Check CI"); err != nil {
		t.Fatal(err)
	}
	snap, err := storage.ReadSnapshot(s.jobRef("ci"))
	if err != nil || snap.Err != nil {
		t.Fatalf("read job: %v, %v", err, snap.Err)
	}
	if s.rt.chatTools(snap, s.cwd, "run") != nil {
		t.Fatal("implicit access without a grant")
	}
	if err := grantChatAccess(s, "ci"); err != nil {
		t.Fatal(err)
	}
	return s, snap
}

func TestChatHandoffRequiresExactJobAndWorkspace(t *testing.T) {
	s, snap := chatJob(t, false)
	other := t.TempDir()
	if s.rt.chatTools(snap, other, "run") != nil {
		t.Fatal("grant followed a changed cwd")
	}
	if err := s.writeJob("ci", "0 3 * * *", "Different instructions", ""); err != nil {
		t.Fatal(err)
	}
	changed, err := storage.ReadSnapshot(snap.Ref)
	if err != nil {
		t.Fatal(err)
	}
	if s.rt.chatTools(changed, s.cwd, "run") != nil {
		t.Fatal("grant followed edited job")
	}
	clone := snap
	clone.Ref = storage.JobRef{Scope: storage.ScopeProject, Workspace: s.workspace(), ID: "ci"}
	if s.rt.chatTools(clone, s.cwd, "run") != nil {
		t.Fatal("user grant applied to a project job")
	}
	path := filepath.Join(s.home, "scheduler-handoffs.json")
	for _, data := range []string{`[{}]`, `[] {}`, `[{"typo":true}]`, `not JSON`} {
		if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
		if s.rt.chatTools(snap, s.cwd, "run") != nil {
			t.Fatalf("accepted malformed grant %s", data)
		}
	}
}

func TestChatHandoffGrantCannotFollowSymlink(t *testing.T) {
	s, snap := chatJob(t, false)
	alias := filepath.Join(t.TempDir(), "workspace")
	if err := os.Symlink(s.cwd, alias); err != nil {
		t.Skipf("symlink not available: %v", err)
	}
	data, err := json.Marshal([]schedservice.ChatGrant{{Job: "ci", SHA256: snap.Digest, CWD: alias}})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(s.home, "scheduler-handoffs.json"), data, 0o600); err != nil {
		t.Fatal(err)
	}
	if s.rt.chatTools(snap, alias, "run") != nil {
		t.Fatal("a mutable symlink must not be a grant root")
	}
}

func TestChatHandoffConcurrentRetries(t *testing.T) {
	s, snap := chatJob(t, false)
	if err := saveChat(s, "sess_busy", s.cwd, "PR"); err != nil {
		t.Fatal(err)
	}
	st, err := s.mgr.LoadHTTPSession(t.Context(), "sess_busy")
	if err != nil || st == nil {
		t.Fatalf("load busy chat: %v", err)
	}
	st.OpenMessageQueue()
	defer st.CloseMessageQueue()
	var log strings.Builder
	tool := s.rt.chatTools(snap, s.cwd, "run")(&log)[1]
	env := &tools.Env{SessionID: "run", CWD: s.cwd}
	const raw = `{"session_id":"sess_busy","task":"Check PR","request_id":"ci"}`
	var wg sync.WaitGroup
	for range 2 {
		wg.Go(func() {
			result, err := tool.Execute(t.Context(), raw, env)
			if err != nil || !strings.Contains(result, `"status":"queued"`) {
				t.Errorf("unexpected receipt %q: %v", result, err)
			}
		})
	}
	wg.Wait()
	if _, err := tool.Execute(t.Context(), strings.Replace(raw, "Check PR", "Other task", 1), env); err == nil {
		t.Fatal("conflicting retry was accepted")
	}
	if q := st.QueuedMessages(); len(q) != 1 || q[0].Mode != session.QueueModeSteer || !q[0].Literal || !strings.Contains(q[0].Text, `job "ci", run run, request "ci"`) || strings.Count(log.String(), "handoff queued session=sess_busy") != 1 {
		t.Fatalf("queue: %+v, log: %q", q, log.String())
	}
}

func TestChatHandoffChecksCallerAndRevocation(t *testing.T) {
	s, snap := chatJob(t, true)
	factory := s.rt.chatTools(snap, s.cwd, "run")
	if factory == nil {
		t.Fatal("no tools for exact grant")
	}
	granted := factory(io.Discard)
	env := &tools.Env{SessionID: "run", CWD: s.cwd}
	search := func(caller *tools.Env) (string, error) {
		return granted[0].Execute(t.Context(), `{"query":"Investigate"}`, caller)
	}
	if _, err := search(env); err == nil {
		t.Fatal("grant bypassed project trust")
	}
	if err := s.approveShownDigest("ci"); err != nil {
		t.Fatal(err)
	}
	for _, caller := range []*tools.Env{nil, {SessionID: "child", CWD: s.cwd}, {SessionID: "run", CWD: s.cwd, SubagentDepth: 1}, {SessionID: "run", CWD: t.TempDir()}} {
		if _, err := search(caller); err == nil {
			t.Fatal("grant crossed a caller boundary")
		}
	}
	if err := saveChat(s, "sess_eligible", s.cwd, "sensitive-only-in-transcript"); err != nil {
		t.Fatal(err)
	}
	if err := saveChat(s, "sess_foreign", t.TempDir(), "test there"); err != nil {
		t.Fatal(err)
	}
	result, err := search(env)
	if err != nil || !strings.Contains(result, "sess_eligible") || strings.Contains(result, "sess_foreign") {
		t.Fatalf("scoped search: %s %v", result, err)
	}
	if private, err := granted[0].Execute(t.Context(), `{"query":"sensitive-only-in-transcript"}`, env); err != nil || strings.Contains(private, "sess_eligible") {
		t.Errorf("search exposed a message-only match: %s %v", private, err)
	}
	var refusal string
	for _, id := range []string{"sess_foreign", "sess_gone"} {
		if _, err := granted[1].Execute(t.Context(), `{"session_id":"`+id+`","task":"test","request_id":"x"}`, env); err == nil || s.mgr.SessionByID(id) != nil {
			t.Fatalf("admitted %s", id)
		} else if refusal != "" && err.Error() != refusal {
			t.Fatalf("tool reveals target existence: %q vs %q", refusal, err)
		} else {
			refusal = err.Error()
		}
	}
	ok, err := storage.NewTrustStore(s.home).Revoke(snap.Ref.Workspace, "ci")
	if !ok || err != nil {
		t.Fatalf("revoke: %v %v", ok, err)
	}
	if _, err := search(env); err == nil {
		t.Fatal("grant survived project untrust")
	}
	if err := s.approveShownDigest("ci"); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(s.home, "scheduler-handoffs.json")); err != nil {
		t.Fatal(err)
	}
	if _, err := granted[1].Execute(t.Context(), `{"new_chat":true,"task":"test","request_id":"x"}`, env); err == nil {
		t.Fatal("created a chat after revocation")
	}
}

func TestChatHandoffNoOpAndToolPolicy(t *testing.T) {
	s, _ := chatJob(t, false)
	if err := s.runByHand("ci", "all checks passed"); err != nil {
		t.Fatal(err)
	}
	p, err := s.runProvider()
	if err != nil || !p.everOffered(handoffTool) {
		t.Fatalf("handoff tool not offered: %v", err)
	}
	rows, err := s.store.ListSnapshotsWith(session.ListOptions{IncludeEmpty: true})
	if err != nil || len(rows) != 0 {
		t.Fatalf("no-op left chats: %+v %v", rows, err)
	}
	if err := s.definition("reader", "read, session_search", "Read only"); err != nil {
		t.Fatal(err)
	}
	if err := s.jobRunningAgent("ci", "reader"); err != nil {
		t.Fatal(err)
	}
	if err := grantChatAccess(s, "ci"); err != nil {
		t.Fatal(err)
	}
	if err := s.runByHand("ci", "nothing to do"); err != nil {
		t.Fatal(err)
	}
	if err := s.offeredAndNot("session_search", handoffTool); err != nil {
		t.Fatal(err)
	}
}

func TestChatHandoffRunLimitAndAttribution(t *testing.T) {
	s, snap := chatJob(t, false)
	if err := saveChat(s, "sess_busy", s.cwd, "PR"); err != nil {
		t.Fatal(err)
	}
	st, err := s.mgr.LoadHTTPSession(t.Context(), "sess_busy")
	if err != nil || st == nil {
		t.Fatalf("load busy chat: %v", err)
	}
	var log strings.Builder
	tool := s.rt.chatTools(snap, s.cwd, "run")(&log)[1]
	submit := func(i int) (string, error) {
		return tool.Execute(t.Context(), fmt.Sprintf(`{"session_id":"sess_busy","task":"Check PR","request_id":"ci-%d"}`, i), &tools.Env{SessionID: "run", CWD: s.cwd})
	}
	var first string
	for i := range 20 {
		st.OpenMessageQueue()
		result, err := submit(i)
		q := st.CloseMessageQueue()
		if err != nil || len(q) != 1 || !strings.Contains(result, fmt.Sprintf(`"request_id":"ci-%d"`, i)) || !strings.Contains(log.String(), fmt.Sprintf(`request="ci-%d"`, i)) {
			t.Fatalf("task %d: %s %v log=%q", i, result, err, log.String())
		}
		if i == 0 {
			first = result
		}
	}
	st.OpenMessageQueue()
	defer st.CloseMessageQueue()
	if _, err := submit(20); err == nil {
		t.Fatal("21st distinct request accepted")
	}
	if got, err := submit(0); err != nil || got != first || len(st.QueuedMessages()) != 0 {
		t.Fatalf("retry after limit: %s %v", got, err)
	}
}
