//go:build computeruse && linux && !android

package computeruse

import (
	"context"
	"errors"
	"fmt"
	"image"
	"testing"
	"testing/synctest"
	"time"

	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/godbus/dbus/v5"
)

type chatPortal struct {
	*testStreamPortal
	lost     chan struct{}
	block    chan struct{}
	frameErr error
}

func (p *chatPortal) Done() <-chan struct{} { return p.lost }
func (p *chatPortal) openFrames(ctx context.Context, s dbus.ObjectPath, n uint32, sz image.Point) (waylandFrames, error) {
	_, err := p.testStreamPortal.openFrames(ctx, s, n, sz)
	return p, err
}
func (p *chatPortal) frame(ctx context.Context) (*image.RGBA, error) {
	if p.block != nil {
		select {
		case <-p.block:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	if p.frameErr != nil {
		return nil, p.frameErr
	}
	return p.testStreamPortal.frame(ctx)
}

type chatFixture struct {
	owner   *WaylandSession
	cfg     config.ComputerUseConfig
	portals []*chatPortal
}

func chat(t *testing.T) *chatFixture {
	cfg := config.DefaultComputerUseConfig()
	cfg.Enable = true
	f := &chatFixture{cfg: cfg, owner: NewWaylandSession(cfg)}
	f.owner.connect = func(context.Context) (waylandPortal, error) {
		p := &chatPortal{&testStreamPortal{fakeWayland: &fakeWayland{result: waylandGrant(t, -1920, 1)}, size: image.Pt(8, 6)}, make(chan struct{}), nil, nil}
		f.portals = append(f.portals, p)
		return p, nil
	}
	return f
}
func (f *chatFixture) call(ctx context.Context, args ...string) error {
	ctx, release, err := Acquire(ctx)
	if err != nil {
		return err
	}
	defer release()
	ctx = WithWaylandSession(ctx, func() (*WaylandSession, error) { return f.owner, nil })
	for _, arg := range args {
		if _, _, err = RunNative(ctx, arg); err != nil {
			return err
		}
	}
	return nil
}

const shot = `{"action":"screenshot"}`

// UseTestPortal replaces only the portal on the manager-owned session.
func UseTestPortal(t *testing.T, ctx context.Context) func() error {
	t.Helper()
	owner, err := ctx.Value(waylandSessionKey{}).(func() (*WaylandSession, error))()
	if err != nil || owner == nil {
		t.Fatalf("no live Wayland session: %v", err)
	}
	f := chat(t)
	owner.connect = f.owner.connect
	return func() error {
		if len(f.portals) != 1 {
			return fmt.Errorf("got %d portals", len(f.portals))
		}
		p := f.portals[0]
		if p.reads != 3 || p.opens != 1 || p.stops != 1 || p.closed.Load() != 1 {
			return fmt.Errorf("reads=%d opens=%d stops=%d closes=%d", p.reads, p.opens, p.stops, p.closed.Load())
		}
		return nil
	}
}

func TestWaylandChatIdle(t *testing.T) {
	t.Setenv("WAYLAND_DISPLAY", "fake")
	synctest.Test(t, func(t *testing.T) {
		f, g := chat(t), chat(t)
		defer f.owner.Close()
		defer g.owner.Close()
		if err := f.call(t.Context(), shot); err != nil {
			t.Fatal(err)
		}
		p := f.portals[0]
		time.Sleep(299 * time.Second)
		synctest.Wait()
		if p.closed.Load() != 0 {
			t.Fatal("early expiration")
		}
		if err := f.call(t.Context(), `{"action":"key","key":"badkey"}`); err == nil {
			t.Fatal("invalid key")
		}
		if err := g.call(t.Context(), shot); err != nil || len(g.portals) != 1 {
			t.Fatal("chat isolation", err)
		}
		time.Sleep(299 * time.Second)
		synctest.Wait()
		if p.closed.Load() != 0 || len(f.portals) != 1 {
			t.Fatal("old timer or ordinary error closed a live grant")
		}
		time.Sleep(time.Second)
		synctest.Wait()
		if p.stops != 1 || g.portals[0].stops != 1 {
			t.Fatal("grant outlived idle timeout")
		}
		if err := f.call(t.Context(), shot); err != nil || len(f.portals) != 2 {
			t.Fatal("new consent required", err)
		}
		f.cfg.Wayland.IdleTimeoutSeconds = 10
		time.Sleep(8 * time.Second)
		f.owner.Configure(f.cfg)
		time.Sleep(2 * time.Second)
		synctest.Wait()
		if f.portals[1].closed.Load() != 1 {
			t.Fatal("reload reset idle time")
		}
	})
}
func TestWaylandStopAndRevocation(t *testing.T) {
	t.Setenv("WAYLAND_DISPLAY", "fake")
	for _, event := range []string{"stream", "disable", "driver", "input", "close", "failure"} {
		t.Run(event, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := chat(t)
				defer f.owner.Close()
				if err := f.call(t.Context(), shot); err != nil {
					t.Fatal(err)
				}
				p := f.portals[0]
				p.block = make(chan struct{})
				result := make(chan error, 1)
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				go func() { result <- f.call(ctx, `{"action":"click","x":1,"y":2}`) }()
				synctest.Wait()
				if err := f.call(t.Context(), shot); err == nil {
					t.Fatal("overlapping actions")
				}
				time.Sleep(301 * time.Second)
				synctest.Wait()
				if p.closed.Load() != 0 {
					t.Fatal("expired during action")
				}
				cancel()
				if err := <-result; !errors.Is(err, context.Canceled) || len(p.events) > 0 {
					t.Fatal("stop", err)
				}
				close(p.block)
				if err := f.call(t.Context(), shot); err != nil || len(f.portals) != 1 {
					t.Fatal("stop lost grant", err)
				}
				switch event {
				case "stream":
					close(p.lost)
				case "disable":
					f.cfg.Enable = false
				case "driver":
					f.cfg.Backend = "xorg"
				case "input":
					f.cfg.Input.AllowKeyboard = false
				case "close":
					f.owner.Close()
				case "failure":
					p.fail = true
					if f.call(t.Context(), shot) == nil {
						t.Fatal("dead stream")
					}
				}
				f.owner.Configure(f.cfg)
				synctest.Wait()
				if p.closed.Load() != 1 || p.stops != 1 || len(f.portals) != 1 {
					t.Fatal("leaked or reopened stream")
				}
				if event == "input" || event == "driver" || event == "disable" || event == "close" {
					if f.call(t.Context(), `{"action":"type","text":"x"}`) == nil || len(f.portals) != 1 {
						t.Fatal("stale tool regained access")
					}
				}
			})
		})
	}
}

func TestWaylandNoSilentReopen(t *testing.T) {
	t.Setenv("WAYLAND_DISPLAY", "fake")
	synctest.Test(t, func(t *testing.T) {
		f := chat(t)
		defer f.owner.Close()
		ctx, release, err := Acquire(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		defer release()
		if err := f.call(ctx, shot); err != nil {
			t.Fatal(err)
		}
		close(f.portals[0].lost)
		synctest.Wait()
		if err := f.call(ctx, shot); !errors.Is(err, errPortalClosed) || len(f.portals) != 1 {
			t.Fatal("reopened during script", err)
		}
	})
}

func TestWaylandReconfigureDuringAction(t *testing.T) {
	t.Setenv("WAYLAND_DISPLAY", "fake")
	synctest.Test(t, func(t *testing.T) {
		f := chat(t)
		defer f.owner.Close()
		if err := f.call(t.Context(), shot); err != nil {
			t.Fatal(err)
		}
		p := f.portals[0]
		p.block = make(chan struct{})
		result := make(chan error, 1)
		go func() { result <- f.call(t.Context(), `{"action":"click","x":1,"y":2}`) }()
		synctest.Wait()
		f.cfg.Input.AllowMouse = false
		f.owner.Configure(f.cfg)
		if err := <-result; err == nil || len(p.events) != 0 || p.closed.Load() != 1 {
			t.Fatal("input after policy change", err)
		}
	})
}

func TestWaylandRejectStaleScript(t *testing.T) {
	t.Setenv("WAYLAND_DISPLAY", "fake")
	f := chat(t)
	defer f.owner.Close()
	ctx := WithWaylandSession(t.Context(), func() (*WaylandSession, error) { return f.owner, nil })
	opts := DefaultOptions()
	opts.ScriptMaxActions = f.cfg.Scripts.MaxActions
	f.cfg.Scripts.AllowScripts = false
	f.owner.Configure(f.cfg)
	if _, _, err := RunConfigured(ctx, shot, opts); err == nil || len(f.portals) != 0 {
		t.Fatal("disabled script opened portal")
	}
}

func TestWaylandLateTimerDoesNotExtendGrant(t *testing.T) {
	t.Setenv("WAYLAND_DISPLAY", "fake")
	f := chat(t)
	defer f.owner.Close()
	if err := f.call(t.Context(), shot); err != nil {
		t.Fatal(err)
	}
	// Model the instant after the deadline, before the timer runs.
	f.owner.mu.Lock()
	f.owner.link.last = time.Now().Add(-301 * time.Second)
	f.owner.mu.Unlock()
	if err := f.call(t.Context(), shot); err != nil || len(f.portals) != 2 {
		t.Fatalf("expired permission reused: %v", err)
	}
}

func TestWaylandQueuedRevocationDuringCheck(t *testing.T) {
	for _, idle := range []bool{false, true} {
		for _, sig := range []*dbus.Signal{
			{Sender: ":1.5", Name: portalClosed, Path: "/session"},
			{Sender: "org.freedesktop.DBus", Name: "org.freedesktop.DBus.NameOwnerChanged", Body: []any{desktopPortal, ":1.5", ":1.6"}},
		} {
			synctest.Test(t, func(t *testing.T) {
				b := &portalBus{owner: ":1.5", session: "/session", signals: make(chan *dbus.Signal, 1)}
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				c := &waylandLink{driver: &waylandDriver{portal: b}, stop: make(chan struct{}), cancel: cancel}
				s := &WaylandSession{link: c}
				s.watch(c)
				synctest.Wait() // The watcher is waiting to receive the signal.
				b.signals <- sig
				if !idle {
					if err := b.checkSession(); !errors.Is(err, errPortalClosed) {
						t.Errorf("%s was already pending but access check returned %v", sig.Name, err)
					}
				}
				synctest.Wait()
				if ctx.Err() == nil {
					t.Error("watcher did not cancel the active action")
				}
			})
		}
	}
}

func TestWaylandFrameTimeoutKeepsLiveGrant(t *testing.T) {
	t.Setenv("WAYLAND_DISPLAY", "fake")
	f := chat(t)
	defer f.owner.Close()
	if err := f.call(t.Context(), shot); err != nil {
		t.Fatal(err)
	}
	p := f.portals[0]
	p.frameErr = fmt.Errorf("waiting for PipeWire frame: %w", context.DeadlineExceeded)
	if err := f.call(t.Context(), shot); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected frame timeout, got %v", err)
	}
	p.frameErr = nil
	if err := f.call(t.Context(), shot); err != nil || len(f.portals) != 1 {
		t.Fatalf("resuming capture: %v, grants: %d", err, len(f.portals))
	}
}
