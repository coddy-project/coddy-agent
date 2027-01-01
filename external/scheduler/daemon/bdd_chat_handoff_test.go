//go:build scheduler

package daemon

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cucumber/godog"

	"github.com/EvilFreelancer/coddy-agent/external/scheduler/storage"
	"github.com/EvilFreelancer/coddy-agent/internal/bgtask"
	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/llm"
	"github.com/EvilFreelancer/coddy-agent/internal/session"
)

const handoffTool = "coddy_scheduler_chat_handoff"

func grantChatAccess(s *schedulerRunsState, job string) error {
	snap, err := storage.ReadSnapshot(s.jobRef(job))
	if err != nil {
		return err
	}
	data, err := json.Marshal([]map[string]any{{"job": job, "cwd": session.CanonicalWorkspacePath(s.cwd), "workspace": session.CanonicalWorkspacePath(snap.Ref.Workspace), "sha256": snap.Digest, "create": true}})
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(s.home, "scheduler-handoffs.json"), data, 0o600)
}

func saveChat(s *schedulerRunsState, id, cwd, text string) error {
	dir, err := s.store.EnsureLayout(id)
	if err != nil {
		return err
	}
	st := &session.State{ID: id, SessionDir: dir, CWD: cwd, Mode: session.ModeAgent}
	st.SetTitlePinned("Investigate CI for PR 471")
	st.SetPermissionMode(config.PermModeAsk)
	st.AddMessage(llm.Message{Role: llm.RoleUser, Content: text})
	return s.store.Save(st)
}

// The script learns the destination only from the search or creation result.
// A blocked receiver makes the ordering independent of machine speed.
type handoffScenario struct {
	*schedulerRunsState
	target string
	reply  chan struct{}
	create bool
	runIDs []string
}

func (h *handoffScenario) respond(st *session.State, ctx context.Context, msgs []llm.Message, defs []llm.ToolDefinition) (*llm.Response, error) {
	answer := func(text string) (*llm.Response, error) {
		return &llm.Response{Content: text, StopReason: "end_turn"}, nil
	}
	if !st.IsSubagentRun() {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-h.reply:
		}
		for _, m := range msgs {
			if m.Role == llm.RoleUser && strings.Contains(m.Content, "TestWidget") {
				return answer("fixed TestWidget")
			}
		}
		return answer("checked CI")
	}
	var results []string
	for _, m := range msgs {
		if m.Role == llm.RoleTool {
			results = append(results, m.Content)
		}
	}
	stepID := fmt.Sprintf("step_%d", len(results))
	call := func(name, args string) (*llm.Response, error) {
		for _, d := range defs {
			if d.Name == name {
				return &llm.Response{ToolCalls: []llm.ToolCall{{ID: stepID, Name: name, InputJSON: args}}, StopReason: "tool_use"}, nil
			}
		}
		return answer("missing tool: " + name)
	}
	args := `{"new_chat":true,"task":"Check PR 471","request_id":"ci-471"}`
	if !h.create {
		if len(results) == 0 {
			return call("session_search", `{"query":"PR 471"}`)
		}
		var found struct {
			Sessions []struct {
				ID string `json:"id"`
			} `json:"sessions"`
		}
		if json.Unmarshal([]byte(results[0]), &found) != nil || len(found.Sessions) != 1 || strings.Contains(results[0], "TestWidget") {
			return answer("unexpected search result: " + results[0])
		}
		args = fmt.Sprintf(`{"session_id":%q,"task":"Check PR 471","request_id":"ci-471"}`, found.Sessions[0].ID)
		results = results[1:]
	}
	if h.create && len(results) == 1 {
		// A second provider attempt after an intervening status check.
		return call("session_search", `{"active_only":true}`)
	}
	if len(results) == 0 || h.create && len(results) == 2 {
		return call(handoffTool, args)
	}
	if h.create {
		results = []string{results[0], results[2]}
	}
	var id string
	for _, raw := range results {
		var ack struct {
			ID     string `json:"session_id"`
			Status string `json:"status"`
		}
		if json.Unmarshal([]byte(raw), &ack) != nil || ack.Status != "started" || ack.ID == "" || id != "" && id != ack.ID {
			return answer("unexpected acceptance: " + raw)
		}
		id = ack.ID
	}
	return answer("receipt " + id)
}

func (h *handoffScenario) run(create bool) error {
	h.create = create
	h.reply = make(chan struct{})
	h.chatScript = h.respond
	if create {
		return h.runByHand("ci", "")
	}
	return h.tickAndAnswer("2026-09-18T10:00:00Z", "")
}

func (h *handoffScenario) accepted() error {
	if err := h.jobNotRunning("ci"); err != nil {
		return err
	}
	run, err := h.lastRun("ci")
	if err != nil {
		return err
	}
	snap, err := h.store.ReadSnapshot(run.SessionID)
	if err != nil {
		return err
	}
	if len(snap.Messages) == 0 {
		return fmt.Errorf("empty run transcript")
	}
	last := snap.Messages[len(snap.Messages)-1].Content
	id, ok := strings.CutPrefix(last, "receipt ")
	if !ok || (h.target != "" && h.target != id) {
		return fmt.Errorf("want acceptance for %q, got %q", h.target, last)
	}
	h.target = id
	if !h.mgr.SessionTurnActiveInProcess(id) {
		return fmt.Errorf("no independent turn for %s", id)
	}
	log, _, ok := bgtask.PersistedOutput(h.store.SessionPath(run.JobSessionID), run.TaskID)
	if !ok || strings.Count(log, "handoff started session="+id+` request="ci-471" (accepted, not completed)`) != 1 {
		return fmt.Errorf("expected one receipt in task %s log: %s", run.TaskID, log)
	}
	h.runIDs = append(h.runIDs, run.SessionID)
	return nil
}

func (h *handoffScenario) checkHistory(want string) error {
	close(h.reply)
	if err := waitFor("chat to answer", func() bool { return !h.mgr.SessionTurnActiveInProcess(h.target) }); err != nil {
		return err
	}
	rows, err := h.store.ListSnapshotsWith(session.ListOptions{CWD: h.cwd})
	if err != nil {
		return err
	}
	if len(rows) != 1 || rows[0].SessionID != h.target {
		return fmt.Errorf("unexpected History: %+v", rows)
	}
	snap, err := h.store.ReadSnapshot(h.target)
	if err != nil {
		return err
	}
	if snap.Meta.SessionPermissionMode == config.PermModeBypass || snap.Meta.IsSubagentRun() {
		return fmt.Errorf("inherited run settings")
	}
	count := 0
	for _, msg := range snap.Messages {
		if msg.Role == llm.RoleUser && strings.Contains(msg.Content, "Check PR 471") {
			if count >= len(h.runIDs) || !strings.Contains(msg.Content, `job "ci", run `+h.runIDs[count]) {
				return fmt.Errorf("missing or incorrect job/run attribution: %q", msg.Content)
			}
			count++
		}
	}
	if count != len(h.runIDs) || len(snap.Messages) == 0 || snap.Messages[len(snap.Messages)-1].Content != want {
		return fmt.Errorf("want %d deliveries and %q, got %+v", len(h.runIDs), want, snap.Messages)
	}
	return nil
}

func TestSchedulerChatHandoffFeature(t *testing.T) {
	suite := godog.TestSuite{Name: "scheduler_chat_handoff", ScenarioInitializer: func(sc *godog.ScenarioContext) {
		h := &handoffScenario{schedulerRunsState: initializeSchedulerRunsSteps(sc)}
		sc.Step(`^the operator authorized chat handoffs for this job and folder$`, func() error { return grantChatAccess(h.schedulerRunsState, "ci") })
		sc.Step(`^an unloaded chat about PR 471 remembers the failing test$`, func() error {
			h.target = session.NewSessionID()
			return saveChat(h.schedulerRunsState, h.target, h.cwd, "PR 471 fails in TestWidget")
		})
		sc.Step(`^the scheduled check searches History and hands off PR 471$`, func() error { return h.run(false) })
		sc.Step(`^a manual check starts a new chat for PR 471 and retries the same request$`, func() error { return h.run(true) })
		sc.Step(`^the run records acceptance before the chat answers$`, h.accepted)
		sc.Step(`^the answer in History uses the failing test from the earlier conversation$`, func() error { return h.checkHistory("fixed TestWidget") })
		sc.Step(`^(?:the new conversation appears once in History|the follow-up appears once in the same conversation)$`, func() error { return h.checkHistory("checked CI") })
	}, Options: &godog.Options{Format: "pretty", Paths: []string{"../../../features/scheduler_chat_handoff.feature"}, TestingT: t, Strict: true}}
	if suite.Run() != 0 {
		t.Fatal("scheduler chat handoff feature failed")
	}
}
