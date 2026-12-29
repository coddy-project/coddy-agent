//go:build computeruse && linux && !android

package computeruse

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"image"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/godbus/dbus/v5"
)

type fakeWayland struct {
	deny    string
	devices uint32
	broken  bool
	result  portalOptions
	methods []string
	events  [][]any
	failAt  int
	closed  atomic.Int32
}

func (f *fakeWayland) close() { f.closed.Add(1) }

func (f *fakeWayland) request(_ context.Context, method string, opts portalOptions, args ...any) (portalOptions, error) {
	want := map[string]string{remoteDesktop + "CreateSession": "a{sv}", remoteDesktop + "SelectDevices": "oa{sv}", screenCast + "SelectSources": "oa{sv}", remoteDesktop + "Start": "osa{sv}", screenCast + "CreateSession": "a{sv}", screenCast + "Start": "osa{sv}"}
	if dbus.SignatureOf(append(args, opts)...).String() != want[method] {
		return nil, errors.New("incorrect request signature")
	}
	f.methods = append(f.methods, method)
	if method == f.deny {
		return nil, errors.New("denied")
	}
	switch method {
	case remoteDesktop + "SelectDevices":
		f.devices, _ = opts["types"].Value().(uint32)
	case remoteDesktop + "CreateSession", screenCast + "CreateSession":
		return portalOptions{"session_handle": dbus.MakeVariant("/test/session")}, nil
	case remoteDesktop + "Start", screenCast + "Start":
		return f.result, nil
	}
	return nil, nil
}

func (f *fakeWayland) notify(_ context.Context, session dbus.ObjectPath, method string, args ...any) error {
	want := map[string]string{"NotifyPointerMotionAbsolute": "oa{sv}udd", "NotifyPointerButton": "oa{sv}iu", "NotifyKeyboardKeysym": "oa{sv}iu", "NotifyKeyboardKeycode": "oa{sv}iu", "NotifyPointerAxisDiscrete": "oa{sv}ui"}
	if dbus.SignatureOf(append([]any{session, portalOptions{}}, args...)...).String() != want[method] {
		return errors.New("incorrect input signature")
	}
	f.events = append(f.events, append([]any{method}, args...))
	if len(f.events) == f.failAt {
		return errors.New("failed")
	}
	return nil
}

// Use real D-Bus encoding: godbus decodes nested structs differently from
// the Go structs supplied to MakeVariant.
func waylandGrant(t *testing.T, x int32, count int) portalOptions {
	t.Helper()
	type pair struct{ X, Y int32 }
	type stream struct {
		Node       uint32
		Properties portalOptions
	}
	streams := make([]stream, count)
	for i := range streams {
		streams[i] = stream{42, portalOptions{"position": dbus.MakeVariant(pair{x, 0}), "size": dbus.MakeVariant(pair{8, 6}), "source_type": dbus.MakeVariant(uint32(1))}}
	}
	result := portalOptions{"devices": dbus.MakeVariant(uint32(3)), "streams": dbus.MakeVariant(streams)}
	msg := dbus.Message{Type: dbus.TypeSignal, Headers: map[dbus.HeaderField]dbus.Variant{
		dbus.FieldPath:      dbus.MakeVariant(dbus.ObjectPath("/test/request")),
		dbus.FieldInterface: dbus.MakeVariant("org.freedesktop.portal.Request"),
		dbus.FieldMember:    dbus.MakeVariant("Response"),
		dbus.FieldSignature: dbus.MakeVariant(dbus.ParseSignatureMust("ua{sv}")),
	}, Body: []any{uint32(0), result}}
	var buf bytes.Buffer
	if err := msg.EncodeTo(&buf, binary.LittleEndian); err != nil {
		t.Fatal(err)
	}
	reply, err := dbus.DecodeMessage(&buf)
	if err != nil {
		t.Fatal(err)
	}
	grant, err := portalResult(reply.Body)
	if err != nil {
		t.Fatal(err)
	}
	return grant
}

func TestWaylandConsentAndGeometry(t *testing.T) {
	for _, deny := range []string{remoteDesktop + "CreateSession", remoteDesktop + "SelectDevices", screenCast + "SelectSources", remoteDesktop + "Start"} {
		f := &fakeWayland{deny: deny, result: waylandGrant(t, 0, 1)}
		if _, _, err := attachWayland(t.Context(), nil, f); err == nil || f.closed.Load() != 1 || f.methods[len(f.methods)-1] != deny {
			t.Fatalf("continued after %s: %v", deny, f.methods)
		}
	}
	for _, result := range []portalOptions{nil, waylandGrant(t, 0, 2), waylandGrant(t, 0, 0)} {
		if _, err := startWayland(t.Context(), &fakeWayland{result: result}); err == nil {
			t.Fatalf("accepted %v", result)
		}
	}
}

func (f *fakeWayland) openFrames(context.Context, dbus.ObjectPath, uint32, image.Point) (waylandFrames, error) {
	return f, nil
}
func (*fakeWayland) stop() {}
func (f *fakeWayland) frame(context.Context) (*image.RGBA, error) {
	if f.broken {
		return nil, errors.New("frame unavailable")
	}
	return image.NewRGBA(image.Rect(0, 0, 8, 6)), nil
}

func TestWaylandFrameAndInput(t *testing.T) {
	f := &fakeWayland{result: waylandGrant(t, 0, 1)}
	d, err := startWayland(t.Context(), f)
	if err != nil {
		t.Fatal(err)
	}
	window := target{bounds: image.Rect(0, 0, 8, 6)}
	img, err := d.capture(window, image.Rect(1, 1, 4, 3))
	if err != nil || img.Bounds().Size() != image.Pt(3, 2) {
		t.Fatalf("capture: %v", err)
	}
	p := image.Pt(3, 2)
	end, err := d.input(t.Context(), window, action{Name: "click"}, p, image.Point{})
	if err != nil || end != p {
		t.Fatalf("click: %v %v", end, err)
	}
	want := [][]any{{"NotifyPointerMotionAbsolute", uint32(42), float64(3), float64(2)}, {"NotifyPointerButton", int32(272), uint32(1)}, {"NotifyPointerButton", int32(272), uint32(0)}}
	if !reflect.DeepEqual(f.events, want) {
		t.Fatalf("events: %v", f.events)
	}
	if _, err := d.input(t.Context(), window, action{Name: "scroll", Steps: 2}, p, image.Point{}); err != nil || !reflect.DeepEqual(f.events[len(f.events)-1], []any{"NotifyPointerAxisDiscrete", uint32(0), int32(-2)}) {
		t.Fatalf("scroll: %v %v", f.events, err)
	}
	f.events = nil
	for _, chord := range []string{"Ctrl+Control+a", "a+A", "Ctrl+Shift+Alt+Super+a", "Ctrl+invalid"} {
		if _, err := d.input(t.Context(), window, action{Name: "key", Key: chord}, image.Point{}, image.Point{}); err == nil || len(f.events) != 0 {
			t.Fatalf("invalid chord %q sent %v", chord, f.events)
		}
	}
	f.failAt = 2
	if _, err := d.input(t.Context(), window, action{Name: "key", Key: "Ctrl+a"}, image.Point{}, image.Point{}); err == nil || len(f.events) < 3 || !reflect.DeepEqual(f.events[len(f.events)-1], []any{"NotifyKeyboardKeycode", int32(29), uint32(0)}) {
		t.Fatalf("modifier cleanup: %v %v", f.events, err)
	}
}

func TestWaylandEditingShortcutsUsePhysicalKeys(t *testing.T) {
	f := &fakeWayland{result: waylandGrant(t, 0, 1)}
	d, err := startWayland(t.Context(), f)
	if err != nil {
		t.Fatal(err)
	}
	for _, chord := range []struct {
		name string
		code int32
	}{{"Ctrl+a", 30}, {"Control+C", 46}, {"Ctrl+v", 47}} {
		f.events = nil
		_, err := d.input(t.Context(), target{}, action{Name: "key", Key: chord.name}, image.Point{}, image.Point{})
		const method = "NotifyKeyboardKeycode"
		want := [][]any{{method, int32(29), uint32(1)}, {method, chord.code, uint32(1)}, {method, chord.code, uint32(0)}, {method, int32(29), uint32(0)}}
		if err != nil || !reflect.DeepEqual(f.events, want) {
			t.Errorf("%s: %v, %v", chord.name, f.events, err)
		}
	}
}

func TestWaylandPortalResponses(t *testing.T) {
	for _, body := range [][]any{nil, {uint32(0)}, {uint32(1), portalOptions{}}, {uint32(2), portalOptions{}}, {false, portalOptions{}}, {uint32(0), nil}} {
		if _, err := portalResult(body); err == nil {
			t.Fatalf("accepted %v", body)
		}
	}
	if _, err := portalResult([]any{uint32(0), portalOptions{}}); err != nil {
		t.Fatal(err)
	}
}

func TestWaylandRevocation(t *testing.T) {
	b := &portalBus{owner: ":1.2", session: "/test/session", signals: make(chan *dbus.Signal, 2)}
	b.signals <- &dbus.Signal{Sender: ":1.3", Path: b.session, Name: portalClosed}
	if err := b.checkSession(); err != nil {
		t.Fatal("wrong sender revoked session")
	}
	b.signals <- &dbus.Signal{Sender: b.owner, Path: b.session, Name: portalClosed}
	if err := b.notify(t.Context(), b.session, "NotifyPointerButton", int32(272), uint32(1)); !errors.Is(err, errPortalClosed) || !b.closed {
		t.Fatal("ignored portal revocation")
	}
}

func TestWaylandLeaseAndCaptureFailure(t *testing.T) {
	f := &fakeWayland{result: waylandGrant(t, 0, 1)}
	ctx, release, err := Acquire(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		release()
		if f.closed.Load() != 1 {
			t.Errorf("closed %d times", f.closed.Load())
		}
	}()
	l := ctx.Value(leaseKey{}).(*lease)
	first, done, err := attachWayland(ctx, l, f)
	if err != nil {
		t.Fatal(err)
	}
	done()
	d := first.(*waylandDriver)
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", "disabled")
	reused, closeDriver, err := openWayland(ctx)
	if err != nil || reused != d || len(f.methods) != 4 || f.closed.Load() != 0 {
		t.Fatalf("lease not reused: %v", err)
	}
	closeDriver()
	const click = `{"action":"click","x":1,"y":1}`
	f.broken = true
	if _, _, err := run(ctx, d, click); err == nil || len(f.events) != 0 {
		t.Fatal("input after frame failure")
	}
	f.broken = false
	d.bounds.Max.X++
	if _, _, err := run(ctx, d, click); err == nil || len(f.events) != 0 {
		t.Fatal("input with mismatched geometry")
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, _, err := openWayland(cancelled); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancel: %v", err)
	}
}

func TestWaylandOptionalPosition(t *testing.T) {
	grant := waylandGrant(t, 0, 1)
	props := grant["streams"].Value().([][]any)[0][1].(portalOptions)
	delete(props, "position")
	f := &fakeWayland{result: grant}
	if _, err := startWayland(t.Context(), f); err != nil {
		t.Fatalf("KDE omitted position: %v", err)
	}
	props["position"] = dbus.MakeVariant("invalid")
	if _, err := startWayland(t.Context(), f); err == nil {
		t.Fatal("accepted malformed position")
	}
}

func TestWaylandPortableText(t *testing.T) {
	f := &fakeWayland{result: waylandGrant(t, 0, 1)}
	d, err := startWayland(t.Context(), f)
	if err != nil {
		t.Fatal(err)
	}
	send := func(text string) error {
		_, err := d.input(t.Context(), target{}, action{Name: "type", Text: text}, image.Point{}, image.Point{})
		return err
	}
	for _, text := range []string{"", "а\n", "\x80", "字\u0085", strings.Repeat("字", 257)} {
		if send(text) == nil || len(f.events) != 0 {
			t.Fatalf("invalid input %q sent events", text)
		}
	}
	if err := send("Az!"); err != nil {
		t.Fatal(err)
	}
	var want [][]any
	for _, sym := range []int32{65, 122, 33} {
		for _, state := range []uint32{1, 0} {
			want = append(want, []any{"NotifyKeyboardKeysym", sym, state})
		}
	}
	if !reflect.DeepEqual(f.events, want) {
		t.Fatalf("key events: %v", f.events)
	}
	if err := send(strings.Repeat("a", 256)); err != nil {
		t.Fatal(err)
	}
}

func TestWaylandRequestedDevices(t *testing.T) {
	for _, mask := range []uint32{0, 1, 2, 3} {
		opts := DefaultOptions()
		opts.AllowKeyboard = mask&1 != 0
		opts.AllowMouse = mask&2 != 0
		f := &fakeWayland{result: waylandGrant(t, -10, 1)}
		f.result["devices"] = dbus.MakeVariant(mask)
		d, err := startWayland(context.WithValue(t.Context(), optionsKey{}, opts), f)
		if err != nil || f.devices != mask || mask == 0 && (len(f.methods) != 3 || f.methods[0] != screenCast+"CreateSession") {
			t.Fatalf("mask %d: %#v, %v", mask, f.methods, err)
		}
		for bit, a := range map[uint32]action{1: {Name: "key", Key: "a"}, 2: {Name: "move"}} {
			_, err = d.input(t.Context(), target{}, a, image.Point{}, image.Point{})
			if (err == nil) != (mask&bit != 0) {
				t.Fatalf("mask %d, %s: %v", mask, a.Name, err)
			}
		}
	}
}
func TestWaylandRelativeCoordinates(t *testing.T) {
	for _, pos := range [][2]int32{{-1920, 0}, {0, -1080}, {1920, 0}, {0, 1080}} {
		grant := waylandGrant(t, pos[0], 1)
		props := grant["streams"].Value().([][]any)[0][1].(portalOptions)
		props["position"] = dbus.MakeVariant(struct{ X, Y int32 }{pos[0], pos[1]})
		f := &fakeWayland{result: grant}
		d, err := startWayland(t.Context(), f)
		if err != nil {
			t.Fatal(err)
		}
		opts := DefaultOptions()
		opts.SettleTimeoutMS = 0
		x, y := 2, 1
		_, _, err = performConfigured(t.Context(), d, action{Name: "click", Region: &region{X: &x, Y: &y, Width: 5, Height: 4}, X: &x, Y: &y}, opts)
		if err != nil || len(f.events) != 3 || !reflect.DeepEqual(f.events[0], []any{"NotifyPointerMotionAbsolute", uint32(42), float64(4), float64(2)}) {
			t.Fatalf("%v: %v, %v", pos, f.events, err)
		}
	}
}
