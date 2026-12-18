package session

import (
	"crypto/sha256"
	"encoding/json"
	"slices"
	"strings"

	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/llm"
)

// TurnSend is the shape of the last request a session put on the wire: the
// model it went to, the system message that opened it, the tool definitions
// beside it and the input its provider was built from. A provider caches a
// request by its prefix, so a later call over the same conversation reads the
// history back instead of paying for it only when all four are the turn's own.
//
// It carries no history: the messages are read from the transcript when such a
// call is built, which is what keeps this record small and always current. The
// compaction summarizer is its one reader today
// (internal/agent/compact_cached.go). The record belongs to the live session,
// is replaced at every request and is never persisted.
type TurnSend struct {
	// Model is the models[].model the transport was built for, which is what
	// tells a summarizer that is the session's own model from one that is not.
	Model string
	// System is the first message of that request, byte for byte.
	System llm.Message
	// Tools are the definitions the request carried.
	Tools []llm.ToolDefinition
	// PeerPolicy is the policy snapshot of a native delegated turn.
	PeerPolicy *config.Config
	// PeerTools is the execution offer before provider schema caps.
	PeerTools []string
	// Input is what the provider was built from, the reasoning level and the
	// output bound included: a side call built from anything else differs from
	// the turn in something a provider keys its cache on. For a fallback chain
	// this is the primary input; a different accepted route cannot reuse it.
	Input llm.ProviderInput
	// Auxiliary binds a repeated request to the config that built the transport
	// and the local policy at its send boundary.
	Auxiliary AuxiliaryProvenance
	// AppendOnlyRuntime means the plain transcript is not enough to reproduce
	// the attempted provider prefix for an auxiliary call.
	AppendOnlyRuntime bool
	// ResponsesProjection proves the scope and prefix of the accepted request.
	ResponsesProjection llm.ResponsesProjection
	// EvictionWindow is the accepted transport's age budget (zero for
	// unconfigured or fallback-capable transports).
	EvictionWindow int
	// EvictedResults prevents a later measurement from restoring collapsed rows.
	EvictedResults bool
	// A summary can end before the latest request. Keep one earlier
	// measurement for that shorter prefix, never the messages themselves.
	PreviousInputTokens, PreviousEstimateTokens int
}

// ClearTurnSend removes an attempt vetoed before dispatch when no earlier send exists.
func (s *State) ClearTurnSend() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.turnSend = nil
}

// AuxiliaryProvenance is process-local and never serialized. A digest over the
// proved prefix cannot tell whether its route or local policy still applies.
type AuxiliaryProvenance struct {
	cfg     *config.Config
	policy  [sha256.Size]byte
	liveCfg func() *config.Config
}

// CaptureAuxiliaryProvenance reads policy already loaded in the session. It
// does not resolve provider credentials, render prompts, or run hooks.
func (s *State) CaptureAuxiliaryProvenance(cfg *config.Config, guarded bool) AuxiliaryProvenance {
	p := AuxiliaryProvenance{cfg: cfg}
	if guarded && s != nil {
		p.policy = s.auxiliaryPolicy()
	}
	return p
}

// WithLiveConfig lets an auxiliary consumer using a fresh Agent verify the
// manager's authority, even when that Agent only has its admission snapshot.
func (p AuxiliaryProvenance) WithLiveConfig(current func() *config.Config) AuxiliaryProvenance {
	p.liveCfg = current
	return p
}

// Matches refuses a retired config. Guarded requests also require a current
// session policy; a newly constructed provider alone cannot prove it.
func (p AuxiliaryProvenance) Matches(cfg *config.Config, st *State, guarded bool) bool {
	if !guarded {
		return true
	}
	if p.cfg == nil || cfg != p.cfg {
		return false
	}
	if st == nil || p.policy == [sha256.Size]byte{} || p.policy != st.auxiliaryPolicy() {
		return false
	}
	return p.liveCfg == nil || p.liveCfg() == cfg
}

func (s *State) auxiliaryPolicy() [sha256.Size]byte {
	s.mu.RLock()
	p := struct {
		CWD, Mode, Permission, Model, Reasoning, Toolset, ClientPrompt, HookContext string
		Directories, Commands, Writes, HTTP                                         []string
		Rules                                                                       uint64
		Restriction                                                                 *TurnRestriction
	}{
		CWD: s.CWD, Mode: string(s.Mode), Permission: s.PermissionMode,
		Model: s.SelectedModelID, Reasoning: s.SelectedReasoning, Toolset: s.SelectedToolset,
		ClientPrompt: s.acpSystemPrompt, HookContext: s.HookContext,
		Directories: slices.Clone(s.additionalDirectories), Commands: slices.Clone(s.PermissionCommandGrants),
		Writes: slices.Clone(s.PermissionWriteGrants), HTTP: slices.Clone(s.PermissionHTTPGrants),
		Rules: s.rulesGeneration, Restriction: s.turnRestriction,
	}
	s.mu.RUnlock()
	p.CWD = auxiliaryWorkspaceKey(p.CWD)
	for i, dir := range p.Directories {
		p.Directories[i] = auxiliaryWorkspaceKey(dir)
	}
	data, err := json.Marshal(p)
	if err != nil {
		return [sha256.Size]byte{}
	}
	return sha256.Sum256(data)
}

func auxiliaryWorkspaceKey(path string) string {
	path = CanonicalWorkspacePath(path)
	if caseInsensitivePaths {
		return strings.ToLower(path)
	}
	return path
}

// SetTurnSend records the request shape of the call about to go out.
func (s *State) SetTurnSend(send TurnSend) {
	s.mu.Lock()
	defer s.mu.Unlock()
	send.Tools = append([]llm.ToolDefinition(nil), send.Tools...)
	send.PeerTools = append([]string(nil), send.PeerTools...)
	s.turnSend = &send
}

// TurnSend returns the last recorded request shape of this session. ok is
// false before the session has sent anything in this process, which is where a
// call that wants to repeat a cached prefix has nothing to repeat.
func (s *State) TurnSend() (TurnSend, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.turnSend == nil {
		return TurnSend{}, false
	}
	return *s.turnSend, true
}
