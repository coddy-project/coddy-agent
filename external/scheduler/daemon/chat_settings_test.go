//go:build scheduler

package daemon

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/external/scheduler/storage"
	schedtools "github.com/EvilFreelancer/coddy-agent/external/scheduler/tools"
	"github.com/EvilFreelancer/coddy-agent/internal/acp"
	"github.com/EvilFreelancer/coddy-agent/internal/llm"
	"github.com/EvilFreelancer/coddy-agent/internal/session"
	"github.com/EvilFreelancer/coddy-agent/internal/tooling"
)

type grantPrompt struct {
	acp.UpdateSender
	allow   bool
	auto    bool
	web     bool
	prompts []acp.PermissionRequestParams
}

func (p *grantPrompt) RequestPermission(_ context.Context, req acp.PermissionRequestParams) (*acp.PermissionResult, error) {
	p.prompts = append(p.prompts, req)
	if p.auto {
		return &acp.PermissionResult{Outcome: "allow", OptionID: "allow"}, nil
	}
	option := "reject"
	if p.allow {
		option = req.Options[0].OptionID
		if p.web {
			return &acp.PermissionResult{Outcome: "allow", OptionID: option}, nil
		}
	}
	return &acp.PermissionResult{Outcome: "selected", OptionID: option}, nil
}

func TestChatHandoffFromCreatorToScheduledModel(t *testing.T) {
	s := &schedulerRunsState{}
	if err := s.reset(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.close)
	if err := s.start(); err != nil {
		t.Fatal(err)
	}
	registered := map[string]*tooling.Tool{}
	schedtools.RegisterTools(func(tool *tooling.Tool) { registered[tool.Definition.Name] = tool }, s.cfg)
	create, patch := registered["coddy_scheduler_job_create"], registered["coddy_scheduler_job_patch"]
	schema, err := json.Marshal(patch.Definition.InputSchema)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(create.Definition.Description, "chat_handoff") || !strings.Contains(string(schema), "this_chat") {
		t.Error("the job creator is not told how to arrange a return to this chat")
	}
	prompt := &grantPrompt{}
	env := &tooling.Env{SessionID: "sess_creator", CWD: s.cwd, Sender: prompt, ToolCallID: "call_1", PermissionMode: "bypass", WakeableSession: true}
	if _, err := create.Execute(t.Context(), `{"job_id":"ci","description":"CI","schedule":"0 1 * * *","body":"Check PR 471"}`, env); err != nil {
		t.Fatal(err)
	}
	snapshot := func() storage.JobSnapshot {
		snap, err := storage.ReadSnapshot(s.jobRef("ci"))
		if err != nil {
			t.Fatal(err)
		}
		return snap
	}
	before := snapshot()
	set := func(mode string) error {
		_, err := patch.Execute(t.Context(), fmt.Sprintf(`{"job_id":"ci","chat_handoff":%q}`, mode), env)
		return err
	}
	inspectRunTools(t, s, "off", false, false)
	if err := set("this_chat"); err == nil || len(prompt.prompts) != 1 {
		t.Errorf("missing explicit refusal under bypass: %v", err)
	}
	if len(prompt.prompts) > 0 {
		got := prompt.prompts[0]
		detail := fmt.Sprint(got.ToolCall.Content)
		if got.ToolCall.ToolCallID == env.ToolCallID || !got.Forced || got.SessionID != env.SessionID || len(got.Options) != 2 || !strings.Contains(detail, env.SessionID) || !strings.Contains(detail, "Check PR 471") || !strings.Contains(detail, fmt.Sprintf("%q", session.CanonicalWorkspacePath(s.cwd))) {
			t.Errorf("insufficient approval context: %+v", got)
		}
	}
	if s.rt.chatTools(before, s.cwd, "run") != nil {
		t.Fatal("a rejected change granted access")
	}
	prompt.auto = true
	if err := set("this_chat"); err == nil {
		t.Fatal("automatic bypass response was treated as explicit approval")
	}
	prompt.auto = false
	prompt.allow = true
	env.WakeableSession = false
	if err := set("existing_and_new"); err == nil {
		t.Error("an unattended job could grant itself access")
	}
	env.WakeableSession = true
	count := len(prompt.prompts)
	env.SubagentDepth = 1
	if err := set("new"); err == nil || len(prompt.prompts) != count {
		t.Fatal("a subagent could request a grant")
	}
	env.SubagentDepth = 0
	for _, bad := range []string{`{"job_id":"ci","chat_handoff":"off","chat_handoff":"new"}`, `{"job_id":"ci","CHAT_HANDOFF":"new"}`, `{"job_id":"ci","scope":null,"chat_handoff":"new"}`} {
		if _, err := patch.Execute(t.Context(), bad, env); err == nil || len(prompt.prompts) != count {
			t.Errorf("ambiguous approval request %s", bad)
		}
		count = len(prompt.prompts)
	}
	if _, err := patch.Execute(t.Context(), `{"job_id":"ci","chat_handoff":"this_chat","body":"different"}`, env); err == nil {
		t.Fatal("mixed job edit and permission granted together")
	}
	prompt.web = true
	env.Lang = "ru"
	if err := set("this_chat"); err != nil {
		t.Errorf("web confirmation: %v", err)
	}
	if !strings.Contains(fmt.Sprint(prompt.prompts[len(prompt.prompts)-1].ToolCall.Content), "Папка запуска") {
		t.Error("approval text did not follow the turn language")
	}
	prompt.web = false
	env.Lang = "en"
	if err := set("this_chat"); err != nil {
		t.Fatal(err)
	}
	inspectRunTools(t, s, "this_chat", false, false)
	if err := saveChat(s, env.SessionID, s.cwd, "PR"); err != nil {
		t.Fatal(err)
	}
	st, err := s.mgr.LoadHTTPSession(t.Context(), env.SessionID)
	if err != nil || st == nil {
		t.Fatalf("load: %v", err)
	}
	st.OpenMessageQueue()
	defer st.CloseMessageQueue()
	invoke := func(raw string) (string, error) {
		factory := s.rt.chatTools(snapshot(), s.cwd, "run")
		if factory == nil {
			t.Fatal("no chat access after confirmation")
		}
		for _, tool := range factory(io.Discard) {
			if tool.Definition.Name == handoffTool {
				return tool.Execute(t.Context(), raw, &tooling.Env{SessionID: "run", CWD: s.cwd})
			}
		}
		t.Fatal("handoff tool missing")
		return "", nil
	}
	if _, err := invoke(`{"task":"PR","request_id":"x","session_id":"sess_other"}`); err == nil {
		t.Fatal("accepted a substitute target")
	}
	if out, err := invoke(`{"task":"PR","request_id":"y"}`); err != nil || !strings.Contains(out, env.SessionID) || len(st.QueuedMessages()) != 1 {
		t.Fatalf("creator did not get exactly one message: %s %v", out, err)
	}
	for _, mode := range []string{"new", "existing", "existing_and_new", "off"} {
		if err := set(mode); err != nil {
			t.Fatalf("%s: %v", mode, err)
		}
		existing := strings.HasPrefix(mode, "existing")
		inspectRunTools(t, s, mode, existing, strings.HasSuffix(mode, "new"))
		if mode == "new" {
			if _, err := invoke(`{"task":"PR","request_id":"z","session_id":"sess_creator"}`); err == nil {
				t.Fatal("new-only job targeted an existing chat")
			}
		}
	}
	if snapshot().Digest != before.Digest {
		t.Fatal("permission edit rewrote the job file")
	}
}

func inspectRunTools(t *testing.T, s *schedulerRunsState, mode string, existing, newChat bool) {
	t.Helper()
	seen := make(chan map[string]llm.ToolDefinition, 1)
	s.chatScript = func(_ *session.State, _ context.Context, _ []llm.Message, defs []llm.ToolDefinition) (*llm.Response, error) {
		byName := map[string]llm.ToolDefinition{}
		for _, d := range defs {
			byName[d.Name] = d
		}
		select {
		case seen <- byName:
		default:
		}
		return &llm.Response{Content: "no work", StopReason: "end_turn"}, nil
	}
	if err := s.runByHand("ci", "no work"); err != nil {
		t.Fatal(err)
	}
	var defs map[string]llm.ToolDefinition
	select {
	case defs = <-seen:
	default:
		t.Fatal("missing scripted call")
	}
	for _, name := range []string{"coddy_scheduler_job_create", "coddy_scheduler_job_patch"} {
		data, err := json.Marshal(defs[name])
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(data), "chat_handoff") {
			t.Errorf("%s advertises interactive-only control to scheduled runs", name)
		}
	}
	_, hasSearch := defs["session_search"]
	def, hasTask := defs[handoffTool]
	schema, err := json.Marshal(def.InputSchema)
	if err != nil {
		t.Fatal(err)
	}
	if hasSearch != existing || hasTask != (mode != "off") || strings.Contains(string(schema), `"session_id"`) != existing || strings.Contains(string(schema), `"new_chat"`) != newChat {
		t.Errorf("mode %s: search %v, handoff %v: %s", mode, hasSearch, hasTask, schema)
	}
	if mode == "this_chat" && !strings.Contains(def.Description, "designated chat") {
		t.Error("the run has no guidance about its bound chat")
	}
}
