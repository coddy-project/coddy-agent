package session

import (
	"strings"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/llm"
)

func peerFixture(t *testing.T) (*Manager, func(id, parent string) *State) {
	t.Helper()
	cfg := &config.Config{}
	m := &Manager{sessions: map[string]*State{}}
	cwd := t.TempDir()
	return m, func(id, parent string) *State {
		st := &State{ID: id, CWD: cwd, Mode: ModeAgent, PermissionMode: "ask", childRun: true}
		names := []string{"read", SubagentPeersToolName, SubagentMessageToolName}
		st.SetSubagentMeta(SubagentMeta{Name: "general", Role: "coordinate", ParentSessionID: parent, Tools: names})
		send := TurnSend{PeerPolicy: cfg, PeerTools: names, Input: llm.ProviderInput{Type: "openai"}}
		for _, name := range names {
			send.Tools = append(send.Tools, llm.ToolDefinition{Name: name})
		}
		st.SetTurnSend(send)
		m.sessions[id] = st
		return st
	}
}

func TestSubagentPeerMailboxScopeAndBounds(t *testing.T) {
	m, add := peerFixture(t)
	a, b, c := add("a", "root"), add("b", "root"), add("c", "other")
	b.SetTitlePinnedWithoutPersist("Check migration tests")
	for _, st := range []*State{a, b, c} {
		defer m.markTurnActive(st.ID)()
	}
	inbox, err := m.SubagentPeers(a)
	if err != nil || len(inbox.Peers) != 1 || inbox.Peers[0].SessionID != b.ID || inbox.Peers[0].Task != "Check migration tests" {
		t.Fatalf("peers=%+v err=%v", inbox, err)
	}
	for _, id := range []string{a.ID, c.ID, "missing"} {
		if err := m.SendSubagentPeerMessage(a, id, "request"); err == nil {
			t.Errorf("accepted %s", id)
		}
	}
	if err := m.SendSubagentPeerMessage(a, b.ID, "hello"); err != nil {
		t.Fatal(err)
	}
	inbox, err = m.SubagentPeers(b)
	if err != nil || len(inbox.Messages) != 1 || inbox.Messages[0] != (PeerMessage{FromID: a.ID, FromName: "general", Text: "hello"}) {
		t.Fatalf("inbox=%+v err=%v", inbox, err)
	}
	inbox, _ = m.SubagentPeers(b)
	if len(inbox.Messages) != 0 {
		t.Fatal("mail was not drained")
	}
	for i := 0; i < maxPeerMailbox; i++ {
		if err := m.SendSubagentPeerMessage(a, b.ID, "x"); err != nil {
			t.Fatal(err)
		}
	}
	if err := m.SendSubagentPeerMessage(a, b.ID, "x"); err == nil {
		t.Fatal("unbounded mailbox")
	}
	if err := m.SendSubagentPeerMessage(a, b.ID, strings.Repeat("x", maxPeerMessageBytes+1)); err == nil {
		t.Fatal("unbounded message")
	}
}

func TestSubagentPeersRejectIncompatibleAuthority(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*State, *TurnSend)
		hidden bool
	}{
		{"ACP", func(_ *State, o *TurnSend) { o.Input.Type = "acp" }, true},
		{"restricted turn", func(s *State, _ *TurnSend) { s.SetTurnRestriction(&TurnRestriction{AskAlways: true}) }, true},
		{"blind reviewer", func(s *State, _ *TurnSend) {
			s.SetSubagentMeta(SubagentMeta{Name: "explore", ParentSessionID: "root", Tools: []string{"read"}})
		}, true},
		{"effective toolset", func(_ *State, o *TurnSend) { o.PeerTools = append(o.PeerTools, "run_command") }, false},
		{"policy", func(_ *State, o *TurnSend) { o.PeerPolicy = &config.Config{} }, false},
		{"role", func(s *State, _ *TurnSend) { m := s.Subagent(); m.Role = "unrelated"; s.SetSubagentMeta(*m) }, false},
		{"permission mode", func(s *State, _ *TurnSend) { s.SetPermissionMode("bypass") }, false},
		{"cached grant", func(s *State, _ *TurnSend) { s.RestorePermissionGrantsWithoutPersist([]string{"go test"}, nil, nil) }, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, add := peerFixture(t)
			a, b := add("a", "root"), add("b", "root")
			defer m.markTurnActive(a.ID)()
			defer m.markTurnActive(b.ID)()
			offer, _ := b.TurnSend()
			tc.change(b, &offer)
			b.SetTurnSend(offer)
			if err := m.SendSubagentPeerMessage(a, b.ID, "request"); err == nil {
				t.Fatal("accepted incompatible peer")
			}
			inbox, err := m.SubagentPeers(a)
			if err != nil || (len(inbox.Peers) == 0) != tc.hidden {
				t.Fatalf("inbox=%+v err=%v", inbox, err)
			}
		})
	}
}

func TestSubagentPeersRejectInactiveAndStaleRuns(t *testing.T) {
	m, add := peerFixture(t)
	a, b := add("a", "root"), add("b", "root")
	root := &State{ID: "root"}
	m.sessions[root.ID] = root
	defer m.markTurnActive(root.ID)()
	if _, err := m.SubagentPeers(root); err == nil {
		t.Fatal("root accepted")
	}
	defer m.markTurnActive(a.ID)()
	end := m.markTurnActive(b.ID)
	if err := m.SendSubagentPeerMessage(a, b.ID, "for the old run"); err != nil {
		t.Fatal(err)
	}
	end()
	if err := m.SendSubagentPeerMessage(a, b.ID, "late"); err == nil {
		t.Fatal("inactive recipient accepted")
	}
	m.RetireSubagentSession(b.ID)
	resumed := add(b.ID, "root")
	defer m.markTurnActive(resumed.ID)()
	if _, err := m.SubagentPeers(b); err == nil {
		t.Fatal("stale run polled a resumed child")
	}
	if err := m.SendSubagentPeerMessage(b, a.ID, "stale sender"); err == nil {
		t.Fatal("stale run sent as a resumed child")
	}
	inbox, err := m.SubagentPeers(resumed)
	if err != nil || len(inbox.Messages) != 0 || len(m.peerMail) != 0 {
		t.Fatalf("old run mailbox left behind: %+v err=%v", inbox, err)
	}
}
