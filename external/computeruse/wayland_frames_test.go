//go:build computeruse && linux && !android

package computeruse

import (
	"context"
	"errors"
	"fmt"
	"image"
	"testing"

	"github.com/cucumber/godog"
	"github.com/godbus/dbus/v5"
)

type testStreamPortal struct {
	*fakeWayland
	opens, reads, stops int
	size                image.Point
	fail                bool
}

func (p *testStreamPortal) openFrames(_ context.Context, session dbus.ObjectPath, node uint32, size image.Point) (waylandFrames, error) {
	p.opens++
	if session != "/test/session" || node != 42 || size != image.Pt(8, 6) {
		return nil, errors.New("wrong stream")
	}
	return p, nil
}

func (p *testStreamPortal) stop() { p.stops++ }

func (p *testStreamPortal) frame(context.Context) (*image.RGBA, error) {
	if p.fail {
		return nil, errors.New("stream disconnected")
	}
	p.reads++
	img := image.NewRGBA(image.Rectangle{Max: p.size})
	img.Pix[img.PixOffset(1, 2)] = byte(p.reads)
	return img, nil
}

func TestWaylandStream(t *testing.T) {
	var p *testStreamPortal
	suite := godog.TestSuite{Options: &godog.Options{Format: "progress", Paths: []string{"../../features/wayland_pipewire.feature"}, TestingT: t}, ScenarioInitializer: func(s *godog.ScenarioContext) {
		s.Step(`^the user shared one monitor to the right of the primary screen$`, func() {
			p = &testStreamPortal{fakeWayland: &fakeWayland{result: waylandGrant(t, 1920, 1)}, size: image.Pt(8, 6)}
		})
		s.Step(`^the script captures two frames from that monitor$`, func() error {
			l := new(lease)
			d, done, err := attachWayland(t.Context(), l, p)
			if err != nil {
				return err
			}
			defer l.cleanup()
			defer done()
			for i := 1; i <= 2; i++ {
				img, err := d.capture(target{}, image.Rect(1, 2, 5, 4))
				if err != nil {
					return err
				}
				if img.Bounds() != image.Rect(0, 0, 4, 2) || int(img.Pix[0]) != i {
					return fmt.Errorf("incorrect crop or stale frame %d", i)
				}
			}
			return nil
		})
		s.Step(`^the script sees both updates without a Screenshot request and releases the stream$`, func() error {
			if p.opens != 1 || p.reads != 2 || p.stops != 1 || p.closed.Load() != 1 || len(p.methods) != 4 {
				return fmt.Errorf("stream: %+v, calls: %v", p, p.methods)
			}
			return nil
		})
	}}
	if suite.Run() != 0 {
		t.Fatal("stream capture failed")
	}
}

func TestWaylandStreamFailsClosed(t *testing.T) {
	for _, fail := range []bool{true, false} {
		p := &testStreamPortal{fakeWayland: &fakeWayland{result: waylandGrant(t, 0, 1)}, size: image.Pt(9, 6), fail: fail}
		d, done, err := attachWayland(t.Context(), nil, p)
		if err != nil {
			t.Fatal(err)
		}
		_, _, err = run(t.Context(), d, `{"action":"click","x":1,"y":1}`)
		done()
		if err == nil || len(p.events) != 0 || len(p.methods) != 4 || p.stops != 1 || p.closed.Load() != 1 {
			t.Fatalf("failed stream triggered fallback or input: %v %+v", err, p)
		}
	}
}

func TestWaylandStreamViewOnly(t *testing.T) {
	for _, devices := range []uint32{0, 1, 2} {
		grant := waylandGrant(t, 1920, 1)
		grant["devices"] = dbus.MakeVariant(devices)
		p := &testStreamPortal{fakeWayland: &fakeWayland{result: grant}, size: image.Pt(8, 6)}
		d, done, err := attachWayland(t.Context(), nil, p)
		if err != nil {
			t.Fatal(err)
		}
		if _, _, err := run(t.Context(), d, `{"action":"screenshot"}`); err != nil {
			t.Error(err)
		}
		for _, args := range []string{`{"action":"click","x":1,"y":1}`, `{"action":"key","key":"a"}`, `{"action":"type","text":"x"}`, `{"action":"type","text":"ф"}`} {
			if _, _, err := run(t.Context(), d, args); err == nil || len(p.events) != 0 {
				t.Errorf("view-only session accepted %s: %v", args, p.events)
			}
		}
		done()
	}
}
