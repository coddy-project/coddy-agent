package agent

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/EvilFreelancer/coddy-agent/internal/hooks"
	"github.com/EvilFreelancer/coddy-agent/internal/llm"
	"github.com/EvilFreelancer/coddy-agent/internal/session"
	"github.com/EvilFreelancer/coddy-agent/internal/tools"
)

type siblingRuntime interface {
	SubagentPeers(*session.State) (session.PeerInbox, error)
	SendSubagentPeerMessage(*session.State, string, string) error
	SendSubagentPeerFiles(context.Context, *session.State, string, string, []string, func(context.Context, string) error) error
}

func isSiblingTool(name string) bool {
	return name == session.SubagentPeersToolName || name == session.SubagentMessageToolName
}

func (a *Agent) canUseSiblingTools() bool {
	if a.subagent == nil || a.subagent.Kind != "" || a.subagent.Scheduler != nil || len(a.subagent.FallbackModels) != 0 || !a.subagentAllows(session.SubagentPeersToolName) || a.cfg == nil || !a.cfg.Subagents.ResolvedEnabled() {
		return false
	}
	st := sessionStatePtr(a.state)
	if st == nil || st.GetTurnRestriction() != nil {
		return false
	}
	if _, ok := a.subagentRuntime.(siblingRuntime); !ok {
		return false
	}
	return !a.cfg.ModelRunsACPAgent(st.EffectiveModelID(a.cfg))
}

func (a *Agent) applySiblingEnv(env *tools.Env) {
	if !a.canUseSiblingTools() {
		return
	}
	peers := a.subagentRuntime.(siblingRuntime)
	st := sessionStatePtr(a.state)
	env.SubagentPeers = func() (string, error) {
		inbox, err := peers.SubagentPeers(st)
		if err != nil {
			return "", err
		}
		data, err := json.Marshal(inbox)
		return string(data), err
	}
	env.SubagentMessage = func(ctx context.Context, target, text string, files []string) error {
		if len(files) == 0 {
			return peers.SendSubagentPeerMessage(st, target, text)
		}
		return peers.SendSubagentPeerFiles(ctx, st, target, text, files, a.authorizeTransferRead)
	}
}

// authorizeTransferRead checks policy on the same path the transfer reader will
// open. A file transfer cannot satisfy a separate approval or execute a rewritten read.
func (a *Agent) authorizeTransferRead(ctx context.Context, path string) error {
	tool, ok := a.registry.Get("read")
	if !ok || tool.RequiresPermission {
		return fmt.Errorf("attachment requires an available read tool without a separate approval")
	}
	mode := a.state.EffectiveMode()
	if _, refused := a.toolCallRefused(mode, "read"); refused || !a.subagentAllows("read") {
		return fmt.Errorf("file transfer requires the read tool")
	}
	if runner := a.hooksFor(mode); runner != nil {
		for _, src := range runner.Sources {
			if !src.Runnable() {
				continue
			}
			for _, group := range src.Definition.Events[hooks.EventToolExecute] {
				if hooks.MatchTool(group.Matcher, "read") {
					return fmt.Errorf("attachment unavailable with a read execution hook")
				}
			}
		}
	}
	args, err := json.Marshal(map[string]string{"path": path})
	if err != nil {
		return err
	}
	call := llm.ToolCall{ID: a.currentToolCallID, Name: "read", InputJSON: string(args)}
	outcome, _ := a.runPreToolUseHooks(ctx, &call, mode)
	if outcome.blocked || outcome.ask || !sameToolArgs(call.InputJSON, string(args)) {
		return fmt.Errorf("read policy does not allow this attachment without a separate read")
	}
	return ctx.Err()
}
