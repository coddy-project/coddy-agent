//go:build desktop && ((linux && !android) || freebsd)

package desktop

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"strings"
	"time"

	"github.com/EvilFreelancer/coddy-agent/external/desktop/shell"
	"github.com/jezek/xgb"
	"github.com/jezek/xgb/xproto"
)

func (c *x11Control) markWindow(w xproto.Window) (string, error) {
	var token [16]byte
	if _, err := rand.Read(token[:]); err != nil {
		return "", err
	}
	id := hex.EncodeToString(token[:])
	return id, c.setMarker(w, id)
}

func (c *x11Control) setMarker(w xproto.Window, id string) error {
	a, err := c.atom("_CODDY_WINDOW_TOKEN")
	if err != nil {
		return err
	}
	utf8, err := c.atom("UTF8_STRING")
	if err != nil {
		return err
	}
	return xproto.ChangePropertyChecked(c.conn, xproto.PropModeReplace, w, a, utf8, 8, 32, []byte(id)).Check()
}

func validTargetID(id string) bool {
	if len(id) != 32 {
		return false
	}
	for _, r := range id {
		if (r < '0' || r > '9') && (r < 'a' || r > 'f') {
			return false
		}
	}
	return true
}

func (c *x11Control) browserProcess(pid int) bool {
	for hop := 0; pid > 1 && hop < 24; hop++ {
		if pid == c.pid {
			return true
		}
		parent, ok := parentOf(pid)
		if !ok {
			return false
		}
		pid = parent
	}
	return false
}

func (c *x11Control) windowTitle(w xproto.Window) string {
	a, err := c.atom("_NET_WM_NAME")
	if err != nil {
		return ""
	}
	p, err := xproto.GetProperty(c.conn, false, w, a, xproto.GetPropertyTypeAny, 0, 64).Reply()
	if err != nil {
		return ""
	}
	return string(p.Value)
}

func (c *x11Control) hasTargetMarker(w xproto.Window) bool {
	s := c.windowTitle(w)
	return strings.HasPrefix(s, "Coddy-") && validTargetID(strings.TrimPrefix(s, "Coddy-"))
}

func (c *x11Control) targetMarker(w xproto.Window) string {
	a, err := c.atom("_CODDY_WINDOW_TOKEN")
	if err != nil {
		return ""
	}
	p, err := xproto.GetProperty(c.conn, false, w, a, xproto.GetPropertyTypeAny, 0, 32).Reply()
	if err != nil {
		return ""
	}
	return string(p.Value)
}

func (c *x11Control) closed() bool {
	c.winMu.Lock()
	claimed := c.claimed
	c.winMu.Unlock()
	if !claimed {
		return false
	}
	_, err := c.window()
	return err != nil
}

// TargetWindow binds only on a probe, never on a button or drag request.
// A PID alone cannot tell two windows of the same browser apart.
func (c *x11Control) TargetWindow(id string, bind bool) *shell.WindowTarget {
	if c == nil || c.conn == nil || !validTargetID(id) {
		return nil
	}
	c.targetsMu.Lock()
	defer c.targetsMu.Unlock()
	if target, ok := c.targets[id]; ok {
		if _, err := target.window(); err != nil {
			delete(c.targets, id)
			return nil
		}
		return target.binding
	}
	if !bind {
		return nil
	}
	main, _ := c.window()
	list, err := c.atom("_NET_CLIENT_LIST")
	if err != nil {
		return nil
	}
	pidAtom, err := c.atom("_NET_WM_PID")
	if err != nil {
		return nil
	}
	reply, err := xproto.GetProperty(c.conn, false, c.root, list, xproto.GetPropertyTypeAny, 0, 1<<16).Reply()
	if err != nil {
		return nil
	}
	for i := 0; i+4 <= len(reply.Value); i += 4 {
		w := xproto.Window(xgb.Get32(reply.Value[i:]))
		if w == main || c.windowTitle(w) != "Coddy-"+id {
			continue
		}
		p, err := xproto.GetProperty(c.conn, false, w, pidAtom, xproto.AtomCardinal, 0, 1).Reply()
		if err != nil || len(p.Value) != 4 || !c.browserProcess(int(xgb.Get32(p.Value))) {
			continue
		}
		// A recycled XID loses its marker. Prune closed windows even if their
		// strips disappeared without sending another request.
		for token, other := range c.targets {
			if previous, err := other.window(); err != nil {
				delete(c.targets, token)
			} else if previous == w {
				return nil
			}
		}
		if err := c.setMarker(w, id); err != nil {
			continue
		}
		target := &x11Control{log: c.log, pid: c.pid, conn: c.conn, root: c.root, win: w, claimed: true, targetID: id}
		if c.targets == nil {
			c.targets = make(map[string]*x11Control)
		}
		target.binding = &shell.WindowTarget{WindowControl: target, Promote: func() error { return c.promote(target) }}
		c.targets[id] = target
		return target.binding
	}
	return nil
}

// promote moves the launcher's existing tray, key and shape handlers to a
// confirmed destination. Never rediscover the successor by process order.
func (c *x11Control) promote(target *x11Control) error {
	c.targetsMu.Lock()
	defer c.targetsMu.Unlock()
	if c.targets[target.targetID] != target {
		return errors.New("desktop: window was already promoted")
	}
	win, err := target.window()
	if err != nil {
		return err
	}
	if err := c.Close(); err != nil {
		return err
	}
	c.shapeMu.Lock()
	c.winMu.Lock()
	c.win, c.targetID = win, target.targetID
	c.winMu.Unlock()
	c.shapeRects = nil
	c.resizeOwner = nil
	c.shapePausedUntil = time.Time{}
	c.shapeMu.Unlock()
	delete(c.targets, target.targetID)
	c.mu.Lock()
	grabbing := c.deliver != nil
	c.mu.Unlock()
	if grabbing {
		c.bindChords(win, c.chordKeycodes())
	}
	return nil
}
