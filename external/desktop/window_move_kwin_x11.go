//go:build desktop && ((linux && !android) || freebsd)

package desktop

import (
	"strings"
	"time"

	"github.com/jezek/xgb"
	"github.com/jezek/xgb/xproto"
)

const (
	kwinMoveMessage   = "_NET_WM_MOVERESIZE"
	kwinMoveWindow    = 8
	kwinResizeRetry   = 32 * time.Millisecond
	kwinResizeTimeout = 240 * time.Millisecond
)

// EWMH numbers the eight resize handles clockwise from the top left.
func kwinResizeDirection(edge string) (uint32, bool) {
	code, ok := map[string]uint32{
		"nw": 0, "n": 1, "ne": 2, "e": 3, "se": 4, "s": 5, "sw": 6, "w": 7,
	}[edge]
	return code, ok
}

func (c *x11Control) TryNativeResize(edge string) bool {
	direction, ok := kwinResizeDirection(edge)
	if !ok {
		return false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.cancelKWinMove()
	c.kwinMove = nil
	return c.tryKWinMove(direction, edge)
}

// kwinMove stays attached after release so a queued MoveBy cannot reposition
// an already tiled window. The next BeginMove replaces it.
type kwinMove struct {
	frame  xproto.Window
	active bool
	resize *kwinResize
	last   xproto.QueryPointerReply
}

// KWin applies the browser's own minimum, which can be smaller than
// Coddy's. Limit the relayed pointer, never the physical pointer.
type kwinResize struct {
	edge            string
	start           windowRect
	grabX, grabY    int
	retry, deadline time.Time
	release         *xproto.QueryPointerReply
}

func (r *kwinResize) limit(p *xproto.QueryPointerReply) {
	x, y := int(p.RootX), int(p.RootY)
	dw := max(0, r.start.W-minWindowWidth)
	dh := max(0, r.start.H-minWindowHeight)
	if strings.Contains(r.edge, "w") {
		x = min(x, r.grabX+dw)
	} else if strings.Contains(r.edge, "e") {
		x = max(x, r.grabX-dw)
	}
	if strings.Contains(r.edge, "n") {
		y = min(y, r.grabY+dh)
	} else if strings.Contains(r.edge, "s") {
		y = max(y, r.grabY-dh)
	}
	// Each coordinate lies between two int16 pointer samples.
	p.RootX, p.RootY = int16(x), int16(y) //nolint:gosec // G115: bounded above.
}

// KWin can skip a motion while waiting for Chromium's XSync acknowledgement.
// Retry only an outstanding position, not every stationary pointer sample.
// Freeze the release coordinates so later motion never extends the gesture.
func (r *kwinResize) sample(c *x11Control, p, last *xproto.QueryPointerReply) *xproto.QueryPointerReply {
	if !p.SameScreen {
		return p
	}
	r.limit(p)
	now := time.Now()
	if r.release != nil {
		if p.Mask&xproto.KeyButMaskButton1 != 0 {
			return r.release
		}
		p = r.release
	} else if p.Mask&xproto.KeyButMaskButton1 == 0 {
		r.release = p
	}
	if p.RootX != last.RootX || p.RootY != last.RootY {
		r.deadline = now.Add(kwinResizeTimeout)
		r.retry = now.Add(kwinResizeRetry)
	} else {
		if !now.Before(r.deadline) {
			r.deadline = time.Time{}
			return p
		}
		if now.Before(r.retry) && r.release == nil {
			return nil
		}
		want, _ := resizeRect(r.start, r.edge, int(p.RootX)-r.grabX, int(p.RootY)-r.grabY)
		if got, err := c.rect(); err != nil || got == want {
			r.deadline = time.Time{}
			return p
		}
		if now.Before(r.retry) {
			return nil
		}
		r.retry = now.Add(kwinResizeRetry)
	}
	motion := *p
	motion.Mask |= xproto.KeyButMaskButton1
	return &motion
}

// kwinMoveFrame confines the event relay to KWin's reparented frame. Other
// window managers keep the browser-driven move, even if they advertise EWMH.
func (c *x11Control) kwinMoveFrame() xproto.Window {
	check, err := c.atom("_NET_SUPPORTING_WM_CHECK")
	if err != nil {
		return 0
	}
	manager, err := xproto.GetProperty(c.conn, false, c.root, check, xproto.AtomWindow, 0, 1).Reply()
	if err != nil || manager == nil || len(manager.Value) != 4 {
		return 0
	}
	wm := xproto.Window(xgb.Get32(manager.Value))
	if wm == 0 || wm == c.root {
		return 0
	}
	self, err := xproto.GetProperty(c.conn, false, wm, check, xproto.AtomWindow, 0, 1).Reply()
	if err != nil || self == nil || len(self.Value) != 4 || xproto.Window(xgb.Get32(self.Value)) != wm {
		return 0
	}
	name, err := c.atom("_NET_WM_NAME")
	if err != nil {
		return 0
	}
	identity, err := xproto.GetProperty(c.conn, false, wm, name, xproto.GetPropertyTypeAny, 0, 4).Reply()
	if err != nil || identity == nil || string(identity.Value) != "KWin" {
		return 0
	}

	win, err := c.window()
	if err != nil {
		return 0
	}
	// KWin puts the client in a wrapper inside the frame. Only the frame
	// processes the synthesized motion and release as part of the move.
	client, err := xproto.QueryTree(c.conn, win).Reply()
	if err != nil || client == nil || client.Parent == c.root {
		return 0
	}
	wrapper, err := xproto.QueryTree(c.conn, client.Parent).Reply()
	if err != nil || wrapper == nil || wrapper.Parent == c.root {
		return 0
	}
	frame, err := xproto.QueryTree(c.conn, wrapper.Parent).Reply()
	if err != nil || frame == nil || frame.Parent != c.root {
		return 0
	}
	const relayMask = xproto.EventMaskPointerMotion | xproto.EventMaskButtonRelease
	attrs, err := xproto.GetWindowAttributes(c.conn, wrapper.Parent).Reply()
	if err != nil || attrs == nil || attrs.AllEventMasks&relayMask != relayMask {
		return 0
	}
	return wrapper.Parent
}

func kwinMoveRequest(p *xproto.QueryPointerReply, direction uint32) [5]uint32 {
	// G115: EWMH encodes signed root coordinates in 32-bit words. 8 is move,
	// 1 is the initiating button, and 1 is the source (application).
	return [5]uint32{uint32(int32(p.RootX)), uint32(int32(p.RootY)), direction, 1, 1} //nolint:gosec // G115: see above.
}

func kwinMoveEvent(root, frame xproto.Window, p, last *xproto.QueryPointerReply) (uint32, string) {
	if p.Mask&xproto.KeyButMaskButton1 == 0 {
		// Close the left-button gesture even if a different button is still
		// down. The release must not send a new motion after the drop.
		const modifiers = 0xff
		at := p
		if !p.SameScreen {
			at = last
		}
		event := xproto.ButtonReleaseEvent{
			Root: root, Event: frame, Detail: 1, RootX: at.RootX, RootY: at.RootY,
			State: p.Mask&modifiers | xproto.KeyButMaskButton1, SameScreen: true,
		}
		return xproto.EventMaskButtonRelease, string(event.Bytes())
	}
	if !p.SameScreen || (p.RootX == last.RootX && p.RootY == last.RootY && p.Mask == last.Mask) {
		return 0, ""
	}
	return kwinMotionEvent(root, frame, p)
}

func kwinMotionEvent(root, frame xproto.Window, p *xproto.QueryPointerReply) (uint32, string) {
	event := xproto.MotionNotifyEvent{
		Root: root, Event: frame, RootX: p.RootX, RootY: p.RootY, State: p.Mask, SameScreen: p.SameScreen,
	}
	return xproto.EventMaskPointerMotion, string(event.Bytes())
}

// tryKWinMove runs with c.mu held. KWin starts its own move even when the
// browser still has the X pointer grab: it falls back to a keyboard grab.
// Relay the physical pointer to that move loop so it sees the edge and the
// release in either case. EWMH cancel is not a normal drop: KWin can restore
// the pre-drag geometry.
func (c *x11Control) tryKWinMove(direction uint32, edge string) bool {
	frame := c.kwinMoveFrame()
	if frame == 0 {
		return false
	}
	p, err := xproto.QueryPointer(c.conn, c.root).Reply()
	if err != nil || p == nil || !p.SameScreen || p.Mask&xproto.KeyButMaskButton1 == 0 {
		return false
	}
	move := &kwinMove{frame: frame, active: true, last: *p}
	if direction != kwinMoveWindow {
		start, err := c.rect()
		if err != nil {
			return false
		}
		move.resize = &kwinResize{edge: edge, start: start, grabX: int(p.RootX), grabY: int(p.RootY)}
		c.pauseResizeShape(move)
	}
	request := kwinMoveRequest(p, direction)
	if err := c.message(kwinMoveMessage, request[:]...); err != nil {
		if move.resize != nil {
			c.resumeResizeShape(move)
		}
		logger(c.log).Debug("KWin native gesture could not start", "error", err)
		return false
	}
	c.kwinMove = move
	go c.relayKWinMove(move)
	return true
}

func (c *x11Control) relayKWinMove(move *kwinMove) {
	ticker := time.NewTicker(8 * time.Millisecond)
	defer ticker.Stop()
	for range ticker.C {
		if !c.relayKWinMoveSample(move) {
			if move.resize != nil {
				// The last configure and the browser's repaint can follow the
				// release. Secondary windows have no periodic shape watcher.
				time.Sleep(shapeWatchInterval)
				c.resumeResizeShape(move)
			}
			return
		}
	}
}

func (c *x11Control) relayKWinMoveSample(move *kwinMove) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.kwinMove != move {
		return false
	}
	p, err := xproto.QueryPointer(c.conn, c.root).Reply()
	if err == nil && p != nil {
		var mask uint32
		var data string
		if move.resize != nil {
			p = move.resize.sample(c, p, &move.last)
			if p == nil {
				return true
			}
			if p.Mask&xproto.KeyButMaskButton1 != 0 && p.SameScreen && !move.resize.deadline.IsZero() {
				mask, data = kwinMotionEvent(c.root, move.frame, p)
			}
		}
		if mask == 0 {
			mask, data = kwinMoveEvent(c.root, move.frame, p, &move.last)
		}
		if mask == 0 {
			return true
		}
		err = xproto.SendEventChecked(c.conn, false, move.frame, mask, data).Check()
		if err == nil {
			move.last = *p
			move.active = mask != xproto.EventMaskButtonRelease
			return move.active
		}
	}
	logger(c.log).Debug("KWin native move relay stopped", "error", err)
	c.cancelKWinMove()
	return false
}

// cancelKWinMove is the fallback if the frame goes away or a new gesture
// starts before the relay has seen the preceding release. c.mu is held.
func (c *x11Control) cancelKWinMove() {
	if c.kwinMove != nil && c.kwinMove.active {
		if err := c.message(kwinMoveMessage, 0, 0, 11, 0, 1); err != nil {
			logger(c.log).Debug("KWin native move could not be canceled", "error", err)
		}
		c.kwinMove.active = false
	}
}
