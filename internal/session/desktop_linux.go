//go:build computeruse && linux && !android

package session

import (
	"context"
	"sync"

	"github.com/EvilFreelancer/coddy-agent/external/computeruse"
	"github.com/EvilFreelancer/coddy-agent/internal/config"
)

type desktopLifecycle struct {
	closed bool // guarded by Manager.mu
}

type desktopState struct {
	owner   *Manager // immutable
	wayland *computeruse.WaylandSession
	close   func()
}

func desktopFor(m *Manager) desktopState { return desktopState{owner: m} }

// DesktopContext defers acquisition until the driver actually selects Wayland.
func (s *State) DesktopContext(ctx context.Context, id string) (context.Context, error) {
	return computeruse.WithWaylandSession(ctx, func() (*computeruse.WaylandSession, error) {
		return s.waylandSession(id)
	}), nil
}

func (s *State) waylandSession(id string) (*computeruse.WaylandSession, error) {
	if s == nil || id == "" || id != s.ID {
		return nil, ErrSessionGone
	}
	if s.IsSubagentRun() {
		return nil, ErrSubagentReadOnly
	}
	m := s.desktop.owner
	if m == nil {
		return nil, ErrSessionGone
	}
	// No reload may slip between reading the config and subscribing.
	// Lock the live map before the state, as ForgetLiveSession does.
	m.cfgReplaceMu.Lock()
	defer m.cfgReplaceMu.Unlock()
	m.mu.RLock()
	defer m.mu.RUnlock()
	if m.desktops.closed || (!s.ephemeral && m.sessions[id] != s) {
		return nil, ErrSessionGone
	}
	if m.isDeleting(id) {
		return nil, ErrSessionDeleting
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.mcpClosed {
		return nil, ErrSessionGone
	}
	if s.ephemeral {
		return nil, nil // No live chat: the script owns its own connection.
	}
	if s.desktop.wayland == nil {
		w := computeruse.NewWaylandSession(m.activeCfg().ComputerUse)
		remove := m.AddConfigObserver(func(next *config.Config) { w.Configure(next.ComputerUse) })
		s.desktop.wayland = w
		s.desktop.close = sync.OnceFunc(func() {
			remove()
			w.Close()
		})
	}
	return s.desktop.wayland, nil
}

func (s *State) closeDesktop() {
	s.mu.RLock()
	stop := s.desktop.close
	s.mu.RUnlock()
	if stop != nil {
		stop()
	}
}

func (d *desktopLifecycle) close(m *Manager) {
	m.mu.Lock()
	d.closed = true
	states := make([]*State, 0, len(m.sessions))
	for _, s := range m.sessions {
		states = append(states, s)
	}
	m.mu.Unlock()
	for _, s := range states {
		s.closeDesktop()
	}
}
