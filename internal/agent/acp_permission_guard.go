package agent

import (
	"context"
	"strings"

	"github.com/EvilFreelancer/coddy-agent/internal/acp"
	"github.com/EvilFreelancer/coddy-agent/internal/hooks"
	"github.com/EvilFreelancer/coddy-agent/internal/llm"
	"github.com/EvilFreelancer/coddy-agent/internal/session"
)

// providerToolEvent preserves the agent's fields and adds the argument
// names used by local hooks. Never dispatch the reported tool locally.
func providerToolEvent(event, id, name, kind, raw string) hooks.Event {
	if kind == "execute" {
		// An agent-supplied display name must not bypass a command guard.
		name = "run_command"
	} else if name == "" {
		name = kind
		// ACP's broad edit kind includes writes. An explicit edit name
		// instead identifies the narrower tool that edit hooks match.
		if kind == "edit" {
			name = "write"
		}
	}
	switch name {
	case "Bash", "PowerShell", "Shell", "execute":
		name = "run_command"
	case "Write":
		name = "write"
	case "Edit":
		name = "edit"
	case "Read", "Glob", "Grep", "WebFetch", "WebSearch":
		name = strings.ToLower(name)
	case "Task", "Agent":
		name = "spawn_agent"
	case "ExitPlanMode":
		name = "plan_exit"
	}
	if raw == "" || raw == "null" {
		raw = "{}"
	}
	input := hooks.ToolInput(raw)
	for _, pair := range [][2]string{{"file_path", "path"}, {"filePath", "path"}, {"cmd", "command"}} {
		if v, ok := input[pair[0]]; ok && input[pair[1]] == nil {
			input[pair[1]] = v
		}
	}
	return hooks.ToolEvent(event, name, input, session.AgentToolID(id))
}

// Permission requests can run concurrently. Run the existing hook runner
// without rewriting arguments or mutating the loop's stop state.
func (a *Agent) guardProviderPermission(ctx context.Context, req llm.PermissionRequest, mode string) (llm.PermissionGuard, error) {
	if ctx.Err() != nil {
		return llm.PermissionGuard{}, ctx.Err()
	}
	var guard llm.PermissionGuard
	if r := a.hooksFor(mode); r != nil && r.HasHandlers(hooks.EventPreToolUse) {
		ev := providerToolEvent(hooks.EventPreToolUse, req.ToolCallID, req.ToolName, req.Kind, req.InputJSON)
		out := r.Run(ctx, ev)
		a.reportHookOutcome(ev.Name, out)
		guard.Decision, guard.Reason = out.Decision, out.Reason
		switch {
		case out.Stop:
			guard.Decision, guard.Reason = hooks.DecisionDeny, stopReasonOr(out.StopReason)
		case out.Blocked():
			guard.Decision = hooks.DecisionDeny
		case out.UpdatedInput != nil:
			guard.Decision, guard.Reason = hooks.DecisionDeny, "The agent's tool input cannot be changed by a hook."
		}
		if guard.Decision == hooks.DecisionDeny && guard.Reason != "" && a.server != nil {
			_ = a.server.SendSessionUpdate(a.state.GetID(), acp.ToolCallStatusUpdate{SessionUpdate: acp.UpdateTypeToolCallUpdate, ToolCallID: session.AgentToolID(req.ToolCallID), Status: "failed", Content: agentToolContent(guard.Reason)})
		}
		if guard.Decision == hooks.DecisionDeny || guard.Decision == hooks.DecisionAsk {
			return guard, nil
		}
	}
	if req.Kind != "execute" || !a.cfg.Decisions.Enabled || mode == "plan" || mode == "ask" {
		return guard, nil
	}
	// Only an unambiguous single command can be cleared automatically.
	// Extra execution options and duplicate keys require a person.
	if req.Command == "" {
		return llm.PermissionGuard{Decision: hooks.DecisionAsk}, nil
	}
	verdict := a.classifyCommand(ctx, llm.DecisionSubject{Command: req.Command})
	if verdict.safe {
		return llm.PermissionGuard{Decision: hooks.DecisionAllow}, nil
	}
	return llm.PermissionGuard{Decision: hooks.DecisionAsk, Reason: verdict.reason}, nil
}

func (a *Agent) observeProviderToolCall(ctx context.Context, call llm.AgentToolCall, mode string) {
	r := a.hooksFor(mode)
	if r == nil || !r.HasHandlers(hooks.EventPostToolUse) || ctx.Err() != nil {
		return
	}
	ev := providerToolEvent(hooks.EventPostToolUse, call.ID, call.ToolName, call.Kind, call.Input)
	ev.Fields["tool_response"] = session.StoredAgentTool(call).Output
	a.reportHookOutcome(ev.Name, r.Run(ctx, ev))
}
