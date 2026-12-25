package agent

import (
	"context"
	"errors"

	"github.com/EvilFreelancer/coddy-agent/internal/acp"
	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/llm"
	"github.com/EvilFreelancer/coddy-agent/internal/permission"
	"github.com/EvilFreelancer/coddy-agent/internal/tools"
	toolcanvas "github.com/EvilFreelancer/coddy-agent/internal/tools/canvas"
)

func canvasEditPermission(ctx context.Context, tc llm.ToolCall, env *tools.Env, hookRes preToolUseOutcome, askAlways, resume bool, grants []string) toolPermissionDecision {
	if resume {
		// A reloaded approval has the arguments but not the exact board
		// snapshot that was shown. Never approve a different snapshot.
		return toolPermissionDecision{canvasError: errors.New("the canvas edit approval expired; reload the board and retry the call")}
	}
	p, err := toolcanvas.PrepareEdit(ctx, tc.InputJSON, env)
	if err != nil {
		return toolPermissionDecision{canvasError: err}
	}
	d := toolPermissionDecision{canvasEdit: p}
	key := p.GrantKey()
	granted := !askAlways && key != "" && permission.AllWriteKeysGranted(grants, []string{key})
	if !askAlways && !hookRes.ask {
		d.canvasGrant = key
	}
	switch env.PermissionMode {
	case config.PermModeBypass:
	case config.PermModeAcceptEdits:
		d.required = (!p.Current && !granted) || p.Scope.Removes
	default:
		d.required = (!p.Current && !granted) || p.Scope.Changes || p.Scope.Removes
	}
	d.required = d.required || hookRes.ask
	p.Scope.RequireCurrent = env.PermissionMode != config.PermModeBypass && !d.required && !granted
	// Some senders use the mode to auto-answer an ordinary prompt; this
	// approval is required even in accept_edits (or when forced by a hook).
	d.forced = hookRes.ask || (d.required && env.PermissionMode != config.PermModeAsk)
	return d
}

// A permission hook can still stop a canvas edit or require a prompt. An
// allow verdict must not strip the prepared snapshot or waive this gate.
func (a *Agent) interceptCanvasEditPermission(ctx context.Context, mode, perm string, tc llm.ToolCall, d toolPermissionDecision, skip bool) toolPermissionDecision {
	if d.canvasEdit == nil || skip {
		return d
	}
	hook := toolPermissionDecision{required: d.required}
	if a.interceptPermission(ctx, mode, perm, tc, &hook, false, nil) {
		d.blocked = hook.blocked
		if hook.forced {
			d.required, d.forced, d.canvasGrant = true, true, ""
			d.canvasEdit.Scope.RequireCurrent = false
		}
	}
	return d
}

func toolPermissionOptions(tc llm.ToolCall, d toolPermissionDecision, oc permission.OptionContext) []acp.PermissionOption {
	if d.canvasEdit == nil {
		return permission.OptionsFor(tc.Name, tc.InputJSON, oc)
	}
	options := []acp.PermissionOption{{OptionID: permission.OptionAllow, Name: "Allow", Kind: "allow_once"}}
	if d.canvasGrant != "" {
		options = append(options, acp.PermissionOption{OptionID: permission.OptionAllowAlways, Name: "Allow additions to this board for the session", Kind: "allow_always"})
	}
	return append(options, acp.PermissionOption{OptionID: permission.OptionReject, Name: "Reject", Kind: "reject_once"})
}
