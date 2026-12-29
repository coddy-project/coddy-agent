//go:build computeruse && linux && !android

package computeruse

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/godbus/dbus/v5"

	"github.com/EvilFreelancer/coddy-agent/internal/config"
)

type waylandSessionKey struct{}

// WithWaylandSession defers even looking up the owner until Linux selects Wayland.
func WithWaylandSession(ctx context.Context, get func() (*WaylandSession, error)) context.Context {
	return context.WithValue(ctx, waylandSessionKey{}, get)
}

// WaylandSession belongs to one live chat. The process-wide desktop lease
// still serializes scripts, but does not own this portal or its idle timer.
type WaylandSession struct {
	mu      sync.Mutex
	cfg     config.ComputerUseConfig
	link    *waylandLink
	closed  bool
	workers sync.WaitGroup
	connect func(context.Context) (waylandPortal, error)
}

type waylandLink struct {
	driver *waylandDriver
	stop   chan struct{}
	cancel context.CancelFunc // non-nil only while opening or executing an action
	last   time.Time
	timer  *time.Timer
}

func NewWaylandSession(cfg config.ComputerUseConfig) *WaylandSession {
	return &WaylandSession{cfg: cfg, connect: func(ctx context.Context) (waylandPortal, error) { return connectPortal(ctx) }}
}

func (s *WaylandSession) Close() {
	s.mu.Lock()
	s.closed = true
	s.dropLocked()
	s.mu.Unlock()
	s.workers.Wait()
}

// Configure never waits for portal I/O. A timeout change is not activity.
func (s *WaylandSession) Configure(cfg config.ComputerUseConfig) {
	s.mu.Lock()
	defer s.mu.Unlock()
	old := s.cfg
	s.cfg = cfg
	if !cfg.Enable || cfg.Backend != old.Backend || cfg.Input != old.Input || cfg.Scripts != old.Scripts {
		s.dropLocked()
	} else if c := s.link; c != nil && c.cancel == nil && cfg.Wayland != old.Wayland {
		s.armLocked(c)
	}
}

func (s *WaylandSession) remainingLocked(c *waylandLink) time.Duration {
	seconds := s.cfg.Wayland.IdleTimeoutSeconds
	if seconds == 0 {
		seconds = config.DefaultComputerUseConfig().Wayland.IdleTimeoutSeconds
	}
	return time.Until(c.last.Add(time.Duration(seconds) * time.Second))
}

func (s *WaylandSession) armLocked(c *waylandLink) {
	if c.timer != nil {
		c.timer.Stop()
	}
	remaining := s.remainingLocked(c)
	if remaining <= 0 {
		s.dropLocked()
		return
	}
	var timer *time.Timer
	timer = time.AfterFunc(remaining, func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.link == c && c.timer == timer && c.cancel == nil {
			s.dropLocked()
		}
	})
	c.timer = timer
}

func (s *WaylandSession) dropLocked() {
	c := s.link
	if c == nil {
		return
	}
	s.link = nil
	if c.timer != nil {
		c.timer.Stop()
	}
	close(c.stop)
	if c.cancel != nil {
		c.cancel() // the active call releases the resources on its way out
	} else {
		go s.dispose(c)
	}
}

func (s *WaylandSession) dispose(c *waylandLink) {
	defer s.workers.Done()
	if c.driver != nil {
		c.driver.close()
	}
}

func (s *WaylandSession) acquire(ctx context.Context, l *lease) (driver, func(), error) {
	opts := waylandOptions(ctx)
	s.mu.Lock()
	cfg := s.cfg
	staleScript := opts.ScriptMaxActions > 0 && (!cfg.Scripts.AllowScripts || opts.ScriptMaxActions > cfg.Scripts.MaxActions || opts.ScriptDefaultActions > cfg.Scripts.DefaultActions)
	if s.closed || !cfg.Enable || cfg.Backend != opts.Backend || staleScript ||
		cfg.Input.AllowMouse != opts.AllowMouse || cfg.Input.AllowKeyboard != opts.AllowKeyboard {
		s.mu.Unlock()
		return nil, nil, errors.New("the Wayland access policy changed; start a new turn")
	}
	c := s.link
	if c != nil && c.cancel != nil {
		s.mu.Unlock()
		return nil, nil, errors.New("another Wayland action is running")
	}
	// The timer callback might still be waiting for this lock.
	if c != nil && s.remainingLocked(c) <= 0 {
		s.dropLocked()
		c = nil
	}
	// A running script cannot acquire another monitor after a disconnect.
	if l != nil && l.platform != nil && (c == nil || c.driver != l.platform) {
		s.mu.Unlock()
		return nil, nil, errPortalClosed
	}
	if c == nil {
		c = &waylandLink{stop: make(chan struct{})}
		s.link = c
		s.workers.Add(1)
	}
	if c.timer != nil {
		c.timer.Stop()
		c.timer = nil
	}
	ctx, c.cancel = context.WithCancel(ctx)
	s.mu.Unlock()
	if c.driver == nil {
		bus, err := s.connect(ctx)
		if err == nil {
			c.driver, err = startWayland(ctx, bus)
			if err != nil {
				bus.close()
			}
		}
		if err != nil {
			s.release(c, true)
			return nil, nil, err
		}
		// Never keep the calling turn or its lease alive through the idle period.
		c.driver.ctx = nil
		s.watch(c)
	}
	if err := ctx.Err(); err != nil {
		s.release(c, false)
		return nil, nil, err
	}
	if l != nil {
		l.platform = c.driver
		l.cleanup = func() {}
	}
	// Pointer and action context are never returned to the retained connection.
	d := *c.driver
	d.ctx = ctx
	return &d, func() { s.release(c, d.broken) }, nil
}

func (s *WaylandSession) release(c *waylandLink, broken bool) {
	s.mu.Lock()
	if broken && s.link == c {
		s.dropLocked()
	}
	c.cancel()
	c.cancel = nil
	if s.link != c {
		s.mu.Unlock()
		s.dispose(c)
		return
	}
	c.last = time.Now()
	s.armLocked(c)
	s.mu.Unlock()
}

func (s *WaylandSession) watch(c *waylandLink) {
	var done <-chan struct{}
	if frames, ok := c.driver.frames.(interface{ Done() <-chan struct{} }); ok {
		done = frames.Done()
	}
	var signals <-chan *dbus.Signal
	var checks chan chan error
	bus, ok := c.driver.portal.(*portalBus)
	if ok {
		signals = bus.signals
		checks = make(chan chan error)
		bus.checks, bus.watchStop = checks, c.stop
	}
	s.workers.Go(func() {
		for {
			select {
			case <-c.stop:
				return
			case <-done:
			case reply := <-checks:
				err := bus.drainSignals()
				reply <- err
				if err == nil {
					continue
				}
			case sig := <-signals:
				if !bus.revoked(sig) {
					continue
				}
			}
			s.mu.Lock()
			if s.link == c {
				s.dropLocked()
			}
			s.mu.Unlock()
			return
		}
	})
}
