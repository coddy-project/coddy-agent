package session

import (
	"fmt"
	"slices"
	"sort"
	"strings"

	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/llm"
)

const (
	SubagentPeersToolName   = "subagent_peers"
	SubagentMessageToolName = "subagent_message"
	maxPeerMessageBytes     = 8192
	maxPeerMailbox          = 20
)

// PeerMessage is untrusted data from another child, never an operator instruction.
type PeerMessage struct {
	FromID   string `json:"from_id"`
	FromName string `json:"from_name"`
	Text     string `json:"text"`
}

type SubagentPeer struct {
	SessionID string `json:"session_id"`
	Name      string `json:"name"`
	Status    string `json:"status"`
	Task      string `json:"task,omitempty"`
}

type PeerInbox struct {
	Peers    []SubagentPeer `json:"peers"`
	Messages []PeerMessage  `json:"messages"`
}

// SubagentPeers lists participating immediate siblings and drains only the
// calling run's mailbox. The pointer is the live run, not a reusable session ID.
func (m *Manager) SubagentPeers(sender *State) (PeerInbox, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.activeTurnMu.Lock()
	defer m.activeTurnMu.Unlock()
	meta, offer, ok := m.peerOfferLocked(sender)
	if !ok {
		return PeerInbox{}, fmt.Errorf("not a live peer-enabled subagent turn")
	}
	out := PeerInbox{Peers: []SubagentPeer{}, Messages: []PeerMessage{}}
	for id, st := range m.sessions {
		if st == sender {
			continue
		}
		p, _, ok := m.peerOfferLocked(st)
		if ok && p.ParentSessionID == meta.ParentSessionID {
			out.Peers = append(out.Peers, SubagentPeer{SessionID: id, Name: p.Name, Status: "running", Task: st.GetTitlePinned()})
		}
	}
	sort.Slice(out.Peers, func(i, j int) bool { return out.Peers[i].SessionID < out.Peers[j].SessionID })
	if pending := m.peerMail[sender]; len(pending) != 0 {
		// Compare with the sender's authority at enqueue time, even if it
		// has since finished. Drop messages if the receiver's authority moved.
		authority := authorityForPeer(sender, meta, offer)
		for _, mail := range pending {
			if mail.policy == offer.PeerPolicy && samePeerAuthority(mail.authority, authority) {
				out.Messages = append(out.Messages, mail.message)
			}
		}
	}
	delete(m.peerMail, sender)
	return out, nil
}

// SendSubagentPeerMessage accepts only active immediate siblings with matching
// tool and permission boundaries. It does not execute or delegate anything.
func (m *Manager) SendSubagentPeerMessage(from *State, toID, text string) error {
	if strings.TrimSpace(text) == "" || len(text) > maxPeerMessageBytes {
		return fmt.Errorf("message must contain 1 to %d bytes", maxPeerMessageBytes)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.activeTurnMu.Lock()
	defer m.activeTurnMu.Unlock()
	to := m.sessions[toID]
	a, fromOffer, fromOK := m.peerOfferLocked(from)
	b, toOffer, toOK := m.peerOfferLocked(to)
	if !fromOK || !toOK || from == to || a.ParentSessionID != b.ParentSessionID || !peerOfferHas(fromOffer, SubagentMessageToolName) {
		return fmt.Errorf("peer is not a live participating sibling")
	}
	fromAuthority, toAuthority := authorityForPeer(from, a, fromOffer), authorityForPeer(to, b, toOffer)
	if fromOffer.PeerPolicy != toOffer.PeerPolicy || !samePeerAuthority(fromAuthority, toAuthority) {
		return fmt.Errorf("peer has different authority; messaging is unavailable")
	}
	if m.peerMail == nil {
		m.peerMail = make(map[*State][]queuedPeerMessage)
	}
	if len(m.peerMail[to]) >= maxPeerMailbox {
		return fmt.Errorf("peer mailbox is full")
	}
	m.peerMail[to] = append(m.peerMail[to], queuedPeerMessage{PeerMessage{from.ID, a.Name, text}, fromOffer.PeerPolicy, fromAuthority})
	return nil
}

// Caller holds both m.mu and activeTurnMu. TurnSend is populated only by the
// native loop and belongs to this particular state, not a restored transcript.
func (m *Manager) peerOfferLocked(st *State) (*SubagentMeta, TurnSend, bool) {
	if st == nil || !st.childRun || m.sessions[st.ID] != st || m.activeTurns[st.ID] == 0 || m.isDeleting(st.ID) || st.IsUserCancelledTurn() || st.GetTurnRestriction() != nil {
		return nil, TurnSend{}, false
	}
	meta := st.Subagent()
	if meta == nil || meta.ParentSessionID == "" || meta.Kind != "" || meta.Scheduler != nil || m.isDeleting(meta.ParentSessionID) {
		return nil, TurnSend{}, false
	}
	offer, ok := st.TurnSend()
	return meta, offer, ok && offer.PeerPolicy != nil && offer.PeerPolicy.Subagents.ResolvedEnabled() && offer.Input.Type != "acp" && slices.Contains(meta.Tools, SubagentPeersToolName) && peerOfferHas(offer, SubagentPeersToolName)
}

func peerOfferHas(offer TurnSend, name string) bool {
	return slices.ContainsFunc(offer.Tools, func(d llm.ToolDefinition) bool { return d.Name == name })
}

type queuedPeerMessage struct {
	message   PeerMessage
	policy    *config.Config
	authority peerAuthority
}

type peerAuthority struct {
	name, role, cwd, mode, permissions                                                 string
	tools, effective, spawns, directories, commandGrants, writeGrants, httpGrants, mcp []string
	unavailableMCP                                                                     bool
}

func authorityForPeer(st *State, meta *SubagentMeta, offer TurnSend) peerAuthority {
	a := peerAuthority{name: meta.Name, role: meta.Role, cwd: st.GetCWD(), mode: st.EffectiveMode(), permissions: st.EffectivePermissionMode(), tools: meta.Tools, spawns: meta.Spawns, directories: st.GetAdditionalDirectories(), commandGrants: st.GetPermissionCommandGrants(), writeGrants: st.GetPermissionWriteGrants(), httpGrants: st.GetPermissionHTTPGrants()}
	if a.permissions == "" {
		a.permissions = offer.PeerPolicy.Tools.ResolvedPermMode()
	}
	a.effective = offer.PeerTools
	for _, client := range st.GetMCPClients() {
		if client.PoolKey() == "" || !client.Alive() {
			a.unavailableMCP = true
			break
		}
		a.mcp = append(a.mcp, client.Name()+"\x00"+client.PoolKey())
	}
	return a
}

func samePeerAuthority(a, b peerAuthority) bool {
	if a.name != b.name || a.role != b.role || a.mode != b.mode || a.permissions != b.permissions || !SameWorkspacePath(a.cwd, b.cwd) || a.unavailableMCP || b.unavailableMCP || len(a.directories) != len(b.directories) {
		return false
	}
	for i, d := range a.directories {
		if !SameWorkspacePath(d, b.directories[i]) {
			return false
		}
	}
	return samePeerTools(a.tools, b.tools) && samePeerTools(a.effective, b.effective) && samePeerTools(a.spawns, b.spawns) && samePeerTools(a.commandGrants, b.commandGrants) && samePeerTools(a.writeGrants, b.writeGrants) && samePeerTools(a.httpGrants, b.httpGrants) && samePeerTools(a.mcp, b.mcp)
}

func samePeerTools(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	counts := make(map[string]int, len(a))
	for _, v := range a {
		counts[v]++
	}
	for _, v := range b {
		counts[v]--
		if counts[v] < 0 {
			return false
		}
	}
	return true
}
