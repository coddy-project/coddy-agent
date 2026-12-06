//go:build http

package httpserver

// Godog harness for features/subagents_http.feature: a real httptest server over
// a real session.Manager with a stub runner, the process-wide task pool, and
// child sessions created through the manager the way the agent runtime does.
// Subagent tasks are launched with a stand-in handle that stays running until
// the pool stops it, so the scenarios observe the REST surface without an LLM.

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/cucumber/godog"

	"github.com/EvilFreelancer/coddy-agent/internal/acp"
	"github.com/EvilFreelancer/coddy-agent/internal/agent"
	"github.com/EvilFreelancer/coddy-agent/internal/bgtask"
	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/llm"
	"github.com/EvilFreelancer/coddy-agent/internal/session"
)

// bddAgentHandle stands in for a child run: it stays running until the pool
// stops it and, like the real handle, has no OS process behind it.
type bddAgentHandle struct {
	once sync.Once
	done chan struct{}
}

func newBDDAgentHandle() *bddAgentHandle { return &bddAgentHandle{done: make(chan struct{})} }

func (h *bddAgentHandle) Wait() (int, error) {
	<-h.done
	return 0, nil
}

func (h *bddAgentHandle) finish() { h.once.Do(func() { close(h.done) }) }

func (h *bddAgentHandle) Stop(time.Duration) error {
	h.finish()
	return nil
}

func (h *bddAgentHandle) PID() int                    { return 0 }
func (h *bddAgentHandle) ProcessStartedAt() time.Time { return time.Time{} }

// subagentTaskRef locates the pool task representing a child run: tasks of a
// child live under its parent session.
type subagentTaskRef struct {
	parentID string
	taskID   string
}

type subagentsHTTPState struct {
	// userHome restores HOME after a scenario that pointed it at a folder of
	// its own (nil when it did not); extraDirs are removed with the scenario.
	userHome        *string
	userProfile     *string
	extraDirs       []string
	root            string
	sessRoot        string
	home            string
	ts              *httptest.Server
	mgr             *session.Manager
	srv             *Server
	sessionID       string
	messageChild    string
	messageProvider childMessageProvider
	// tasks maps a child session id to the task representing its run.
	tasks map[string]subagentTaskRef
	// children lists every child session the scenario created, for cleanup.
	children []string

	status int
	body   map[string]interface{}
	// taskRow is the row the last kind lookup matched.
	taskRow map[string]interface{}
	// detachedAnswers carries what a detached subagent's permission wait
	// returned, keyed by child session id; detachedStops end the waits a
	// scenario left open.
	detachedAnswers map[string]chan *acp.PermissionResult
	detachedStops   []context.CancelFunc
	// eventFrames carries the frames of the scenario's GET /coddy/events
	// subscription, read by a goroutine so a step can wait with a deadline.
	eventFrames chan string
}

func (s *subagentsHTTPState) reset() error {
	s.close()
	root, err := os.MkdirTemp("", "coddy-bdd-subagents-*")
	if err != nil {
		return err
	}
	s.root = root
	s.sessRoot = filepath.Join(root, "sessions")
	s.home = filepath.Join(root, "home")
	s.sessionID = ""
	s.tasks = map[string]subagentTaskRef{}
	s.children = nil
	s.status = 0
	s.body = nil
	s.taskRow = nil
	s.detachedAnswers = map[string]chan *acp.PermissionResult{}
	s.eventFrames = nil
	return nil
}

func (s *subagentsHTTPState) close() {
	if s.userHome != nil {
		_ = os.Setenv("HOME", *s.userHome)
		s.userHome = nil
	}
	if s.userProfile != nil {
		_ = os.Setenv("USERPROFILE", *s.userProfile)
		s.userProfile = nil
	}
	for _, d := range s.extraDirs {
		_ = os.RemoveAll(d)
	}
	s.extraDirs = nil
	for _, stop := range s.detachedStops {
		stop()
	}
	s.detachedStops = nil
	pool := bgtask.Default()
	for _, id := range s.children {
		pool.StopSession(id)
	}
	if s.sessionID != "" {
		pool.StopSession(s.sessionID)
	}
	if s.ts != nil {
		s.ts.Close()
		s.ts = nil
	}
	if s.srv != nil {
		s.srv.Drain()
		s.srv = nil
	}
	if s.root != "" {
		_ = os.RemoveAll(s.root)
		s.root = ""
	}
}

func (s *subagentsHTTPState) startServerWithSession() error {
	if err := s.reset(); err != nil {
		return err
	}
	for _, dir := range []string{s.home, s.sessRoot} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
	}
	runner := func(context.Context, *session.State, []acp.ContentBlock, acp.UpdateSender) (string, error) {
		return string(acp.StopReasonEndTurn), nil
	}
	cfg := &config.Config{
		Paths:  config.Paths{Home: s.home, CWD: s.root},
		Models: []config.ModelEntry{{Model: "openai/gpt-4o", MaxTokens: 100, Temperature: 0.2}},
		Agent:  config.Agent{Model: "openai/gpt-4o"},
		// No subagents.dirs: the default folders are read beside it, so the
		// catalog reads the server workspace's .agents/agents and
		// .coddy/agents and the user's ~/.agents/agents.
		Subagents: config.Subagents{},
	}
	store := &session.FileStore{Root: s.sessRoot}
	s.mgr = session.NewManager(cfg, noopSender{}, runner, slog.Default(), s.root, store)
	s.srv = New(cfg, s.mgr, slog.Default(), s.root)
	s.ts = httptest.NewServer(s.srv.Handler())

	res, err := s.mgr.HandleSessionNew(context.Background(), acp.SessionNewParams{CWD: s.root})
	if err != nil {
		return err
	}
	s.sessionID = res.SessionID
	return nil
}

func (s *subagentsHTTPState) sessionDir(id string) string {
	st := s.mgr.SessionByID(id)
	if st == nil {
		return ""
	}
	return st.GetPersistedSessionDir()
}

// depthFor is the nesting level a child of parentID gets.
func (s *subagentsHTTPState) depthFor(parentID string) int {
	if st := s.mgr.SessionByID(parentID); st != nil {
		if meta := st.Subagent(); meta != nil {
			return meta.Depth + 1
		}
	}
	return 1
}

// createChild builds a child session through the manager, as the runtime does
// inside the pool's launch callback.
func (s *subagentsHTTPState) createChild(childID, parentID, name, taskID string) (*session.State, error) {
	st, err := s.mgr.CreateSubagentSession(context.Background(), session.SubagentSpec{
		ID:              childID,
		ParentSessionID: parentID,
		Name:            name,
		TaskID:          taskID,
		CWD:             s.root,
		Mode:            "agent",
		Title:           "agent " + name + ": bdd run",
		Depth:           s.depthFor(parentID),
	})
	if err != nil {
		return nil, err
	}
	s.children = append(s.children, childID)
	return st, nil
}

// launchAgentTask registers a KindAgent task under parentID whose child
// session is childID, and creates that child inside the launch callback with
// the task id the pool assigned. The stand-in run keeps writing progress until
// it is stopped, so a write landing after a bundle was removed would show.
func (s *subagentsHTTPState) launchAgentTask(parentID, name, childID string) error {
	pool := bgtask.Default()
	if dir := s.sessionDir(parentID); dir != "" {
		pool.SetSessionDir(parentID, dir)
	}
	handle := newBDDAgentHandle()
	spec := bgtask.Spec{
		SessionID:       parentID,
		Kind:            bgtask.KindAgent,
		Label:           "agent " + name + ": bdd run",
		CWD:             s.root,
		ExpectedSeconds: 30,
		Agent:           &bgtask.AgentInfo{Name: name, SessionID: childID},
	}
	snap, err := pool.Launch(spec, func(taskID string, out io.Writer) (bgtask.Handle, error) {
		_, _ = fmt.Fprintf(out, "subagent %s (task %s, session %s) starting\n", name, taskID, childID)
		if _, err := s.createChild(childID, parentID, name, taskID); err != nil {
			return nil, err
		}
		go func() {
			tick := time.NewTicker(10 * time.Millisecond)
			defer tick.Stop()
			for {
				select {
				case <-handle.done:
					return
				case <-tick.C:
					_, _ = io.WriteString(out, "still working\n")
				}
			}
		}()
		return handle, nil
	})
	if err != nil {
		return err
	}
	s.tasks[childID] = subagentTaskRef{parentID: parentID, taskID: snap.ID}
	return nil
}

// ---- Given steps ----

func (s *subagentsHTTPState) startedSubagentTask(name, childID string) error {
	return s.launchAgentTask(s.sessionID, name, childID)
}

func (s *subagentsHTTPState) persistedChild(childID string) error {
	if _, err := s.createChild(childID, s.sessionID, "explore", "bg_done"); err != nil {
		return err
	}
	s.mgr.RetireSubagentSession(childID)
	return nil
}

func (s *subagentsHTTPState) liveChildSaying(childID, text string) error {
	st, err := s.createChild(childID, s.sessionID, "explore", "bg_live")
	if err != nil {
		return err
	}
	st.AddMessage(llm.Message{Role: llm.RoleUser, Content: "bdd task"})
	st.AddMessage(llm.Message{Role: llm.RoleAssistant, Content: text})
	// The runtime saves the child at the end of its turn; the scenario stands
	// in for that turn, so it saves before anyone retires the child.
	return s.mgr.FileStore().Save(st)
}

func (s *subagentsHTTPState) retireChild(childID string) error {
	s.mgr.RetireSubagentSession(childID)
	return nil
}

func (s *subagentsHTTPState) liveChildWithTask(childID string) error {
	return s.launchAgentTask(s.sessionID, "worker", childID)
}

func (s *subagentsHTTPState) liveChildOfWithTask(childID, parentID string) error {
	return s.launchAgentTask(parentID, "worker", childID)
}

// userHomeDefinition points HOME at a folder of the scenario and writes a
// definition into its ~/.agents/agents, a user-scope default folder.
func (s *subagentsHTTPState) userHomeDefinition(name string) error {
	// Outside the workspace: a home under it would be project scope.
	userHome, err := os.MkdirTemp("", "coddy-bdd-user-home-*")
	if err != nil {
		return err
	}
	s.extraDirs = append(s.extraDirs, userHome)
	old := os.Getenv("HOME")
	s.userHome = &old
	if err := os.Setenv("HOME", userHome); err != nil {
		return err
	}
	oldProfile := os.Getenv("USERPROFILE")
	s.userProfile = &oldProfile
	if err := os.Setenv("USERPROFILE", userHome); err != nil {
		return err
	}
	dir := filepath.Join(userHome, ".agents", "agents")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	body := fmt.Sprintf("---\nname: %s\ndescription: BDD helper %s from the user's home.\n---\nYou are %s.\n", name, name, name)
	return os.WriteFile(filepath.Join(dir, name+".md"), []byte(body), 0o644)
}

// workspaceAgentsDefinition writes a definition into the workspace's shared
// .agents/agents, a project-scope default folder.
func (s *subagentsHTTPState) workspaceAgentsDefinition(name string) error {
	dir := filepath.Join(s.root, ".agents", "agents")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	body := fmt.Sprintf("---\nname: %s\ndescription: BDD helper %s from the project's agents folder.\n---\nYou are %s.\n", name, name, name)
	return os.WriteFile(filepath.Join(dir, name+".md"), []byte(body), 0o644)
}

func (s *subagentsHTTPState) catalogNamesTrustedWithScope(name, scope string) error {
	item, err := s.catalogItem(name)
	if err != nil {
		return err
	}
	if item["scope"] != scope {
		return fmt.Errorf("%q has scope %v, want %q", name, item["scope"], scope)
	}
	return s.catalogNamesTrusted(name)
}

func (s *subagentsHTTPState) workspaceDefinition(name string) error {
	dir := filepath.Join(s.root, ".coddy", "agents")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	body := fmt.Sprintf("---\nname: %s\ndescription: BDD helper %s that reviews what it is given.\n---\nYou are the bdd subagent %s.\n", name, name, name)
	return os.WriteFile(filepath.Join(dir, name+".md"), []byte(body), 0o644)
}

// workspaceBoundedDefinition writes a definition that declares its own
// bounds, so the catalog has something to report to the surface the operator
// approves it from.
func (s *subagentsHTTPState) workspaceBoundedDefinition(name string) error {
	dir := filepath.Join(s.root, ".coddy", "agents")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	body := fmt.Sprintf("---\nname: %s\ndescription: BDD helper %s that reviews what it is given.\n"+
		"tools: read, grep\npermission_mode: ask\ntimeout_seconds: 120\n---\nYou are the bdd subagent %s.\n", name, name, name)
	return os.WriteFile(filepath.Join(dir, name+".md"), []byte(body), 0o644)
}

// detachedPromptWaiting stands in for the agent runtime's relay once the parent
// turn is over: it hands the child's prompt to the server's broker, on the
// run's own context, and keeps the answer for a later step. The step returns
// only once the prompt is published, so the next request sees it.
func (s *subagentsHTTPState) detachedPromptWaiting(childID string) error {
	ref, ok := s.tasks[childID]
	if !ok {
		return fmt.Errorf("no task was started for %q", childID)
	}
	answers := make(chan *acp.PermissionResult, 1)
	s.detachedAnswers[childID] = answers
	srv := s.srv
	req := agent.DetachedPermissionRequest{
		ParentSessionID: ref.parentID,
		ChildSessionID:  childID,
		TaskID:          ref.taskID,
		AgentName:       "worker",
		Params: acp.PermissionRequestParams{
			SessionID: childID,
			ToolCall: acp.PermissionToolCall{
				ToolCallID: "call_bdd_detached",
				Title:      "[subagent worker] Run: run_command",
				Kind:       "execute",
				Status:     "pending",
				Content: []acp.ToolCallResultItem{
					{Type: "content", Content: acp.ContentBlock{Type: acp.ContentTypeText, Text: "npm test"}},
				},
			},
			Options: []acp.PermissionOption{
				{OptionID: "allow", Name: "Allow once", Kind: "allow_once"},
				{OptionID: "reject", Name: "Reject", Kind: "reject_once"},
			},
			EffectivePermissionMode: config.PermModeAsk,
		},
	}
	runCtx, stop := context.WithCancel(context.Background())
	s.detachedStops = append(s.detachedStops, stop)
	go func() {
		res, _ := srv.RequestDetachedPermission(runCtx, req)
		answers <- res
	}()
	deadline := time.Now().Add(5 * time.Second)
	for pendingDetachedPermission(childID) == nil {
		if time.Now().After(deadline) {
			return fmt.Errorf("the prompt of %q was never published", childID)
		}
		time.Sleep(5 * time.Millisecond)
	}
	return nil
}

// ---- HTTP calls ----

func (s *subagentsHTTPState) subscribeToEvents() error {
	ctx, cancel := context.WithCancel(context.Background())
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.ts.URL+"/coddy/events", nil)
	if err != nil {
		cancel()
		return err
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		cancel()
		return err
	}
	if res.StatusCode != http.StatusOK {
		cancel()
		_ = res.Body.Close()
		return fmt.Errorf("events status %d", res.StatusCode)
	}
	frames := make(chan string, 64)
	go func() {
		defer close(frames)
		defer func() { _ = res.Body.Close() }()
		r := bufio.NewReader(res.Body)
		var frame strings.Builder
		for {
			line, err := r.ReadString('\n')
			if err != nil {
				return
			}
			if line != "\n" {
				frame.WriteString(line)
				continue
			}
			select {
			case frames <- frame.String():
			case <-ctx.Done():
				return
			}
			frame.Reset()
		}
	}()
	s.eventFrames = frames
	s.detachedStops = append(s.detachedStops, cancel)
	return s.awaitEvent("the ready event", func(f string) bool { return strings.Contains(f, "event: ready") })
}

func (s *subagentsHTTPState) awaitEvent(what string, match func(string) bool) error {
	if s.eventFrames == nil {
		return fmt.Errorf("no client is subscribed to the server events")
	}
	deadline := time.After(5 * time.Second)
	for {
		select {
		case f, open := <-s.eventFrames:
			if !open {
				return fmt.Errorf("the events stream closed before %s", what)
			}
			if match(f) {
				return nil
			}
		case <-deadline:
			return fmt.Errorf("the events stream never carried %s", what)
		}
	}
}

func (s *subagentsHTTPState) eventsAnnouncePrompt(childID string) error {
	return s.awaitEvent("the prompt of "+childID, func(f string) bool {
		return strings.Contains(f, "event: subagent_permission") &&
			strings.Contains(f, `"phase":"asked"`) &&
			strings.Contains(f, `"childSessionId":"`+childID+`"`) &&
			strings.Contains(f, `"parentSessionId":"`+s.sessionID+`"`) &&
			strings.Contains(f, `"agentName":"worker"`)
	})
}

func (s *subagentsHTTPState) eventsAnnounceSettled(childID string) error {
	return s.awaitEvent("the settled prompt of "+childID, func(f string) bool {
		return strings.Contains(f, "event: subagent_permission") &&
			strings.Contains(f, `"phase":"settled"`) &&
			strings.Contains(f, `"childSessionId":"`+childID+`"`)
	})
}

func (s *subagentsHTTPState) answerDetachedPrompt(optionID, childID string) error {
	body := fmt.Sprintf(`{"toolCallId":"call_bdd_detached","optionId":%q}`, optionID)
	if err := s.do(http.MethodPost, "/coddy/sessions/"+childID+"/permission", body); err != nil {
		return err
	}
	if s.status != http.StatusNoContent {
		return fmt.Errorf("the answer got %d: %v", s.status, s.body)
	}
	return nil
}

func (s *subagentsHTTPState) do(method, path, body string) error {
	var reader io.Reader
	if body != "" {
		reader = strings.NewReader(body)
	}
	req, err := http.NewRequest(method, s.ts.URL+path, reader)
	if err != nil {
		return err
	}
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = res.Body.Close() }()
	s.status = res.StatusCode
	s.body = nil
	var parsed map[string]interface{}
	if err := json.NewDecoder(res.Body).Decode(&parsed); err == nil {
		s.body = parsed
	}
	return nil
}

func (s *subagentsHTTPState) listTasks() error {
	return s.do(http.MethodGet, "/coddy/sessions/"+s.sessionID+"/background-tasks", "")
}

func (s *subagentsHTTPState) listSessions() error {
	return s.do(http.MethodGet, "/coddy/sessions", "")
}

func (s *subagentsHTTPState) getMessages(id string) error {
	return s.do(http.MethodGet, "/coddy/sessions/"+id+"/messages", "")
}

func (s *subagentsHTTPState) getCatalog() error {
	return s.do(http.MethodGet, "/coddy/subagents", "")
}

func (s *subagentsHTTPState) postTrust(name string) error {
	if err := s.do(http.MethodPost, "/coddy/subagents/"+name+"/trust", `{}`); err != nil {
		return err
	}
	if s.status != http.StatusOK {
		return fmt.Errorf("trust answered %d: %v", s.status, s.body)
	}
	return nil
}

func (s *subagentsHTTPState) deleteSession(id string) error {
	if err := s.do(http.MethodDelete, "/coddy/sessions/"+id, ""); err != nil {
		return err
	}
	if s.status != http.StatusOK {
		return fmt.Errorf("delete answered %d: %v", s.status, s.body)
	}
	return nil
}

func (s *subagentsHTTPState) deleteParent() error {
	return s.deleteSession(s.sessionID)
}

// ---- Then steps ----

func (s *subagentsHTTPState) rows(key string) ([]map[string]interface{}, error) {
	if s.body == nil {
		return nil, fmt.Errorf("no response body (status %d)", s.status)
	}
	raw, ok := s.body[key].([]interface{})
	if !ok {
		return nil, fmt.Errorf("response has no %s array: %v", key, s.body)
	}
	out := make([]map[string]interface{}, 0, len(raw))
	for _, item := range raw {
		if row, ok := item.(map[string]interface{}); ok {
			out = append(out, row)
		}
	}
	return out, nil
}

func (s *subagentsHTTPState) listsTaskOfKind(kind string) error {
	rows, err := s.rows("data")
	if err != nil {
		return err
	}
	for _, row := range rows {
		if row["kind"] == kind {
			s.taskRow = row
			return nil
		}
	}
	return fmt.Errorf("no task of kind %q in %v", kind, rows)
}

func (s *subagentsHTTPState) taskRowNames(agent, childID string) error {
	if s.taskRow == nil {
		return fmt.Errorf("no task row matched yet")
	}
	info, ok := s.taskRow["agent"].(map[string]interface{})
	if !ok {
		return fmt.Errorf("task row carries no agent object: %v", s.taskRow)
	}
	if info["name"] != agent || info["session_id"] != childID {
		return fmt.Errorf("agent object is %v, want name %q and session_id %q", info, agent, childID)
	}
	return nil
}

func (s *subagentsHTTPState) taskRowCarriesPendingPermission(childID string) error {
	if s.taskRow == nil {
		return fmt.Errorf("no task row matched yet")
	}
	pending, ok := s.taskRow["pending_permission"].(map[string]interface{})
	if !ok {
		return fmt.Errorf("task row carries no pending permission: %v", s.taskRow)
	}
	// Addressed to the child - the session that is waiting - not the parent the
	// row belongs to.
	if pending["sessionId"] != childID {
		return fmt.Errorf("pending permission is addressed to %v, want %q", pending["sessionId"], childID)
	}
	call, _ := pending["toolCall"].(map[string]interface{})
	if call["toolCallId"] != "call_bdd_detached" {
		return fmt.Errorf("pending permission names tool call %v", call)
	}
	if pending["agent_name"] != "worker" || fmt.Sprint(pending["asked_at"]) == "" {
		return fmt.Errorf("pending permission lacks the agent or the time it asked: %v", pending)
	}
	options, _ := pending["options"].([]interface{})
	if len(options) == 0 {
		return fmt.Errorf("pending permission offers no options: %v", pending)
	}
	return nil
}

func (s *subagentsHTTPState) taskRowCarriesNoPendingPermission() error {
	if s.taskRow == nil {
		return fmt.Errorf("no task row matched yet")
	}
	if pending, ok := s.taskRow["pending_permission"]; ok {
		return fmt.Errorf("the answered prompt is still on the row: %v", pending)
	}
	return nil
}

func (s *subagentsHTTPState) detachedSubagentReceived(childID, optionID string) error {
	answers, ok := s.detachedAnswers[childID]
	if !ok {
		return fmt.Errorf("no subagent in %q was waiting", childID)
	}
	select {
	case res := <-answers:
		if res == nil || res.OptionID != optionID {
			return fmt.Errorf("the subagent received %+v, want %q", res, optionID)
		}
		return nil
	case <-time.After(5 * time.Second):
		return fmt.Errorf("the answer never reached the subagent in %q", childID)
	}
}

func (s *subagentsHTTPState) sessionRow(id string) (map[string]interface{}, error) {
	rows, err := s.rows("sessions")
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		if row["id"] == id {
			return row, nil
		}
	}
	return nil, nil
}

func (s *subagentsHTTPState) sessionsListExcludes(id string) error {
	row, err := s.sessionRow(id)
	if err != nil {
		return err
	}
	if row != nil {
		return fmt.Errorf("sessions list includes %q: %v", id, row)
	}
	return nil
}

func (s *subagentsHTTPState) sessionsListIncludes(id string) error {
	row, err := s.sessionRow(id)
	if err != nil {
		return err
	}
	if row == nil {
		return fmt.Errorf("sessions list does not include %q", id)
	}
	link, ok := row["subagent"].(map[string]interface{})
	if !ok {
		return fmt.Errorf("row %v carries no subagent link", row)
	}
	if link["parentSessionId"] != s.sessionID {
		return fmt.Errorf("subagent link %v does not name the parent %q", link, s.sessionID)
	}
	return nil
}

func (s *subagentsHTTPState) messagesContain(text string) error {
	if s.status != http.StatusOK {
		return fmt.Errorf("messages answered %d: %v", s.status, s.body)
	}
	rows, err := s.rows("messages")
	if err != nil {
		return err
	}
	for _, row := range rows {
		if strings.Contains(fmt.Sprint(row["content"]), text) {
			return nil
		}
	}
	return fmt.Errorf("no message contains %q: %v", text, rows)
}

func (s *subagentsHTTPState) catalogItem(name string) (map[string]interface{}, error) {
	if s.status != http.StatusOK {
		return nil, fmt.Errorf("catalog answered %d: %v", s.status, s.body)
	}
	rows, err := s.rows("items")
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		if row["name"] == name {
			return row, nil
		}
	}
	return nil, fmt.Errorf("catalog does not name %q: %v", name, rows)
}

func (s *subagentsHTTPState) catalogNamesBuiltin(name string) error {
	item, err := s.catalogItem(name)
	if err != nil {
		return err
	}
	if item["builtin"] != true || item["scope"] != "builtin" || item["trusted"] != true {
		return fmt.Errorf("%q is not listed as a trusted built-in: %v", name, item)
	}
	return nil
}

func (s *subagentsHTTPState) catalogNamesNeedingApproval(name, scope string) error {
	item, err := s.catalogItem(name)
	if err != nil {
		return err
	}
	if item["scope"] != scope {
		return fmt.Errorf("%q has scope %v, want %q", name, item["scope"], scope)
	}
	if item["needs_approval"] != true || item["trusted"] != false || item["trust"] != "needs_approval" {
		return fmt.Errorf("%q is not listed as needing approval: %v", name, item)
	}
	if fmt.Sprint(item["digest"]) == "" {
		return fmt.Errorf("%q carries no digest: %v", name, item)
	}
	return nil
}

func (s *subagentsHTTPState) catalogNamesTrusted(name string) error {
	item, err := s.catalogItem(name)
	if err != nil {
		return err
	}
	if item["trusted"] != true || item["needs_approval"] != false || item["trust"] != "trusted" {
		return fmt.Errorf("%q is not listed as trusted: %v", name, item)
	}
	return nil
}

// catalogReportsBounds checks the approval surface gets the bounds it decides
// on - and never the role body, which a client would render before anyone
// approved the file.
func (s *subagentsHTTPState) catalogReportsBounds(name string) error {
	item, err := s.catalogItem(name)
	if err != nil {
		return err
	}
	tools, _ := item["tools"].([]interface{})
	if len(tools) != 2 || tools[0] != "read" || tools[1] != "grep" {
		return fmt.Errorf("%q reports tools %v", name, item["tools"])
	}
	if item["permission_mode"] != "ask" {
		return fmt.Errorf("%q reports permission_mode %v", name, item["permission_mode"])
	}
	if secs, _ := item["timeout_seconds"].(float64); secs != 120 {
		return fmt.Errorf("%q reports timeout_seconds %v", name, item["timeout_seconds"])
	}
	if size, _ := item["role_bytes"].(float64); size == 0 {
		return fmt.Errorf("%q reports no role size: %v", name, item)
	}
	encoded, err := json.Marshal(item)
	if err != nil {
		return err
	}
	if strings.Contains(string(encoded), "You are the bdd subagent") {
		return fmt.Errorf("the role body reached the client: %s", encoded)
	}
	return nil
}

func (s *subagentsHTTPState) taskNoLongerRunning(childID string) error {
	ref, ok := s.tasks[childID]
	if !ok {
		return fmt.Errorf("no task was started for %q", childID)
	}
	snap, err := bgtask.Default().Get(ref.parentID, ref.taskID)
	if err != nil {
		return err
	}
	if !snap.Status.Finished() {
		return fmt.Errorf("task %s of %s is still %s", ref.taskID, childID, snap.Status)
	}
	if snap.Status != bgtask.StatusStopped {
		return fmt.Errorf("task %s of %s ended as %s, want stopped", ref.taskID, childID, snap.Status)
	}
	return nil
}

// bundlesGone checks the bundles right after the delete answered and again
// after a pause, so a write that lands late (a task log, a snapshot) would
// recreate a directory and fail the second check.
func (s *subagentsHTTPState) bundlesGone(ids ...string) error {
	check := func() error {
		for _, id := range ids {
			if s.mgr.SessionByID(id) != nil {
				return fmt.Errorf("session %q is still live in the manager", id)
			}
			if _, err := os.Stat(filepath.Join(s.sessRoot, id)); !os.IsNotExist(err) {
				return fmt.Errorf("bundle %q still exists (stat error %v)", id, err)
			}
		}
		return nil
	}
	if err := check(); err != nil {
		return err
	}
	time.Sleep(150 * time.Millisecond)
	return check()
}

func (s *subagentsHTTPState) bundleGone(id string) error { return s.bundlesGone(id) }

func (s *subagentsHTTPState) twoBundlesGone(a, b string) error { return s.bundlesGone(a, b) }

func initializeSubagentsHTTPScenario(sc *godog.ScenarioContext) {
	s := &subagentsHTTPState{}
	sc.After(func(ctx context.Context, _ *godog.Scenario, _ error) (context.Context, error) {
		s.close()
		return ctx, nil
	})

	sc.Step(`^a running coddy serve server with a messaging subagent$`, s.startMessagingSubagent)
	sc.Step(`^I send "([^"]*)" directly to the child$`, s.sendChildMessage)
	sc.Step(`^a running coddy serve server with a messaging grandchild$`, s.startNestedMessagingSubagent)
	sc.Step(`^the finished nested child does not offer direct messaging$`, s.nestedChildCannotBeResumed)
	sc.Step(`^the child receives "([^"]*)" as steering$`, s.childReceivesSteering)
	sc.Step(`^I send an? (image|file) attachment directly to the child$`, s.sendChildAttachment)
	sc.Step(`^the child receives the attachment in the (steered|resumed) run$`, s.childReceivesAttachment)
	sc.Step(`^only the parent can steer the messaging child in its current run$`, s.parentSteersMessagingChild)
	sc.Step(`^parent steering cannot resume the finished child$`, s.finishedChildCannotBeSteered)
	sc.Step(`^the messaging subagent finishes$`, s.finishMessagingSubagent)
	sc.Step(`^the same child resumes with "([^"]*)"$`, s.childResumesWith)
	sc.Step(`^a running coddy serve server with a session$`, s.startServerWithSession)
	sc.Step(`^that session started a subagent task for "([^"]*)" backed by child session "([^"]*)"$`, s.startedSubagentTask)
	sc.Step(`^a persisted child session "([^"]*)" spawned by that session$`, s.persistedChild)
	sc.Step(`^a live child session "([^"]*)" of that session whose transcript says "([^"]*)"$`, s.liveChildSaying)
	sc.Step(`^the child session "([^"]*)" is retired$`, s.retireChild)
	sc.Step(`^a live child session "([^"]*)" of that session backed by a running subagent task$`, s.liveChildWithTask)
	sc.Step(`^a live child session "([^"]*)" of "([^"]*)" backed by a running subagent task$`, s.liveChildOfWithTask)
	sc.Step(`^the server workspace has a subagent definition "([^"]*)" under \.coddy/agents$`, s.workspaceDefinition)
	sc.Step(`^the server workspace has a subagent definition "([^"]*)" under \.agents/agents$`, s.workspaceAgentsDefinition)
	sc.Step(`^the user's home has a subagent definition "([^"]*)" under \.agents/agents$`, s.userHomeDefinition)
	sc.Step(`^the catalog names "([^"]*)" with scope "([^"]*)" as trusted$`, s.catalogNamesTrustedWithScope)
	sc.Step(`^the server workspace has a bounded subagent definition "([^"]*)" under \.coddy/agents$`, s.workspaceBoundedDefinition)
	sc.Step(`^the subagent in "([^"]*)" waits for permission to run a command after its parent turn ended$`, s.detachedPromptWaiting)
	sc.Step(`^a client is subscribed to the server events$`, s.subscribeToEvents)
	sc.Step(`^the events stream announces the prompt of child session "([^"]*)" for that session$`, s.eventsAnnouncePrompt)
	sc.Step(`^the events stream announces that the prompt of "([^"]*)" is settled$`, s.eventsAnnounceSettled)
	sc.Step(`^I answer "([^"]*)" to that prompt against the child session "([^"]*)"$`, s.answerDetachedPrompt)
	sc.Step(`^that task row carries the pending permission of child session "([^"]*)"$`, s.taskRowCarriesPendingPermission)
	sc.Step(`^that task row carries no pending permission$`, s.taskRowCarriesNoPendingPermission)
	sc.Step(`^the waiting subagent in "([^"]*)" receives "([^"]*)"$`, s.detachedSubagentReceived)

	sc.Step(`^I GET the background tasks of that session$`, s.listTasks)
	sc.Step(`^I GET the sessions list$`, s.listSessions)
	sc.Step(`^I GET the messages of "([^"]*)"$`, s.getMessages)
	sc.Step(`^I GET the subagent catalog for the server workspace$`, s.getCatalog)
	sc.Step(`^I POST trust for the subagent "([^"]*)" in the server workspace$`, s.postTrust)
	sc.Step(`^I DELETE the session "([^"]*)"$`, s.deleteSession)
	sc.Step(`^I DELETE the parent session$`, s.deleteParent)

	sc.Step(`^the response lists a task of kind "([^"]*)"$`, s.listsTaskOfKind)
	sc.Step(`^that task row names the agent "([^"]*)" and the child session "([^"]*)"$`, s.taskRowNames)
	sc.Step(`^the sessions list does not include "([^"]*)"$`, s.sessionsListExcludes)
	sc.Step(`^the sessions list includes "([^"]*)"$`, s.sessionsListIncludes)
	sc.Step(`^the messages contain "([^"]*)"$`, s.messagesContain)
	sc.Step(`^the catalog names the built-in "([^"]*)"$`, s.catalogNamesBuiltin)
	sc.Step(`^the catalog names "([^"]*)" with scope "([^"]*)" needing approval$`, s.catalogNamesNeedingApproval)
	sc.Step(`^the catalog names "([^"]*)" as trusted$`, s.catalogNamesTrusted)
	sc.Step(`^the catalog reports the bounds "([^"]*)" declares$`, s.catalogReportsBounds)
	sc.Step(`^the subagent task of "([^"]*)" is no longer running$`, s.taskNoLongerRunning)
	sc.Step(`^the session bundle "([^"]*)" is gone$`, s.bundleGone)
	sc.Step(`^the session bundles "([^"]*)" and "([^"]*)" are gone$`, s.twoBundlesGone)
}

func TestSubagentsHTTPFeature(t *testing.T) {
	suite := godog.TestSuite{
		Name:                "subagents-http",
		ScenarioInitializer: initializeSubagentsHTTPScenario,
		Options: &godog.Options{
			Format:   "pretty",
			Paths:    []string{"../../features/subagents_http.feature"},
			TestingT: t,
			Strict:   true,
		},
	}
	if suite.Run() != 0 {
		t.Fatal("subagents HTTP feature suite failed")
	}
}
