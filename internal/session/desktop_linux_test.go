//go:build computeruse && linux && !android

package session

import (
	"errors"
	"sync"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/config"
)

func desktopManager(t *testing.T) *Manager {
	t.Helper()
	m, _ := ephemeralManager(t)
	m.Cfg().ComputerUse = config.DefaultComputerUseConfig()
	m.Cfg().ComputerUse.Enable = true
	t.Cleanup(m.CloseMCP)
	return m
}

func desktopChat(t *testing.T, m *Manager, id string) *State {
	t.Helper()
	s, err := m.EnsureHTTPSession(t.Context(), id, m.defaultCWD)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestWaylandSessionLifetime(t *testing.T) {
	id := NewSessionID()
	m, other := desktopManager(t), desktopManager(t)
	s := desktopChat(t, m, id)
	if _, err := s.DesktopContext(t.Context(), id); err != nil || len(m.cfgObservers) != 0 {
		t.Fatalf("binding context acquired Wayland: %v, observers %d", err, len(m.cfgObservers))
	}
	first, err := s.waylandSession(id)
	if err != nil || first == nil {
		t.Fatalf("first acquisition: %p, %v", first, err)
	}
	if again, err := s.waylandSession(id); err != nil || again != first || len(m.cfgObservers) != 1 {
		t.Fatalf("second acquisition: %p, %v, observers %d", again, err, len(m.cfgObservers))
	}
	if got, err := desktopChat(t, other, id).waylandSession(id); err != nil || got == nil || got == first {
		t.Fatalf("different manager: %p, %v", got, err)
	}
	m.ForgetLiveSession(id)
	if len(m.cfgObservers) != 0 {
		t.Fatal("observer survived unload")
	}
	reloaded := desktopChat(t, m, id)
	if got, err := reloaded.waylandSession(id); err != nil || got == nil || got == first {
		t.Fatalf("reopened session: %p, %v", got, err)
	}
	if _, err := s.waylandSession(id); !errors.Is(err, ErrSessionGone) {
		t.Fatalf("stale session: %v", err)
	}
	if err := m.DeleteSessionTree(id, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := reloaded.waylandSession(id); !errors.Is(err, ErrSessionGone) || len(m.cfgObservers) != 0 {
		t.Fatalf("deleted session: %v, observers %d", err, len(m.cfgObservers))
	}
}

func TestWaylandSessionRefusesInvalidOwner(t *testing.T) {
	m := desktopManager(t)
	s := desktopChat(t, m, NewSessionID())
	if _, err := s.waylandSession(NewSessionID()); err == nil {
		t.Fatal("accepted wrong session ID")
	}
	m.markDeleting([]string{s.ID}, true)
	if _, err := s.waylandSession(s.ID); !errors.Is(err, ErrSessionDeleting) {
		t.Fatalf("deleting session: %v", err)
	}
	m.markDeleting([]string{s.ID}, false)
	s.SetSubagentMeta(SubagentMeta{ParentSessionID: NewSessionID()})
	if _, err := s.waylandSession(s.ID); !errors.Is(err, ErrSubagentReadOnly) {
		t.Fatalf("child session: %v", err)
	}
	e := m.NewEphemeralState()
	if got, err := e.waylandSession(e.ID); err != nil || got != nil || len(m.cfgObservers) != 0 {
		t.Fatalf("ephemeral state: %p, %v, observers %d", got, err, len(m.cfgObservers))
	}
}

func TestWaylandSessionConcurrentFirstUse(t *testing.T) {
	m := desktopManager(t)
	s := desktopChat(t, m, NewSessionID())
	var wg sync.WaitGroup
	wg.Go(func() {
		next := *m.Cfg()
		next.ComputerUse.Wayland.IdleTimeoutSeconds = 30
		m.ReplaceConfig(&next)
	})
	for range 8 {
		wg.Go(func() {
			if got, err := s.waylandSession(s.ID); err != nil || got == nil {
				t.Errorf("concurrent acquisition: %p, %v", got, err)
			}
		})
	}
	wg.Wait()
	if len(m.cfgObservers) != 1 || m.cfgObserverSeq != 1 {
		t.Fatalf("created %d observers, %d still subscribed", m.cfgObserverSeq, len(m.cfgObservers))
	}
}

func TestWaylandSessionShutdown(t *testing.T) {
	for _, shutdown := range []string{"state", "manager"} {
		t.Run(shutdown, func(t *testing.T) {
			m := desktopManager(t)
			s := desktopChat(t, m, NewSessionID())
			unused := desktopChat(t, m, NewSessionID())
			if _, err := s.waylandSession(s.ID); err != nil {
				t.Fatal(err)
			}
			var wg sync.WaitGroup
			wg.Go(func() {
				next := *m.Cfg()
				next.ComputerUse.Enable = false
				m.ReplaceConfig(&next)
			})
			if shutdown == "manager" {
				m.CloseMCP()
				if _, err := unused.waylandSession(unused.ID); !errors.Is(err, ErrSessionGone) {
					t.Errorf("first acquisition after shutdown: %v", err)
				}
			} else {
				s.CloseAll()
			}
			wg.Wait()
			if _, err := s.waylandSession(s.ID); !errors.Is(err, ErrSessionGone) || len(m.cfgObservers) != 0 {
				t.Fatalf("after shutdown: %v, observers %d", err, len(m.cfgObservers))
			}
		})
	}
}
