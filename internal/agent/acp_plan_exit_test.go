package agent

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/EvilFreelancer/coddy-agent/internal/acp"
	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/llm/acptest"
	"github.com/EvilFreelancer/coddy-agent/internal/session"
)

func TestACPAskPlanExit(t *testing.T) {
	cfg, _ := acpLoopConfig(t, acptest.Script{Modes: []string{"agent", "read"}, Turns: []acptest.Turn{{
		ClientRequest: "session/request_permission", ClientRequestParams: json.RawMessage(`{"sessionId":"acp-sess-1","toolCall":{"toolCallId":"plan1","kind":"switch_mode","rawInput":{"plan":"Check the filename"}},"options":[{"optionId":"stay","kind":"reject_once"}]}`), Quiet: true, StopReason: "cancelled", ExitAfterReply: true,
	}}})
	cfg.Providers[0].ACP.Modes.Ask = "read"
	st := storedACPSession(t, "sess_ask")
	st.Mode = session.ModeAsk
	if err := runACPTurn(t, cfg, st, &acpSender{}, "what next?"); err != nil {
		t.Fatal(err)
	}
	if got := acpLastAnswer(st); got != "Check the filename" {
		t.Fatalf("answer = %q", got)
	}
	for _, msg := range st.GetMessages() {
		if msg.PlanDocument != nil {
			t.Fatal("ask wrote a plan")
		}
	}
}

func TestACPSwitchModeRequiresOneTimeChoice(t *testing.T) {
	p := commandPermission("")
	p.Kind = "switch_mode"
	p.Content = "Check the filename"
	cfg, _ := acpLoopConfig(t, acptest.Script{Turns: []acptest.Turn{{Permission: p}}})
	cfg.Tools.PermissionMode = config.PermModeBypass
	cfg.Providers[0].ACP.Permissions = config.ACPPermissionsAllow
	st := storedACPSession(t, "sess_switch")
	sender := &acpSender{answer: &acp.PermissionResult{Outcome: "selected", OptionID: "allow_always"}}
	if err := runACPTurn(t, cfg, st, sender, "continue"); err != nil {
		t.Fatal(err)
	}
	if len(sender.asked) != 1 {
		t.Fatalf("expected explicit mode choice, got %v", sender.asked)
	}
	opts := sender.asked[0].Options
	if len(opts) != 2 || opts[0].Kind != "allow_once" || opts[1].Kind != "reject_once" || acpLastAnswer(st) != "permission: no" {
		t.Fatalf("options = %v, answer = %s", opts, acpLastAnswer(st))
	}
}

func TestACPStopAfterPlanRequest(t *testing.T) {
	p := commandPermission("")
	p.Kind = "switch_mode"
	p.Content = "Do not save"
	cfg, _ := acpLoopConfig(t, acptest.Script{Modes: []string{"agent", "read"}, Turns: []acptest.Turn{{Permission: p, WaitCancel: true}}})
	cfg.Providers[0].ACP.Modes.Plan = "read"
	st := storedACPSession(t, "sess_stop_plan")
	st.Mode = session.ModePlan
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	sender := &acpSender{onText: cancel}
	_, _ = NewAgent(cfg, st, sender, nil).Run(ctx, []acp.ContentBlock{{Type: acp.ContentTypeText, Text: "plan"}})
	if ctx.Err() != context.Canceled || acpLastAnswer(st) != "permission: no" || st.PlanDocumentContentBySlug("plan") != "" {
		t.Fatalf("stop: %v, answer %q", ctx.Err(), acpLastAnswer(st))
	}
}

func TestACPPlanUpdateReplacesTodos(t *testing.T) {
	cfg, _ := acpLoopConfig(t, acptest.Script{Turns: []acptest.Turn{{Updates: []map[string]any{
		{"sessionUpdate": "plan", "entries": []map[string]string{{"content": "Check the filename", "status": "in_progress", "priority": "high"}}},
	}, Text: []string{"checking"}}}})
	st := storedACPSession(t, "sess_todos")
	st.SetPlan([]acp.PlanEntry{{Content: "Old task", Status: "pending", Priority: "low"}})
	if err := runACPTurn(t, cfg, st, &acpSender{}, "what next?"); err != nil {
		t.Fatal(err)
	}
	if got := st.GetPlan(); len(got) != 1 || got[0].Content != "Check the filename" || got[0].Status != "in_progress" || got[0].Priority != "high" {
		t.Fatalf("entries = %v", got)
	}
}

func TestACPPlanRefusalSurvivesUnrelatedPermission(t *testing.T) {
	cfg, log := acpLoopConfig(t, acptest.Script{Modes: []string{"agent", "read"}, Turns: []acptest.Turn{{
		Permission:    &acptest.Permission{Title: "ExitPlanMode", Kind: "switch_mode", Content: "Check the filename", Options: []acptest.Option{{ID: "yes", Kind: "allow_once"}, {ID: "no", Kind: "reject_once"}}},
		ClientRequest: "session/request_permission", ClientRequestParams: json.RawMessage(`{"sessionId":"acp-sess-1","toolCall":{"toolCallId":"other","title":"Read file","kind":"read"},"options":[{"optionId":"allow","kind":"allow_once"},{"optionId":"reject","kind":"reject_once"}]}`),
		Quiet: true, StopReason: "cancelled",
	}}})
	cfg.Providers[0].ACP.Modes.Plan = "read"
	st := storedACPSession(t, "sess_plan_then_permission")
	st.Mode = session.ModePlan
	err := runACPTurn(t, cfg, st, &acpSender{}, "what next?")
	var replies []acptest.Received
	for _, entry := range acptest.ReadLog(t, log) {
		if len(entry.Result) > 0 && len(entry.ID) > 0 && entry.ID[0] == '"' {
			replies = append(replies, entry)
		}
	}
	if len(replies) != 2 || !strings.Contains(string(replies[0].Result), `"optionId":"no"`) || !strings.Contains(string(replies[1].Result), `"optionId":"reject"`) {
		t.Fatalf("permission replies = %+v", replies)
	}
	if err != nil {
		t.Fatalf("refused plan followed by unrelated permission: %v", err)
	}
	if got := acpLastAnswer(st); got != "Check the filename" {
		t.Fatalf("answer = %q", got)
	}
	if got := st.PlanDocumentContentBySlug("plan"); !strings.Contains(got, "Check the filename") {
		t.Fatalf("saved plan = %q", got)
	}
}

func TestACPRefusesIgnoredReadOnlyMode(t *testing.T) {
	cfg, log := acpLoopConfig(t, acptest.Script{Modes: []string{"agent", "read"}, IgnoreSet: true})
	cfg.Providers[0].ACP.Modes.Plan = "read"
	st := storedACPSession(t, "sess_ignored")
	st.Mode = session.ModePlan
	if err := runACPTurn(t, cfg, st, &acpSender{}, "plan"); err == nil || len(acpPrompts(t, log)) != 0 {
		t.Fatalf("agent reported writable mode, got %v, prompts %d", err, len(acpPrompts(t, log)))
	}
}

func TestACPLiveRetitle(t *testing.T) {
	cfg, _ := acpLoopConfig(t, acptest.Script{Turns: []acptest.Turn{{Updates: []map[string]any{
		{"sessionUpdate": "tool_call", "toolCallId": "r1", "title": "Preparing file...", "kind": "edit", "status": "pending"},
		{"sessionUpdate": "tool_call_update", "toolCallId": "r1", "title": "Write notes.txt", "status": "completed"},
	}, Text: []string{"done"}}}})
	st := storedACPSession(t, "sess_title")
	sender := &acpSender{}
	if err := runACPTurn(t, cfg, st, sender, "write"); err != nil {
		t.Fatal(err)
	}
	var title string
	for _, update := range sender.updates {
		if row, ok := update.(acp.ToolCallUpdate); ok && row.ToolCallID == "acp_r1" {
			title = row.Title
		}
	}
	messages := st.GetMessages()
	calls := messages[len(messages)-1].AgentTools
	if title != "Write notes.txt" || len(calls) != 1 || calls[0].Title != title {
		t.Fatalf("live title = %q, stored = %v", title, calls)
	}
}

func TestACPMalformedPlanRequestDoesNotHideCancellation(t *testing.T) {
	cfg, _ := acpLoopConfig(t, acptest.Script{Modes: []string{"agent", "read"}, Turns: []acptest.Turn{{
		ClientRequest: "session/request_permission", ClientRequestParams: json.RawMessage(`{"sessionId":"acp-sess-1","toolCall":{"toolCallId":"plan1","kind":"switch_mode","rawInput":{"plan":"invalid"}},"options":[{"optionId":"x","kind":"allow_once"},{"optionId":"x","kind":"reject_once"}]}`), Quiet: true, StopReason: "cancelled",
	}}})
	cfg.Providers[0].ACP.Modes.Plan = "read"
	st := storedACPSession(t, "sess_invalid_plan")
	st.Mode = session.ModePlan
	if err := runACPTurn(t, cfg, st, &acpSender{}, "what next?"); err == nil || st.PlanDocumentContentBySlug("plan") != "" {
		t.Fatalf("invalid permission became a plan: %v", err)
	}
}
