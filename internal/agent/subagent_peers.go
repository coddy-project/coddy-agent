package agent

import (
	"encoding/json"

	"github.com/EvilFreelancer/coddy-agent/internal/session"
	"github.com/EvilFreelancer/coddy-agent/internal/tools"
)

type siblingRuntime interface {
	SubagentPeers(*session.State) (session.PeerInbox, error)
	SendSubagentPeerMessage(*session.State, string, string) error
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
	env.SubagentMessage = func(target, text string) error { return peers.SendSubagentPeerMessage(st, target, text) }
}
