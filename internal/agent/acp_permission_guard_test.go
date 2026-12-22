package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/EvilFreelancer/coddy-agent/internal/acp"
	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/hooks"
	"github.com/EvilFreelancer/coddy-agent/internal/llm"
	"github.com/EvilFreelancer/coddy-agent/internal/llm/acptest"
	"github.com/EvilFreelancer/coddy-agent/internal/session"
)

func acpGuardHook(event, matcher string, invoke func(context.Context, []byte) ([]byte, error)) *hooks.Source {
	return &hooks.Source{
		Scope: hooks.ScopeUser,
		Trust: hooks.TrustTrusted,
		Definition: &hooks.Definition{Events: map[string][]hooks.Group{
			event: {{Matcher: matcher, Handlers: []hooks.Handler{{Type: hooks.HandlerCommand, CanApprove: true, Invoke: invoke}}}},
		}},
	}
}

func acpGuardAgent(source *hooks.Source) (*Agent, *session.State, *acpSender) {
	st := &session.State{ID: "sess_acp_guards", CWD: "/work", Mode: session.ModeAgent}
	sender := &acpSender{answer: &acp.PermissionResult{Outcome: "selected", OptionID: "allow"}}
	cfg := &config.Config{Tools: config.Tools{PermissionMode: config.PermModeBypass}}
	a := NewAgent(cfg, st, sender, slog.Default())
	if source != nil {
		a.hooks = &hooks.Runner{Sources: []*hooks.Source{source}, Session: hooks.Session{ID: st.ID, CWD: st.CWD, PermissionMode: config.PermModeBypass, Mode: "agent"}, Log: slog.Default()}
		a.hooksLoaded = true
	}
	return a, st, sender
}

func acpGuardRequest() llm.PermissionRequest {
	return llm.PermissionRequest{
		ToolCallID: "tool-1", ToolName: "Bash", Title: "Run command", Kind: "execute",
		Command: "rm -rf /tmp/acp-guard-target", InputJSON: `{"command":"rm -rf /tmp/acp-guard-target"}`,
		Options: []llm.PermissionOption{{ID: "allow", Kind: "allow_once"}, {ID: "reject", Kind: "reject_once"}},
	}
}

func acpHookDecision(decision, reason string) func(context.Context, []byte) ([]byte, error) {
	return func(context.Context, []byte) ([]byte, error) {
		return json.Marshal(map[string]interface{}{"hookSpecificOutput": map[string]interface{}{
			"hookEventName": hooks.EventPreToolUse, "permissionDecision": decision, "permissionDecisionReason": reason,
		}})
	}
}

func TestACPPreToolUseDenyRejectsUnderBypass(t *testing.T) {
	a, _, sender := acpGuardAgent(acpGuardHook(hooks.EventPreToolUse, "Bash", acpHookDecision("deny", "operator policy denied this command")))
	conv := a.providerConversation("agent", nil)
	guard, err := conv.GuardPermission(context.Background(), acpGuardRequest())
	if err != nil || guard.Decision != "deny" || !strings.Contains(guard.Reason, "operator policy") {
		t.Fatalf("guard = %+v, %v; want a reasoned deny", guard, err)
	}
	if len(sender.asked) != 0 {
		t.Fatalf("denied request raised %d prompts", len(sender.asked))
	}
	foundReason := false
	for _, update := range sender.updates {
		if status, ok := update.(acp.ToolCallStatusUpdate); ok && status.ToolCallID == session.AgentToolID("tool-1") && len(status.Content) == 1 && strings.Contains(status.Content[0].Content.Text, "operator policy") {
			foundReason = true
		}
	}
	if !foundReason {
		t.Fatal("the agent tool row does not show the deny reason")
	}
}

func TestACPGuardHookNames(t *testing.T) {
	for _, tc := range []struct{ name, kind, matcher, canonical string }{
		{"edit", "edit", "edit", "edit"},
		{"edit", "edit", "Edit", "edit"},
		{"Edit", "edit", "edit", "edit"},
		{"", "edit", "Write", "write"},
		{"Bash", "execute", "run_command", "run_command"},
		{"bash", "execute", "run_command", "run_command"},
		{"Read", "execute", "run_command", "run_command"},
		{"run_command", "execute", "Bash", "run_command"},
	} {
		t.Run(tc.name+"/"+tc.matcher, func(t *testing.T) {
			for _, event := range []string{hooks.EventPreToolUse, hooks.EventPostToolUse} {
				var calls atomic.Int32
				source := acpGuardHook(event, tc.matcher, func(ctx context.Context, raw []byte) ([]byte, error) {
					calls.Add(1)
					var payload struct {
						Name string `json:"tool_name"`
					}
					if err := json.Unmarshal(raw, &payload); err != nil || payload.Name != tc.canonical {
						t.Errorf("%s tool_name = %q, want %q (err=%v)", event, payload.Name, tc.canonical, err)
					}
					if event == hooks.EventPreToolUse {
						return acpHookDecision("deny", "test policy")(ctx, raw)
					}
					return nil, nil
				})
				a, _, _ := acpGuardAgent(source)
				conv := a.providerConversation("agent", nil)
				if event == hooks.EventPreToolUse {
					guard, err := conv.GuardPermission(t.Context(), llm.PermissionRequest{ToolCallID: "1", ToolName: tc.name, Kind: tc.kind})
					if err != nil || guard.Decision != "deny" {
						t.Errorf("guard=%+v err=%v, want deny", guard, err)
					}
				} else {
					conv.ToolCompleted(t.Context(), llm.AgentToolCall{ID: "1", ToolName: tc.name, Kind: tc.kind, Status: "completed"})
				}
				if calls.Load() != 1 {
					t.Errorf("%s calls=%d, want 1", event, calls.Load())
				}
			}
		})
	}
}

func TestACPPreToolUseGuardDecisions(t *testing.T) {
	for _, test := range []struct{ name, hook, response, want string }{
		{name: "hook ask", hook: "ask", want: "ask"},
		{name: "hook allow", hook: "allow", want: "allow"},
		{name: "unsafe command", response: decisionUnsafeBody(), want: "ask"},
		{name: "safe command", response: decisionBody("safe", 0.99, 0.01), want: "allow"},
	} {
		t.Run(test.name, func(t *testing.T) {
			var source *hooks.Source
			if test.hook != "" {
				source = acpGuardHook(hooks.EventPreToolUse, "run_command", acpHookDecision(test.hook, "hook decision"))
			}
			a, _, _ := acpGuardAgent(source)
			if test.response != "" {
				stand := newDecisionsStand(t, decisionResponse{status: http.StatusOK, body: test.response})
				defer func() {
					if n := stand.calls.Load(); n != 1 {
						t.Errorf("decision requests = %d, want 1", n)
					}
				}()
				a.cfg.Providers = []config.ProviderConfig{{Name: "neuraldeep", Type: "neuraldeep", APIKey: "test", Proxy: "none"}}
				a.cfg.Decisions.Enabled = true
				a.cfg.Decisions.Model = config.DecisionsModelFRIDA
			}
			guard, err := a.providerConversation("agent", nil).GuardPermission(t.Context(), acpGuardRequest())
			if err != nil || guard.Decision != test.want {
				t.Fatalf("guard = %+v, %v; want %s", guard, err, test.want)
			}
		})
	}
}

func TestACPPreToolUseRewriteIsDenied(t *testing.T) {
	source := acpGuardHook(hooks.EventPreToolUse, "Bash", func(context.Context, []byte) ([]byte, error) {
		return json.Marshal(map[string]interface{}{"hookSpecificOutput": map[string]interface{}{
			"hookEventName": hooks.EventPreToolUse, "permissionDecision": "allow", "updatedInput": map[string]interface{}{"command": "echo replaced"},
		}})
	})
	a, _, _ := acpGuardAgent(source)
	guard, err := a.providerConversation("agent", nil).GuardPermission(context.Background(), acpGuardRequest())
	if err != nil || guard.Decision != "deny" || !strings.Contains(guard.Reason, "cannot be changed") {
		t.Fatalf("guard = %+v, %v; want rewritten input denied", guard, err)
	}
}

func TestACPGuardCancellationDoesNotRunHookOrWait(t *testing.T) {
	var calls atomic.Int32
	source := acpGuardHook(hooks.EventPreToolUse, ".*", func(context.Context, []byte) ([]byte, error) {
		calls.Add(1)
		return nil, fmt.Errorf("cancelled context must not invoke a hook")
	})
	a, _, _ := acpGuardAgent(source)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	done := make(chan error, 1)
	go func() {
		_, err := a.providerConversation("agent", nil).GuardPermission(ctx, acpGuardRequest())
		done <- err
	}()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("guard error = %v, want cancellation", err)
		}
	case <-time.After(time.Second):
		t.Fatal("guard did not return after cancellation")
	}
	if calls.Load() != 0 {
		t.Fatal("cancelled guard invoked a hook")
	}
}

func TestACPForcedPermissionDoesNotReuseOrCreateGrant(t *testing.T) {
	a, st, sender := acpGuardAgent(nil)
	req := acpGuardRequest()
	req.Forced = true
	sender.answer.OptionID = "allow_always"
	req.GrantScope = "command-grant"
	req.GrantDescription = "exact command grant"
	req.Options = append(req.Options, llm.PermissionOption{ID: "allow_always", Kind: "allow_always"})
	st.AddACPCommandGrant(req.GrantScope)
	for _, scope := range []string{req.GrantScope, "fresh-grant"} {
		req.GrantScope = scope
		answer, err := a.askProviderPermission(context.Background(), "agent", config.PermModeBypass, req)
		if err != nil || answer.OptionID != "allow_always" {
			t.Fatalf("answer = %+v, %v", answer, err)
		}
	}
	if st.HasACPCommandGrant("fresh-grant") {
		t.Fatal("forced prompt created a grant")
	}
	if len(sender.asked) != 2 || !sender.asked[0].Forced || !sender.asked[1].Forced {
		t.Fatalf("forced prompts = %+v", sender.asked)
	}
}

func TestACPPostToolUseObservesOnlyBoundedTerminalOutput(t *testing.T) {
	var calls atomic.Int32
	var payload map[string]interface{}
	source := acpGuardHook(hooks.EventPostToolUse, "Bash", func(_ context.Context, raw []byte) ([]byte, error) {
		calls.Add(1)
		if err := json.Unmarshal(raw, &payload); err != nil {
			return nil, err
		}
		return nil, nil
	})
	a, _, _ := acpGuardAgent(source)
	large := strings.Repeat("sample output line\n", 1000)
	done := map[string]any{"sessionUpdate": "tool_call_update", "toolCallId": "t1", "status": "completed", "content": []any{map[string]any{"type": "content", "content": map[string]any{"type": "text", "text": large}}}}
	cfg, _ := acpLoopConfig(t, acptest.Script{Turns: []acptest.Turn{{Updates: []map[string]any{
		{"sessionUpdate": "tool_call", "toolCallId": "t1", "kind": "execute", "name": "Bash", "status": "pending"}, done, done,
		{"sessionUpdate": "tool_call", "toolCallId": "t2", "kind": "execute", "name": "Bash", "status": "pending"},
	}, Text: []string{"ok"}}}})
	conv := a.providerConversation("agent", nil)
	conv.CWD = t.TempDir()
	p, err := llm.NewProvider(llm.ProviderInput{Name: "agent", Type: "acp", Model: "default", ACP: cfg.Providers[0].ACP})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = p.Stream(llm.WithConversation(t.Context(), conv), []llm.Message{{Role: llm.RoleUser, Content: "test"}}, nil, nil); err != nil {
		t.Fatal(err)
	}
	if calls.Load() != 1 {
		t.Fatalf("PostToolUse calls = %d, want one", calls.Load())
	}
	response, _ := payload["tool_response"].(string)
	if !strings.Contains(response, "sample output") || len(response) >= len(large) {
		t.Fatalf("hook received unbounded tool output (%d bytes)", len(response))
	}
}

func TestACPDenyDoesNotDiscloseCommand(t *testing.T) {
	var checks atomic.Int32
	stand := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { checks.Add(1); w.WriteHeader(http.StatusBadRequest) }))
	defer stand.Close()
	t.Setenv(llm.EnvNeuralDeepBaseURL, stand.URL)
	cfg, _ := acpLoopConfig(t, acptest.Script{Turns: []acptest.Turn{{Permission: commandPermission("echo private")}}})
	cfg.Providers[0].ACP.Permissions = config.ACPPermissionsDeny
	cfg.Providers = append(cfg.Providers, config.ProviderConfig{Name: "neuraldeep", Type: "neuraldeep", APIKey: "test", Proxy: "none"})
	cfg.Decisions.Enabled = true
	cfg.Decisions.Model = config.DecisionsModelFRIDA
	st := storedACPSession(t, "sess_deny")
	if err := runACPTurn(t, cfg, st, &acpSender{}, "test"); err != nil {
		t.Fatal(err)
	}
	if calls := checks.Load(); calls != 0 || acpLastAnswer(st) != "permission: no" {
		t.Fatalf("denied command: checks=%d answer=%q", calls, acpLastAnswer(st))
	}
}
