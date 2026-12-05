package session

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/llm"
	"github.com/EvilFreelancer/coddy-agent/internal/mcp"
)

const (
	SubagentPeersToolName   = "subagent_peers"
	SubagentMessageToolName = "subagent_message"
	maxPeerMessageBytes     = 8192
	maxPeerMailbox          = 20
)

// PeerMessage is untrusted data from another child, never an operator instruction.
type PeerMessage struct {
	FromID    string     `json:"from_id"`
	FromName  string     `json:"from_name"`
	Text      string     `json:"text"`
	Files     []PeerFile `json:"files,omitempty"`
	FileError string     `json:"file_error,omitempty"`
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
	return m.pollSubagentPeers(sender, savePeerFiles)
}

// Only polls of this recipient wait on its delivery gate. Leave the claimed
// prefix in peerMail so concurrent enqueues still charge it to quota.
func (m *Manager) pollSubagentPeers(sender *State, save func(string, []peerFileSnapshot) ([]PeerFile, func(bool), error)) (PeerInbox, error) {
	if sender == nil {
		return PeerInbox{}, fmt.Errorf("not a live peer-enabled subagent turn")
	}
	release := m.beginPeerDelivery(sender.ID)
	defer release()
	unlock := m.lockPeerState()
	meta, offer, ok := m.peerOfferLocked(sender)
	if !ok {
		unlock()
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
	pending := m.peerMail[sender]
	raw := authorityForPeer(sender, meta, offer)
	dir := sender.GetPersistedSessionDir()
	unlock()
	sort.Slice(out.Peers, func(i, j int) bool { return out.Peers[i].SessionID < out.Peers[j].SessionID })
	if len(pending) == 0 {
		return out, nil
	}
	authority := raw.canonical()
	var finishes []func(bool)
	commit := false
	defer func() {
		for i := len(finishes) - 1; i >= 0; i-- {
			finishes[i](commit)
		}
		m.consumePeerPrefix(sender, len(pending))
	}()
	for _, mail := range pending {
		if mail.policy != offer.PeerPolicy || !samePeerAuthority(mail.receiver, authority) {
			continue
		}
		message := mail.message
		if len(mail.files) != 0 {
			if !peerCanRead(offer) {
				continue
			}
			files, finish, err := save(dir, mail.files)
			if err != nil {
				message.FileError = "Peer attachments could not be saved in this session's assets."
			} else {
				finishes = append(finishes, finish)
				message.Files = files
			}
		}
		out.Messages = append(out.Messages, message)
	}
	// Resolve workspace paths outside the locks, then compare the live raw
	// authority under the locks at the point where delivery is committed.
	stillCanonical := samePeerAuthority(authority, raw.canonical())
	unlock = m.lockPeerState()
	currentMeta, currentOffer, live := m.peerOfferLocked(sender)
	commit = live && stillCanonical && currentMeta.ParentSessionID == meta.ParentSessionID &&
		offer.PeerPolicy == currentOffer.PeerPolicy && (!peerCanRead(offer) || peerCanRead(currentOffer)) &&
		dir == sender.GetPersistedSessionDir() && samePeerAuthority(raw, authorityForPeer(sender, currentMeta, currentOffer))
	unlock()
	if !commit {
		out.Messages = []PeerMessage{}
	}
	return out, nil
}

// Release quota only after the materialization and its finalizers complete.
func (m *Manager) consumePeerPrefix(recipient *State, count int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if mail := m.peerMail[recipient]; len(mail) >= count {
		// Copy only the suffix, so the queue releases references to the drained batch.
		if len(mail) == count {
			delete(m.peerMail, recipient)
		} else {
			m.peerMail[recipient] = slices.Clone(mail[count:])
		}
	}
}

// The gate tracks only recipients with a poll in progress. Wait outside m.mu,
// including when the same session ID is retired and reopened during delivery.
func (m *Manager) beginPeerDelivery(id string) func() {
	for {
		m.mu.Lock()
		if wait := m.peerDelivery[id]; wait != nil {
			m.mu.Unlock()
			<-wait
			continue
		}
		done := make(chan struct{})
		if m.peerDelivery == nil {
			m.peerDelivery = make(map[string]chan struct{})
		}
		m.peerDelivery[id] = done
		m.mu.Unlock()
		return func() {
			m.mu.Lock()
			delete(m.peerDelivery, id)
			close(done)
			m.mu.Unlock()
		}
	}
}

func (m *Manager) lockPeerState() func() {
	m.mu.Lock()
	m.activeTurnMu.Lock()
	return func() { m.activeTurnMu.Unlock(); m.mu.Unlock() }
}

// SendSubagentPeerMessage accepts only active immediate siblings with matching
// tool and permission boundaries. It does not execute or delegate anything.
func (m *Manager) SendSubagentPeerMessage(from *State, toID, text string) error {
	return m.sendPeerMessage(context.Background(), from, toID, text, nil, nil)
}

// SendSubagentPeerFiles also checks the runtime's path-level read policy. The
// callback runs outside manager locks; after capture both live runs and their
// authority must still match the admission decision.
func (m *Manager) SendSubagentPeerFiles(ctx context.Context, from *State, toID, text string, paths []string, authorize func(context.Context, string) error) error {
	return m.sendPeerMessage(ctx, from, toID, text, paths, authorize)
}

func (m *Manager) sendPeerMessage(ctx context.Context, from *State, toID, text string, paths []string, authorize func(context.Context, string) error) error {
	if strings.TrimSpace(text) == "" || len(text) > maxPeerMessageBytes {
		return fmt.Errorf("message must contain 1 to %d bytes", maxPeerMessageBytes)
	}
	if len(paths) > MaxTransferFiles {
		return fmt.Errorf("at most %d peer files may be sent", MaxTransferFiles)
	}
	unlock := m.lockPeerState()
	initial, err := m.admitPeerSend(from, toID, len(paths) != 0)
	unlock()
	if err != nil {
		return err
	}
	sender, receiver, compatible := initial.canonical(len(paths) != 0)
	if !compatible {
		return fmt.Errorf("peer has different authority; messaging is unavailable")
	}
	var files []peerFileSnapshot
	if len(paths) != 0 {
		if authorize == nil {
			return fmt.Errorf("peer attachment read authorization is unavailable")
		}
		files, err = m.capturePeerFiles(ctx, initial.sender.cwd, paths, authorize)
		if err != nil {
			return err
		}
		nowSender, nowReceiver, compatible := initial.canonical(true)
		if !compatible || !samePeerAuthority(sender, nowSender) || !samePeerAuthority(receiver, nowReceiver) {
			return fmt.Errorf("peer workspace changed while capturing attachments")
		}
	}
	defer m.lockPeerState()()
	current, err := m.admitPeerSend(from, toID, len(paths) != 0)
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if initial.to != current.to || initial.parent != current.parent || initial.policy != current.policy || !samePeerAuthority(initial.sender, current.sender) || !samePeerAuthority(initial.receiver, current.receiver) {
		return fmt.Errorf("peer authority changed while sending")
	}
	current.receiver = receiver
	count, size := peerFileUsage(m.peerMail[current.to])
	if len(files) != 0 && (count+len(files) > maxPeerQueuedFiles || size+peerFilesSize(files) > maxPeerQueuedBytes) {
		return fmt.Errorf("peer attachment mailbox is full")
	}
	m.queuePeerMail(current, from.ID, text, files)
	return nil
}

type peerSendAdmission struct {
	to               *State
	name, parent     string
	policy           *config.Config
	sender, receiver peerAuthority
}

func (m *Manager) admitPeerSend(from *State, toID string, files bool) (peerSendAdmission, error) {
	to := m.sessions[toID]
	a, fromOffer, fromOK := m.peerOfferLocked(from)
	b, toOffer, toOK := m.peerOfferLocked(to)
	if !fromOK || !toOK || from == to || a.ParentSessionID != b.ParentSessionID || !peerOfferHas(fromOffer, SubagentMessageToolName) {
		return peerSendAdmission{}, fmt.Errorf("peer is not a live participating sibling")
	}
	sender, receiver := authorityForPeer(from, a, fromOffer), authorityForPeer(to, b, toOffer)
	if fromOffer.PeerPolicy != toOffer.PeerPolicy {
		return peerSendAdmission{}, fmt.Errorf("peer has different authority; messaging is unavailable")
	}
	if len(m.peerMail[to]) >= maxPeerMailbox {
		return peerSendAdmission{}, fmt.Errorf("peer mailbox is full")
	}
	if files {
		if !peerCanRead(fromOffer) || !peerCanRead(toOffer) || !filepath.IsAbs(to.GetPersistedSessionDir()) {
			return peerSendAdmission{}, fmt.Errorf("peer attachments require the read tool on both peers and a persisted recipient")
		}
		count, size := peerFileUsage(m.peerMail[to])
		if count >= maxPeerQueuedFiles || size >= maxPeerQueuedBytes {
			return peerSendAdmission{}, fmt.Errorf("peer attachment mailbox is full")
		}
	}
	return peerSendAdmission{to: to, name: a.Name, parent: a.ParentSessionID, policy: fromOffer.PeerPolicy, sender: sender, receiver: receiver}, nil
}

// canonical performs filesystem identity checks without manager locks.
func (a peerSendAdmission) canonical(files bool) (peerAuthority, peerAuthority, bool) {
	sender, receiver := a.sender.canonical(), a.receiver.canonical()
	comparable := sender
	if files && !equalPeerPath(sender.cwd, receiver.cwd) {
		project := mcp.TrustWorkspace(a.sender.cwd)
		if project != "" && equalPeerPath(project, mcp.TrustWorkspace(a.receiver.cwd)) {
			comparable.cwd = receiver.cwd
		}
	}
	return sender, receiver, samePeerAuthority(comparable, receiver)
}

func peerCanRead(offer TurnSend) bool {
	return peerOfferHas(offer, "read") && slices.Contains(offer.PeerTools, "read")
}

func (m *Manager) queuePeerMail(admission peerSendAdmission, fromID, text string, files []peerFileSnapshot) {
	if m.peerMail == nil {
		m.peerMail = make(map[*State][]queuedPeerMessage)
	}
	m.peerMail[admission.to] = append(m.peerMail[admission.to], queuedPeerMessage{
		message: PeerMessage{FromID: fromID, FromName: admission.name, Text: text},
		policy:  admission.policy, receiver: admission.receiver, files: files,
	})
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
	message  PeerMessage
	policy   *config.Config
	receiver peerAuthority
	files    []peerFileSnapshot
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

func (a peerAuthority) canonical() peerAuthority {
	a.cwd = CanonicalWorkspacePath(a.cwd)
	a.directories = slices.Clone(a.directories)
	for i := range a.directories {
		a.directories[i] = CanonicalWorkspacePath(a.directories[i])
	}
	return a
}

func equalPeerPath(a, b string) bool {
	return a == b || (caseInsensitivePaths && strings.EqualFold(a, b))
}

func samePeerAuthority(a, b peerAuthority) bool {
	if a.name != b.name || a.role != b.role || a.mode != b.mode || a.permissions != b.permissions || !equalPeerPath(a.cwd, b.cwd) || a.unavailableMCP || b.unavailableMCP || len(a.directories) != len(b.directories) {
		return false
	}
	for i, d := range a.directories {
		if !equalPeerPath(d, b.directories[i]) {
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
