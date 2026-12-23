//go:build desktop && ((linux && !android) || freebsd)

package desktop

import (
	"testing"
	"time"

	"github.com/jezek/xgb"
	"github.com/jezek/xgb/shape"
	"github.com/jezek/xgb/xproto"
)

func TestResizeShapeUsesTheNewWindowGeometry(t *testing.T) {
	start := windowRect{X: 100, Y: 200, W: 800, H: 600}
	next, ok := resizeRect(start, "se", 40, 30)
	if !ok {
		t.Fatal("the resize was refused")
	}
	rects := resizeShape(next)
	if len(rects) == 0 {
		t.Fatal("a floating window got no rounded shape")
	}
	var maxX, maxY int
	for _, rect := range rects {
		if right := int(rect.X) + int(rect.Width); right > maxX {
			maxX = right
		}
		if bottom := int(rect.Y) + int(rect.Height); bottom > maxY {
			maxY = bottom
		}
	}
	if maxX != next.W || maxY != next.H {
		t.Fatalf("the rebuilt shape covers %dx%d, want the resized window's %dx%d", maxX, maxY, next.W, next.H)
	}
	old := resizeShape(start)
	if len(old) == len(rects) && old[0].Width == rects[0].Width && old[len(old)-1].Width == rects[len(rects)-1].Width {
		t.Fatal("the resize kept the old corner geometry")
	}
}

func TestResizeShapeRejectsGeometryXCannotRepresent(t *testing.T) {
	if rects := resizeShape(windowRect{W: int(^uint16(0)) + 1, H: 600}); rects != nil {
		t.Fatal("an oversized resize produced truncated X rectangles")
	}
}

func TestToggleMaximiseClearsShapeBeforeRequest(t *testing.T) {
	conn := newX11TestConn(t)
	root := xproto.Setup(conn).DefaultScreen(conn).Root
	win, err := xproto.NewWindowId(conn)
	if err != nil {
		t.Fatal(err)
	}
	if err := xproto.CreateWindowChecked(conn, 0, win, root, 50, 50, 400, 300, 0, xproto.WindowClassInputOutput, 0, 0, nil).Check(); err != nil {
		t.Fatal(err)
	}
	if err := xproto.MapWindowChecked(conn, win).Check(); err != nil {
		t.Fatal(err)
	}
	c := &x11Control{conn: conn, root: root, win: win}
	if !c.shapeReady() {
		t.Fatal("Xvfb did not provide the Shape extension")
	}
	c.roundCorners()
	if !c.boundingShaped() {
		t.Fatal("the floating window had no initial shape")
	}
	if err := shape.SelectInputChecked(conn, win, true).Check(); err != nil {
		t.Fatal(err)
	}
	if err := xproto.ChangeWindowAttributesChecked(conn, root, xproto.CwEventMask, []uint32{xproto.EventMaskSubstructureNotify}).Check(); err != nil {
		t.Fatal(err)
	}
	if err := c.ToggleMaximise(); err != nil {
		t.Fatal(err)
	}
	// The watcher can see the old state before the WM has handled the request.
	c.roundCorners()
	if c.boundingShaped() {
		t.Fatal("the old shape came back before the window manager changed state")
	}
	assertMaximiseRequestAfterShapeClear(t, c, win)

	atom := func(name string) xproto.Atom {
		t.Helper()
		id, err := c.atom(name)
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	state := atom("_NET_WM_STATE")
	axes := make([]byte, 8)
	xgb.Put32(axes, uint32(atom("_NET_WM_STATE_MAXIMIZED_VERT")))
	xgb.Put32(axes[4:], uint32(atom("_NET_WM_STATE_MAXIMIZED_HORZ")))
	if err := xproto.ChangePropertyChecked(conn, xproto.PropModeReplace, win, state, xproto.AtomAtom, 32, 2, axes).Check(); err != nil {
		t.Fatal(err)
	}
	c.roundCorners()
	if c.boundingShaped() {
		t.Fatal("the maximised window was shaped")
	}
	if err := xproto.DeletePropertyChecked(conn, win, state).Check(); err != nil {
		t.Fatal(err)
	}
	c.roundCorners()
	if !c.boundingShaped() {
		t.Fatal("the restored window did not get its corners back")
	}
}

func assertMaximiseRequestAfterShapeClear(t *testing.T, c *x11Control, win xproto.Window) {
	t.Helper()
	state, err := c.atom("_NET_WM_STATE")
	if err != nil {
		t.Fatal(err)
	}
	cleared := false
	for deadline := time.Now().Add(time.Second); time.Now().Before(deadline); {
		ev, err := c.conn.PollForEvent()
		if err != nil {
			t.Fatal(err)
		}
		switch e := ev.(type) {
		case shape.NotifyEvent:
			cleared = e.ShapeKind == shape.SkBounding && !e.Shaped
		case xproto.UnmapNotifyEvent:
			t.Fatal("maximisation unmapped the window")
		case xproto.ClientMessageEvent:
			if e.Window != win || e.Type != state || e.Data.Data32[0] != 2 {
				t.Fatalf("unexpected maximise request: %v", e)
			}
			if !cleared {
				t.Fatal("maximise request reached the window manager with the old bounding shape")
			}
			return
		case nil:
			time.Sleep(time.Millisecond)
		}
	}
	t.Fatal("window manager did not receive a maximise request")
}

func TestInteractiveResizeKeepsOldShapeOffUntilSettled(t *testing.T) {
	conn := newX11TestConn(t)
	root := xproto.Setup(conn).DefaultScreen(conn).Root
	win, err := xproto.NewWindowId(conn)
	if err != nil {
		t.Fatal(err)
	}
	if err := xproto.CreateWindowChecked(conn, 0, win, root, 50, 50, 640, 480, 0, xproto.WindowClassInputOutput, 0, 0, nil).Check(); err != nil {
		t.Fatal(err)
	}
	c := &x11Control{conn: conn, root: root, win: win}
	c.roundCorners()
	first, next := &kwinMove{}, &kwinMove{}
	c.pauseResizeShape(first)
	c.roundCorners()
	c.reapplyShape()
	if c.boundingShaped() {
		t.Fatal("the old mask clipped the interactive resize")
	}
	c.pauseResizeShape(next)
	c.resumeResizeShape(first)
	if c.boundingShaped() {
		t.Fatal("an earlier release masked a new drag")
	}
	if err := xproto.ConfigureWindowChecked(conn, win, xproto.ConfigWindowWidth, []uint32{815}).Check(); err != nil {
		t.Fatal(err)
	}
	c.resumeResizeShape(next)
	ext, err := shape.QueryExtents(conn, win).Reply()
	if err != nil || !ext.BoundingShaped || ext.BoundingShapeExtentsWidth != 815 {
		t.Fatalf("final shape: %v, %v", ext, err)
	}
}
