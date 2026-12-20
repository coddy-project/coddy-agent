//go:build computeruse

package computeruse

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"image"
	"image/jpeg"
	"testing"
)

func run(ctx context.Context, d driver, args string) (string, []byte, error) {
	a, err := parseAction(ctx, args)
	if err != nil {
		return "", nil, err
	}
	return perform(ctx, d, a)
}

type fakeDesktop struct {
	target       target
	frames       int
	inputCount   int
	from, to     image.Point
	controlPoint image.Point
	interfere    *image.Point
}

func (d *fakeDesktop) windows() (any, error)        { return []string{"Notes"}, nil }
func (d *fakeDesktop) controls(target) (any, error) { return []string{"Save"}, nil }
func (d *fakeDesktop) resolve(selector string, focus bool) (target, error) {
	if selector != "Notes" && selector != "" {
		return target{}, errors.New("window lost")
	}
	return d.target, nil
}
func (d *fakeDesktop) cursor() (image.Point, error) { return d.from, nil }
func (d *fakeDesktop) input(_ context.Context, _ target, a action, p, q image.Point) (image.Point, error) {
	d.inputCount++
	if a.Ref != "" {
		p = d.controlPoint
	}
	d.from, d.to = p, q
	return p, nil
}
func (d *fakeDesktop) capture(_ target, r image.Rectangle) (*image.RGBA, error) {
	if d.inputCount > 0 && d.interfere != nil {
		d.from = *d.interfere
		d.interfere = nil
	}
	img := image.NewRGBA(image.Rectangle{Max: r.Size()})
	img.Pix[0] = byte(d.inputCount)
	d.frames++
	return img, nil
}

func TestDesktopFrame(t *testing.T) {
	d := &fakeDesktop{target: target{bounds: image.Rect(-1920, 40, 1920, 2200)}}
	header, data, err := run(t.Context(), d, `{"action":"drag","window":"Notes","region":{"x":800,"y":450,"width":200,"height":100},"x":0,"y":0,"to_x":479,"to_y":239}`)
	var m frame
	if err != nil || json.Unmarshal([]byte(header), &m) != nil || !m.Changed || d.frames != 3 || d.from != image.Pt(0, 1120) || d.to != image.Pt(479, 1359) {
		t.Fatalf("%v %s %+v", err, header, d)
	}
	c, err := jpeg.DecodeConfig(bytes.NewReader(data))
	if err != nil || c.Width != 480 || c.Height != 240 {
		t.Fatal(c, err)
	}
}

func TestRejectBeforeInput(t *testing.T) {
	d := &fakeDesktop{target: target{bounds: image.Rect(0, 0, 1280, 720)}}
	for _, args := range []string{
		`{"action":"click","x":1}`, `{"action":"click","x":1,"y":720}`,
		`{"action":"click","x":1,"y":1,"window":"Gone"}`,
		`{"action":"click","x":1,"y":1,"window":null}`,
		`{"action":"click","x":1,"y":1,"region":null}`,
		`{"action":"type","text":"ok","window":""}`,
		`{"action":"key","key":"enter","ref":"missing"}`,
		`{"action":"click","x":1,"y":1,"region":{"x":1270,"y":10,"width":20,"height":1}}`,
		`{"action":"drag","x":1,"y":1,"to_x":2}`, `{"action":"scroll","steps":21,"x":1,"y":1}`,
		`{"action":"key","key":""}`, `{"action":"type","text":"\n"}`, `{"action":"unknown"}`,
	} {
		if _, _, err := run(t.Context(), d, args); err == nil {
			t.Errorf("accepted %s", args)
		}
	}
	if d.inputCount != 0 || d.frames != 0 {
		t.Fatal("used desktop on invalid request")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, _, err := run(ctx, d, `{"action":"screenshot"}`); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func TestExclusiveLease(t *testing.T) {
	ctx, release, err := Acquire(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	if _, _, err := Acquire(ctx); err != nil {
		t.Fatal(err)
	}
	if _, _, err := Acquire(t.Context()); err == nil {
		t.Fatal("second session interleaved")
	}
	d := &fakeDesktop{target: target{bounds: image.Rect(0, 0, 320, 200)}}
	if _, _, err := run(ctx, d, `{"action":"screenshot"}`); err != nil {
		t.Fatal(err)
	}
	d.from = image.Pt(4, 5)
	if _, _, err := run(ctx, d, `{"action":"click","x":2,"y":3}`); err == nil || d.inputCount != 0 {
		t.Fatal("input continued after pointer takeover")
	}
}

func TestLeaseBaselineStartsWithWindowInspection(t *testing.T) {
	ctx, release, err := Acquire(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	d := &fakeDesktop{target: target{bounds: image.Rect(0, 0, 320, 200)}}
	if _, _, err := run(ctx, d, `{"action":"windows"}`); err != nil {
		t.Fatal(err)
	}
	d.from = image.Pt(9, 8)
	if _, _, err := run(ctx, d, `{"action":"click","x":2,"y":3}`); err == nil || d.inputCount != 0 {
		t.Fatal("input continued after pointer takeover following window inspection")
	}
}

func TestRefClickLeaseKeepsResolvedPoint(t *testing.T) {
	ctx, release, err := Acquire(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	d := &fakeDesktop{target: target{bounds: image.Rect(0, 0, 320, 200)}, controlPoint: image.Pt(10, 11)}
	if _, _, err := run(ctx, d, `{"action":"screenshot"}`); err != nil {
		t.Fatal(err)
	}
	interference := image.Pt(30, 31)
	d.interfere = &interference
	if _, _, err := run(ctx, d, `{"action":"click","window":"Notes","ref":"save"}`); err != nil {
		t.Fatal(err)
	}
	inputs := d.inputCount
	if _, _, err := run(ctx, d, `{"action":"click","x":2,"y":3}`); err == nil || d.inputCount != inputs {
		t.Fatal("ref click accepted pointer interference during the frame wait")
	}
	d.from = d.controlPoint
	if _, _, err := run(ctx, d, `{"action":"screenshot"}`); err != nil {
		t.Fatalf("resolved control position rejected: %v", err)
	}
}

func TestFrameMetadataPixelCenterRoundTrip(t *testing.T) {
	for _, bounds := range []image.Rectangle{image.Rect(0, 0, 1920, 1080), image.Rect(-800, 40, 900, 1740)} {
		s := size(bounds)
		for x := range s.X {
			y := x % s.Y
			p, err := point(bounds, &x, &y)
			if err != nil || framePoint(bounds, s, p) != image.Pt(x, y) {
				t.Fatalf("frame (%d,%d) failed round trip through %v: %v", x, y, p, err)
			}
		}
	}
}

type consentDesktop struct{ fakeDesktop }

func (*consentDesktop) singleCapture()    {}
func (*consentDesktop) untrackedPointer() {}
func TestConsentCaptureDoesNotPoll(t *testing.T) {
	d := &consentDesktop{fakeDesktop{target: target{bounds: image.Rect(0, 0, 320, 200)}}}
	header, _, err := run(t.Context(), d, `{"action":"click","x":3,"y":4}`)
	var m frame
	if err != nil || json.Unmarshal([]byte(header), &m) != nil || d.frames != 2 || !m.Changed || m.X != -1 || m.Y != -1 {
		t.Fatalf("frames=%d header=%s err=%v", d.frames, header, err)
	}
}

func TestNestedLeaseCleanup(t *testing.T) {
	ctx, release, err := Acquire(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	l := ctx.Value(leaseKey{}).(*lease)
	closed := 0
	l.platform = &fakeDesktop{}
	l.cleanup = func() { closed++ }
	_, nestedRelease, err := Acquire(ctx)
	if err != nil {
		release()
		t.Fatal(err)
	}
	nestedRelease()
	if closed != 0 {
		t.Error("nested action closed the shared connection")
	}
	release()
	if closed != 1 {
		t.Fatalf("connection closed %d times", closed)
	}
}
