//go:build computeruse && linux && !android

package computeruse

import (
	"bufio"
	"image"
	"image/color"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jezek/xgb"
	"github.com/jezek/xgb/xproto"

	"github.com/EvilFreelancer/coddy-agent/internal/platform"
)

func TestXorgLocalDisplay(t *testing.T) {
	for _, tc := range []struct {
		name string
		ok   bool
	}{
		{":0", true}, {"unix:12.1", true}, {"", false}, {":0.", false},
		{"localhost:10.0", false}, {":nested:0", false}, {"unix:remote:0", false}, {"tcp/:0", false},
	} {
		if got := xorgLocalDisplay(tc.name); got != tc.ok {
			t.Errorf("xorgLocalDisplay(%q) = %t, want %t", tc.name, got, tc.ok)
		}
	}
}

func TestXorgDecodePixels(t *testing.T) {
	for _, tc := range []struct {
		name          string
		layout        xorgPixelLayout
		data          []byte
		width, height int
	}{
		{"little-endian XRGB8888", xorgPixelLayout{32, 32, false, 0xff0000, 0xff00, 0xff}, []byte{0x30, 0x20, 0x10, 0, 0x30, 0x20, 0x10, 0}, 1, 2},
		{"big-endian RGB888 with row padding", xorgPixelLayout{24, 32, true, 0xff0000, 0xff00, 0xff}, []byte{0x10, 0x20, 0x30, 0xff, 0x10, 0x20, 0x30, 0xff}, 1, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bounds := image.Rect(10, 20, 10+tc.width, 20+tc.height)
			img, err := tc.layout.decode(bounds, tc.data)
			if err != nil {
				t.Fatal(err)
			}
			if img.Bounds() != bounds || img.RGBAAt(10, 21) != (color.RGBA{0x10, 0x20, 0x30, 0xff}) {
				t.Fatalf("bad screenshot bounds %v or pixel %v", img.Bounds(), img.RGBAAt(10, 21))
			}
			if _, err := tc.layout.decode(bounds, tc.data[:len(tc.data)-1]); err == nil {
				t.Fatal("accepted truncated screenshot")
			}
		})
	}
}

func TestXorgKeyboardMapping(t *testing.T) {
	m := xorgKeymap{min: 8, stride: 4, syms: []xproto.Keysym{'a', 'A', 'b', 'B', '1', '!', 0, 0}}
	for _, tc := range []struct {
		sym     xproto.Keysym
		code    byte
		shifted bool
	}{
		{'a', 8, false}, {'A', 8, true}, {'!', 9, true}, {'B', 0, false},
	} {
		if code, shifted := m.lookup(tc.sym); code != tc.code || shifted != tc.shifted {
			t.Errorf("lookup(%#x) = %d, %t; want %d, %t", tc.sym, code, shifted, tc.code, tc.shifted)
		}
	}
}

func TestXorgTextChords(t *testing.T) {
	m := xorgKeymap{min: 8, stride: 2, syms: []xproto.Keysym{'a', 'A', 0xffe1, 0}}
	chords := m.textChords("aA")
	if len(chords) != 2 || !slices.Equal(chords[0], []byte{8}) || !slices.Equal(chords[1], []byte{9, 8}) {
		t.Fatalf("ASCII chords = %v", chords)
	}
	for _, text := range []string{"a世界", "a🙂", "aЯ", "ab"} {
		if got := m.textChords(text); got != nil {
			t.Errorf("textChords(%q) = %v; want fallback for the entire string", text, got)
		}
	}
}

func startXorgTestDisplay(t *testing.T) string {
	t.Helper()
	bin, err := exec.LookPath("Xvfb")
	if err != nil {
		t.Skip("Xvfb is not installed")
	}
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = r.Close() })
	cmd := exec.CommandContext(t.Context(), bin, "-displayfd", "3", "-screen", "0", "320x240x24", "-nolisten", "tcp", "-noreset")
	cmd.ExtraFiles = []*os.File{w}
	platform.AdaptCommand(cmd)
	err = cmd.Start()
	_ = w.Close()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	})
	ready := make(chan string, 1)
	go func() {
		line, _ := bufio.NewReader(r).ReadString('\n')
		ready <- strings.TrimSpace(line)
	}()
	select {
	case display := <-ready:
		if n, err := strconv.Atoi(display); err != nil || n < 0 {
			t.Fatalf("Xvfb did not report a private display number: %q", display)
		}
		return ":" + display
	case <-time.After(15 * time.Second):
		t.Fatal("Xvfb did not report a private display within 15s")
		return ""
	}
}

func TestXorgPrivateDisplay(t *testing.T) {
	display := startXorgTestDisplay(t)
	t.Setenv("DISPLAY", display)
	t.Setenv("XAUTHORITY", filepath.Join(t.TempDir(), "Xauthority"))
	t.Setenv("XDG_SESSION_TYPE", "x11")
	t.Setenv("WAYLAND_DISPLAY", "")
	c, err := xgb.NewConnDisplay(display)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.Close)
	screen := xproto.Setup(c).DefaultScreen(c)
	win, err := xproto.NewWindowId(c)
	if err != nil {
		t.Fatal(err)
	}
	for _, cookie := range []interface{ Check() error }{
		xproto.CreateWindowChecked(c, screen.RootDepth, win, screen.Root, 20, 30, 90, 50, 0, xproto.WindowClassInputOutput, screen.RootVisual, xproto.CwBackPixel|xproto.CwEventMask, []uint32{0x102030, xproto.EventMaskButtonPress | xproto.EventMaskButtonRelease | xproto.EventMaskKeyPress}),
		xproto.MapWindowChecked(c, win),
		xproto.SetInputFocusChecked(c, xproto.InputFocusParent, win, xproto.TimeCurrentTime),
	} {
		if err := cookie.Check(); err != nil {
			t.Fatal(err)
		}
	}
	d, closeDriver, err := openXorg(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(closeDriver)
	target, err := d.resolve("", false)
	if err != nil || target.bounds != image.Rect(0, 0, 320, 240) {
		t.Fatalf("root target: %+v, %v", target, err)
	}
	if _, err := d.resolve("a window", false); err == nil {
		t.Fatal("window selector fell back to the root")
	}
	img, err := d.capture(target, image.Rect(28, 38, 35, 44))
	if err != nil {
		t.Fatal(err)
	}
	if got := img.RGBAAt(28, 38); got != (color.RGBA{0x10, 0x20, 0x30, 0xff}) {
		t.Fatalf("wrong root pixel: %v", got)
	}
	from, to := image.Pt(30, 40), image.Pt(48, 59)
	text := "aA!" + strings.Repeat("z", 16)
	for _, a := range []action{{Name: "click"}, {Name: "double_click"}, {Name: "right_click"}, {Name: "scroll", Steps: -2}, {Name: "drag"}, {Name: "type", Text: text}, {Name: "key", Key: "Ctrl+x"}} {
		if _, err := d.input(t.Context(), target, a, from, to); err != nil {
			t.Fatalf("%s: %v", a.Name, err)
		}
	}
	if now, err := d.cursor(); err != nil || now != to {
		t.Fatalf("cursor: %v, %v; want %v", now, err, to)
	}
	var pressed, released []xproto.Button
	var keyStates []uint16
	wantButtons := []xproto.Button{1, 1, 1, 3, 5, 5, 1}
	wantKeyPresses := len(text) + 2 + 2 // Two implicit Shift presses and the Ctrl+x chord.
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && (len(pressed) < len(wantButtons) || len(released) < len(wantButtons) || len(keyStates) < wantKeyPresses) {
		e, err := c.PollForEvent()
		if err != nil {
			t.Fatal(err)
		}
		switch e := e.(type) {
		case xproto.ButtonPressEvent:
			pressed = append(pressed, e.Detail)
		case xproto.ButtonReleaseEvent:
			released = append(released, e.Detail)
		case xproto.KeyPressEvent:
			keyStates = append(keyStates, e.State)
		case nil:
			time.Sleep(time.Millisecond)
		}
	}
	if !slices.Equal(pressed, wantButtons) || !slices.Equal(released, wantButtons) {
		t.Fatalf("observed button presses %v and releases %v; want %v for both", pressed, released, wantButtons)
	}
	if len(keyStates) != wantKeyPresses || keyStates[2]&xproto.ModMaskShift == 0 || keyStates[4]&xproto.ModMaskShift == 0 || keyStates[wantKeyPresses-1]&xproto.ModMaskControl == 0 {
		t.Fatalf("unexpected keyboard press states: %v", keyStates)
	}
}
