//go:build computeruse && darwin && !ios

package computeruse

import (
	"context"
	"errors"
	"image"
	"image/color"
	"reflect"
	"strings"
	"testing"
)

type fakeMacEvent struct {
	kind      string
	mouseKind uint32
	flags     uint64
	clicks    int64
	point     cgPoint
	button    uint32
	steps     int32
	code      uint16
	down      bool
	text      string
}

type fakeMacSystem struct {
	trusted     bool
	screen      bool
	trustedErr  error
	screenErr   error
	displayList []macDisplay
	displaysErr error
	cursorPoint cgPoint
	image       macImage
	imageErr    error
	events      []fakeMacEvent
	captures    []cgRect
}

func (f *fakeMacSystem) accessibilityTrusted() (bool, error) { return f.trusted, f.trustedErr }
func (f *fakeMacSystem) screenCaptureAllowed() (bool, error) { return f.screen, f.screenErr }
func (f *fakeMacSystem) displays() ([]macDisplay, error) {
	return append([]macDisplay(nil), f.displayList...), f.displaysErr
}
func (f *fakeMacSystem) cursor() (cgPoint, error) { return f.cursorPoint, nil }
func (f *fakeMacSystem) mouse(kind uint32, p cgPoint, button uint32, clicks int64) error {
	f.events = append(f.events, fakeMacEvent{kind: "mouse", mouseKind: kind, point: p, button: button, clicks: clicks})
	return nil
}
func (f *fakeMacSystem) scroll(steps int32) error {
	f.events = append(f.events, fakeMacEvent{kind: "scroll", steps: steps})
	return nil
}
func (f *fakeMacSystem) key(code uint16, down bool, flags uint64) error {
	f.events = append(f.events, fakeMacEvent{kind: "key", code: code, down: down, flags: flags})
	return nil
}
func (f *fakeMacSystem) unicode(text string) error {
	f.events = append(f.events, fakeMacEvent{kind: "text", text: text})
	return nil
}
func (f *fakeMacSystem) capture(r cgRect) (macImage, error) {
	f.captures = append(f.captures, r)
	return f.image, f.imageErr
}

func fakeMac() *fakeMacSystem {
	return &fakeMacSystem{
		trusted: true,
		screen:  true,
		displayList: []macDisplay{{
			id: 1, bounds: image.Rect(0, 0, 1440, 900), scaleX: 2, scaleY: 2,
		}},
		cursorPoint: cgPoint{X: 10, Y: 10},
		image: macImage{
			width: 4, height: 2, bytesPerRow: 16, bitsPerPixel: 32,
			bitmapInfo: macAlphaPremultipliedFirst | macByteOrder32Little,
			data: []byte{
				0x30, 0x20, 0x10, 0xff, 0x33, 0x22, 0x11, 0xff, 0x36, 0x24, 0x12, 0xff, 0x39, 0x26, 0x13, 0xff,
				0x30, 0x20, 0x10, 0xff, 0x33, 0x22, 0x11, 0xff, 0x36, 0x24, 0x12, 0xff, 0x39, 0x26, 0x13, 0xff,
			},
		},
	}
}

// This test deliberately stops after dlopen and symbol resolution. It verifies
// the CI image carries every framework entry point without asking TCC, reading
// display state, capturing pixels, or posting events to a real desktop.
func TestMacSystemFrameworksLoad(t *testing.T) {
	sys, closeSystem, err := openMacSystem()
	if err != nil {
		t.Fatal(err)
	}
	if sys == nil {
		t.Fatal("openMacSystem returned no backend")
	}
	closeSystem()
}

func TestMacConsentFailsClosed(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct {
		name       string
		trusted    bool
		screen     bool
		trustedErr error
		screenErr  error
	}{
		{"accessibility denied", false, true, nil, nil},
		{"accessibility unavailable", true, true, errors.New("no symbol"), nil},
		{"screen denied", true, false, nil, nil},
		{"screen unavailable", true, true, nil, errors.New("no symbol")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sys := fakeMac()
			sys.trusted, sys.screen = tc.trusted, tc.screen
			sys.trustedErr, sys.screenErr = tc.trustedErr, tc.screenErr
			d, err := startMac(ctx, sys)
			if err != nil {
				t.Fatal(err)
			}
			target := target{bounds: d.bounds}
			if tc.trustedErr != nil || !tc.trusted {
				if _, err = d.input(ctx, target, action{Name: "move"}, image.Pt(1, 1), image.Point{}); err == nil {
					t.Fatal("input ran without accessibility consent")
				}
			} else if _, err = d.input(ctx, target, action{Name: "move"}, image.Pt(1, 1), image.Point{}); err != nil {
				t.Fatalf("input with consent: %v", err)
			}
			if tc.screenErr != nil || !tc.screen {
				if _, err = d.capture(target, image.Rect(0, 0, 1, 1)); err == nil {
					t.Fatal("capture ran without screen recording consent")
				}
			} else if _, err = d.capture(target, image.Rect(0, 0, 1, 1)); err != nil {
				t.Fatalf("capture with consent: %v", err)
			}
		})
	}
}

func TestMacPrimaryDisplayAndRetinaLogicalCoordinates(t *testing.T) {
	sys := fakeMac()
	d, err := startMac(context.Background(), sys)
	if err != nil {
		t.Fatal(err)
	}
	if want := image.Rect(0, 0, 1440, 900); d.bounds != want {
		t.Fatalf("logical desktop bounds %v, want %v", d.bounds, want)
	}
	if d.bounds.Dx() == 2880 {
		t.Fatal("Retina pixel width leaked into the input coordinate space")
	}
	target := target{bounds: d.bounds}
	from := image.Pt(100, 20)
	if _, err = d.input(context.Background(), target, action{Name: "move"}, from, image.Point{}); err != nil {
		t.Fatal(err)
	}
	if len(sys.events) != 1 || sys.events[0].point.X != 100 || sys.events[0].point.Y != 20 {
		t.Fatalf("move events %#v", sys.events)
	}
	if _, err = d.capture(target, image.Rect(20, 10, 100, 80)); err != nil {
		t.Fatal(err)
	}
	if len(sys.captures) != 1 || sys.captures[0].Origin.X != 20 || sys.captures[0].Origin.Y != 10 || sys.captures[0].Size.Width != 80 || sys.captures[0].Size.Height != 70 {
		t.Fatalf("capture rectangle %#v is not in logical points", sys.captures)
	}
}

func TestMacRejectsMultipleDisplays(t *testing.T) {
	sys := fakeMac()
	sys.displayList = append(sys.displayList, macDisplay{id: 2, bounds: image.Rect(1440, 0, 2880, 900), scaleX: 1, scaleY: 1})
	if _, err := startMac(context.Background(), sys); err == nil {
		t.Fatal("accepted more than the primary display")
	}
}

func TestMacGeometryChangeFailsClosed(t *testing.T) {
	sys := fakeMac()
	d, err := startMac(context.Background(), sys)
	if err != nil {
		t.Fatal(err)
	}
	sys.displayList[0].scaleX = 1
	target := target{bounds: d.bounds}
	if _, err = d.input(context.Background(), target, action{Name: "move"}, image.Pt(1, 1), image.Point{}); err == nil {
		t.Fatal("input continued after a display geometry change")
	}
	if _, err = d.capture(target, image.Rect(0, 0, 1, 1)); err == nil {
		t.Fatal("capture continued after a display geometry change")
	}
}

func TestMacInputSequencesAndUnicode(t *testing.T) {
	sys := fakeMac()
	d, err := startMac(context.Background(), sys)
	if err != nil {
		t.Fatal(err)
	}
	target := target{bounds: d.bounds}
	if _, err = d.input(context.Background(), target, action{Name: "type", Text: "é🙂"}, image.Point{}, image.Point{}); err != nil {
		t.Fatal(err)
	}
	var typed []string
	for _, event := range sys.events {
		if event.kind == "text" {
			typed = append(typed, event.text)
		}
	}
	if strings.Join(typed, "") != "é🙂" {
		t.Fatalf("typed chunks %q", typed)
	}

	sys.events = nil
	if _, err = d.input(context.Background(), target, action{Name: "key", Key: "ctrl+shift+a"}, image.Point{}, image.Point{}); err != nil {
		t.Fatal(err)
	}
	var got []uint16
	var states []bool
	for _, event := range sys.events {
		got = append(got, event.code)
		states = append(states, event.down)
	}
	if !reflect.DeepEqual(got, []uint16{59, 56, 0, 0, 56, 59}) || !reflect.DeepEqual(states, []bool{true, true, true, false, false, false}) {
		t.Fatalf("key chord events %#v", sys.events)
	}

	sys.events = nil
	if _, err = d.input(context.Background(), target, action{Name: "drag"}, image.Pt(10, 10), image.Pt(30, 30)); err != nil {
		t.Fatal(err)
	}
	var kinds []uint32
	for _, event := range sys.events {
		kinds = append(kinds, event.mouseKind)
	}
	if !reflect.DeepEqual(kinds, []uint32{macEventMouseMoved, macEventLeftMouseDown, macEventLeftMouseDragged, macEventLeftMouseUp}) {
		t.Fatalf("drag events %#v", sys.events)
	}
}

func TestMacPixelDecoding(t *testing.T) {
	img, err := fakeMac().image.decode()
	if err != nil {
		t.Fatal(err)
	}
	if img.Bounds() != image.Rect(0, 0, 4, 2) {
		t.Fatalf("bounds %v", img.Bounds())
	}
	if got, want := img.RGBAAt(0, 0), (color.RGBA{0x10, 0x20, 0x30, 0xff}); got != want {
		t.Fatalf("pixel %v, want %v", got, want)
	}
	bad := fakeMac().image
	bad.data = bad.data[:len(bad.data)-1]
	if _, err = bad.decode(); err == nil {
		t.Fatal("accepted truncated pixels")
	}
	bad = fakeMac().image
	bad.bitsPerPixel = 24
	if _, err = bad.decode(); err == nil {
		t.Fatal("accepted an unsupported pixel layout")
	}
}

func TestMacRejectsInvalidTopology(t *testing.T) {
	for _, displays := range [][]macDisplay{
		nil,
		{{id: 1, bounds: image.Rect(0, 0, 0, 10), scaleX: 1, scaleY: 1}},
		{{id: 1, bounds: image.Rect(0, 0, 10, 10), scaleX: 0, scaleY: 1}},
	} {
		if _, err := startMac(context.Background(), &fakeMacSystem{trusted: true, screen: true, displayList: displays}); err == nil {
			t.Fatalf("accepted displays %#v", displays)
		}
	}
}

func TestMacKeyMap(t *testing.T) {
	for _, tc := range []struct {
		chord string
		codes []uint16
		ok    bool
	}{
		{"ctrl+a", []uint16{59, 0}, true},
		{"cmd+shift+left", []uint16{55, 56, 123}, true},
		{"enter", []uint16{36}, true},
		{"f12", []uint16{111}, true},
		{"notakey", nil, false},
	} {
		codes, err := macKeyChord(tc.chord)
		if (err == nil) != tc.ok {
			t.Fatalf("macKeyChord(%q) error %v", tc.chord, err)
		}
		if err == nil && !reflect.DeepEqual(codes, tc.codes) {
			t.Fatalf("macKeyChord(%q) = %v, want %v", tc.chord, codes, tc.codes)
		}
	}
}

func TestMacChordFlagsAndDoubleClick(t *testing.T) {
	sys := fakeMac()
	d, err := startMac(t.Context(), sys)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = d.input(t.Context(), target{}, action{Name: "key", Key: "cmd+a"}, image.Point{}, image.Point{}); err != nil {
		t.Fatal(err)
	}
	if len(sys.events) != 4 || sys.events[1].flags != 1<<20 || sys.events[2].flags != 1<<20 || sys.events[3].flags != 0 {
		t.Fatalf("command events: %+v", sys.events)
	}
	sys.events = nil
	if _, err = d.input(t.Context(), target{}, action{Name: "double_click"}, image.Pt(1, 1), image.Point{}); err != nil {
		t.Fatal(err)
	}
	if len(sys.events) != 5 || sys.events[1].clicks != 1 || sys.events[3].clicks != 2 || sys.events[4].clicks != 2 {
		t.Fatalf("click events: %+v", sys.events)
	}
}
