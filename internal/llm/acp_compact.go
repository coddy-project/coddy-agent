package llm

import (
	"context"
	"encoding/json"
	"errors"
)

// A command advertisement belongs to a single live session. It is not a
// provider capability and must not survive replacement or come from disk.
type acpCompactState struct {
	// During session/load, discard replay until this exact request ends.
	loading uint64
	offered bool
	usage   AgentUsageUpdate
	model   string
	// Once triggered, wait for an actual low reading, even if the agent
	// keeps reporting the same full window after every prompt.
	blockedAt int
}

func (s *acpCompactState) update(u acpSessionUpdate, model string) {
	if s.loading != 0 {
		return
	}
	if u.SessionUpdate == "available_commands_update" {
		s.offered = false
		var commands []struct {
			Name string `json:"name"`
		}
		if json.Unmarshal(u.AvailableCommands, &commands) == nil {
			for _, cmd := range commands {
				if cmd.Name == "compact" {
					s.offered = true
					break
				}
			}
		}
		return
	}
	s.usage = AgentUsageUpdate{}
	if u.Used == nil || *u.Used < 0 || u.Size <= 0 {
		return
	}
	s.usage = AgentUsageUpdate{Used: *u.Used, Size: u.Size}
	s.model = model
	if !s.full(s.blockedAt) {
		s.blockedAt = 0
	}
}

func (s *acpCompactState) full(percent int) bool {
	// Round the trigger up without multiplying a wire-sized integer by 100.
	n := s.usage.Size
	return percent > 0 && percent <= 100 && n > 0 && s.usage.Used >= n/100*percent+(n%100*percent+99)/100
}

// Keep early notifications only while setup calls can still claim them.
// A cancelled call may never see a result (or even learn the session ID).
func (p *acpProcess) beginSetup(resuming string) func() {
	p.mu.Lock()
	p.openingCalls++
	p.expectCompactStateLocked(resuming)
	p.mu.Unlock()
	return func() {
		p.mu.Lock()
		defer p.mu.Unlock()
		p.openingCalls--
		if p.openingCalls == 0 {
			p.opening = nil
		}
	}
}

// The router may see a command list immediately after the session/new
// response, before the SDK wakes the caller that installs the session.
func (p *acpProcess) expectCompactStateLocked(id string) {
	if p.openingCalls == 0 || id == "" || len(id) > 4096 || p.states[id] != nil || len(p.opening) >= 128 {
		return
	}
	if p.opening == nil {
		p.opening = make(map[string]*acpCompactState)
	}
	p.opening[id] = &acpCompactState{}
}

func (p *acpProcess) compactReady(id string, manual bool, percent int, take bool) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	st := p.states[id]
	if st == nil || !st.compact.offered {
		return false
	}
	s := &st.compact
	if !manual && (s.blockedAt != 0 || !s.full(percent) || s.model != acpDefaults(*st).model) {
		return false
	}
	if take {
		s.blockedAt = percent
		s.usage = AgentUsageUpdate{}
	}
	return true
}

var errACPCompactSession = errors.New("/compact --agent requires a matching ACP session with a completed previous prompt; use /compact for local history")

var errACPCompactUnavailable = errors.New("the current ACP session must advertise /compact before it can be invoked; use /compact for local history")

// Check again after PreCompact: an agent may withdraw a command at any time.
func (p *acpProcess) prepareCompact(ctx context.Context, id string, conv *Conversation) (bool, error) {
	manual, percent := conv.CompactAgent, conv.AutoCompactPercent
	if !manual && percent == 0 {
		return false, nil
	}
	if p.compactReady(id, manual, percent, false) {
		if conv.BeforeCompact != nil {
			if err := conv.BeforeCompact(ctx, manual); err != nil {
				if manual {
					return false, err
				}
				return false, ctx.Err()
			}
		}
		if err := ctx.Err(); err != nil {
			return false, err
		}
		if p.compactReady(id, manual, percent, true) {
			return true, nil
		}
	}
	if manual {
		return false, errACPCompactUnavailable
	}
	return false, nil
}
