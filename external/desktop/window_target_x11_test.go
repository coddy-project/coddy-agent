//go:build desktop && ((linux && !android) || freebsd)

package desktop

import (
	"os"
	"os/exec"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/EvilFreelancer/coddy-agent/external/desktop/shell"
	"github.com/jezek/xgb"
	"github.com/jezek/xgb/xproto"
)

func newX11TestConn(t *testing.T) *xgb.Conn {
	t.Helper()
	if _, err := exec.LookPath("Xvfb"); err != nil {
		t.Skip("Xvfb unavailable")
	}
	f, err := os.CreateTemp(t.TempDir(), "display")
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("Xvfb", "-displayfd", "3", "-screen", "0", "800x600x24")
	cmd.ExtraFiles = []*os.File{f}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait(); _ = f.Close() })
	var conn *xgb.Conn
	for i := 0; i < 100; i++ {
		b, _ := os.ReadFile(f.Name())
		if len(b) > 0 {
			conn, err = xgb.NewConnDisplay(":" + strings.TrimSpace(string(b)))
			if err == nil {
				break
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	if conn == nil {
		t.Fatal("Xvfb did not start")
	}
	t.Cleanup(conn.Close)
	return conn
}

func TestTargetWindowBinding(t *testing.T) {
	conn := newX11TestConn(t)
	root := xproto.Setup(conn).DefaultScreen(conn).Root
	c := &x11Control{conn: conn, root: root, pid: os.Getpid()}
	atom := func(s string) xproto.Atom {
		a, e := c.atom(s)
		if e != nil {
			t.Fatal(e)
		}
		return a
	}
	makeWindow := func(title string) xproto.Window {
		w, e := xproto.NewWindowId(conn)
		if e != nil {
			t.Fatal(e)
		}
		if e = xproto.CreateWindowChecked(conn, 0, w, root, 0, 0, 200, 200, 0, xproto.WindowClassInputOutput, 0, 0, nil).Check(); e != nil {
			t.Fatal(e)
		}
		p := make([]byte, 4)
		xgb.Put32(p, uint32(os.Getpid()))
		if e = xproto.ChangePropertyChecked(conn, xproto.PropModeReplace, w, atom("_NET_WM_PID"), xproto.AtomCardinal, 32, 1, p).Check(); e != nil {
			t.Fatal(e)
		}
		if e = xproto.ChangePropertyChecked(conn, xproto.PropModeReplace, w, atom("_NET_WM_NAME"), atom("UTF8_STRING"), 8, uint32(len(title)), []byte(title)).Check(); e != nil {
			t.Fatal(e)
		}
		return w
	}
	id := "0123456789abcdef0123456789abcdef"
	main := makeWindow("main")
	extra := makeWindow("Coddy-" + id)
	list := make([]byte, 8)
	xgb.Put32(list, uint32(main))
	xgb.Put32(list[4:], uint32(extra))
	if err := xproto.ChangePropertyChecked(conn, xproto.PropModeReplace, root, atom("_NET_CLIENT_LIST"), xproto.AtomWindow, 32, 2, list).Check(); err != nil {
		t.Fatal(err)
	}
	if w, e := c.window(); e != nil || w != main {
		t.Fatalf("main: %v %v", w, e)
	}
	if c.TargetWindow(id, false) != nil {
		t.Fatal("POST lookup bound an unbound target")
	}
	var wg sync.WaitGroup
	results := make([]*shell.WindowTarget, 8)
	for i := range results {
		wg.Add(1)
		go func() { defer wg.Done(); results[i] = c.TargetWindow(id, true) }()
	}
	wg.Wait()
	target := results[0]
	if target == nil || !target.Supported() {
		t.Fatal("target not bound")
	}
	for _, result := range results {
		if result != target {
			t.Fatal("concurrent binding created multiple controls")
		}
	}
	if err := xproto.ChangePropertyChecked(conn, xproto.PropModeReplace, extra, atom("_NET_WM_NAME"), atom("UTF8_STRING"), 8, 5, []byte("other")).Check(); err != nil {
		t.Fatal(err)
	}
	if c.TargetWindow(id, true) != target {
		t.Fatal("binding lost after title restored")
	}
	// A strip reload must not map an already undecorated window again.
	if err := target.Undecorate(); err != nil {
		t.Fatal(err)
	}
	if err := xproto.UnmapWindowChecked(conn, extra).Check(); err != nil {
		t.Fatal(err)
	}
	if err := target.Undecorate(); err != nil {
		t.Fatal(err)
	}
	if attrs, err := xproto.GetWindowAttributes(conn, extra).Reply(); err != nil || attrs.MapState != xproto.MapStateUnmapped {
		t.Fatal("reapplied the same frame and remapped the popup")
	}
	if err := target.Promote(); err != nil {
		t.Fatal(err)
	}
	if w, e := c.window(); e != nil || w != extra || c.TargetWindow(id, false) != nil {
		t.Fatal("the old popup id must stop addressing the new main window")
	}
	if target.Promote() == nil {
		t.Fatal("repeating a handoff would close the new main window")
	}
	if err := xproto.DestroyWindowChecked(conn, main).Check(); err != nil {
		t.Fatal(err)
	}
	if got, err := c.window(); err != nil || got != extra {
		t.Fatal("closing the source broke the new main window")
	}
	for _, invalid := range []string{"", strings.ToUpper(id), id + "0", "../../invalid"} {
		if c.TargetWindow(invalid, true) != nil {
			t.Fatalf("invalid target %q accepted", invalid)
		}
	}
	if err := xproto.DestroyWindowChecked(conn, extra).Check(); err != nil {
		t.Fatal(err)
	}
	if _, err := c.window(); err == nil {
		t.Fatal("closed main window retained")
	}
	h := NewWindowHandle()
	h.Attach(c)
	settings := LoadSettings(t.TempDir(), nil)
	settings.bind(h, nil)
	next := settings.Settings()
	next.Framed = !next.Framed
	if err := settings.SetSettings(next); err != nil {
		t.Fatalf("save frame after closing main: %v", err)
	}
	if settings.Settings().Framed != next.Framed {
		t.Fatal("frame setting was not saved")
	}
	// Chrome may recycle the XID before the launcher notices the old popup closed.
	if err := xproto.CreateWindowChecked(conn, 0, extra, root, 0, 0, 200, 200, 0, xproto.WindowClassInputOutput, 0, 0, nil).Check(); err != nil {
		t.Fatal(err)
	}
	pid := make([]byte, 4)
	xgb.Put32(pid, uint32(os.Getpid()))
	if err := xproto.ChangePropertyChecked(conn, xproto.PropModeReplace, extra, atom("_NET_WM_PID"), xproto.AtomCardinal, 32, 1, pid).Check(); err != nil {
		t.Fatal(err)
	}
	nextID := strings.Repeat("a", 32)
	title := []byte("Coddy-" + nextID)
	if err := xproto.ChangePropertyChecked(conn, xproto.PropModeReplace, extra, atom("_NET_WM_NAME"), atom("UTF8_STRING"), 8, uint32(len(title)), title).Check(); err != nil {
		t.Fatal(err)
	}
	if c.TargetWindow(nextID, true) == nil {
		t.Fatal("could not bind a new popup with a recycled XID")
	}
	if c.TargetWindow(id, false) != nil || c.TargetWindow(id, true) != nil {
		t.Fatal("closed target retained or rebound")
	}
}

func TestWindowExpansionExposesTheCanvasBeforeTheFirstPaint(t *testing.T) {
	conn := newX11TestConn(t)
	root := xproto.Setup(conn).DefaultScreen(conn).Root
	win, err := xproto.NewWindowId(conn)
	if err != nil {
		t.Fatal(err)
	}
	// Chromium preserves the previous frame at the top left while it repaints.
	if err := xproto.CreateWindowChecked(conn, 0, win, root, 0, 0, 100, 100, 0, xproto.WindowClassInputOutput, 0,
		xproto.CwBackPixel|xproto.CwBitGravity, []uint32{0x102030, xproto.GravityNorthWest}).Check(); err != nil {
		t.Fatal(err)
	}
	if err := xproto.MapWindowChecked(conn, win).Check(); err != nil {
		t.Fatal(err)
	}
	c := &x11Control{conn: conn, root: root, win: win}
	h := NewWindowHandle()
	h.Attach(c)
	if !h.Frame().CanvasBackground {
		t.Fatal("the main shell cannot sync the canvas")
	}
	pixel := func(x int16) uint32 {
		t.Helper()
		im, err := xproto.GetImage(conn, xproto.ImageFormatZPixmap, xproto.Drawable(win), x, 40, 1, 1, 0xffffff).Reply()
		if err != nil {
			t.Fatal(err)
		}
		return xgb.Get32(im.Data) & 0xffffff
	}
	for _, tc := range []struct {
		color, width uint32
		x            int16
	}{{0x0b0b0c, 200, 150}, {0xf4f4f5, 300, 250}} {
		if err := h.SetCanvasBackground(tc.color); err != nil {
			t.Fatal(err)
		}
		if got := pixel(30); got != 0x102030 {
			t.Fatalf("setting the background cleared the chat: %#x", got)
		}
		if err := xproto.ConfigureWindowChecked(conn, win, xproto.ConfigWindowWidth, []uint32{tc.width}).Check(); err != nil {
			t.Fatal(err)
		}
		if got := pixel(tc.x); got != tc.color {
			t.Errorf("exposed pixel = %#x, want %#x", got, tc.color)
		}
		if got := pixel(30); got != 0x102030 {
			t.Errorf("the front buffer was overwritten: %#x", got)
		}
	}
}
