package computeruse

import (
	"context"
	"errors"
	"fmt"
	"image"
	"strings"
	"time"
	"unicode/utf16"
	"unsafe"
)

var (
	sendInput = user.NewProc("SendInput")
	setCursor = user.NewProc("SetCursorPos")
	fromPoint = user.NewProc("WindowFromPoint")
	ancestor  = user.NewProc("GetAncestor")
	keyState  = user.NewProc("GetAsyncKeyState")
)

// INPUT contains a pointer-aligned union sized for MOUSEINPUT. KEYBDINPUT
// uses the first two 32-bit words for the key/scan pair and flags.
type packet struct {
	kind    uint32
	payload struct {
		keyScan, keyFlags, wheel, mouseFlags, timestamp uint32
		extra                                           uintptr
	}
}

func mouse(flags, data uint32) packet {
	var p packet
	p.payload.mouseFlags = flags
	p.payload.wheel = data
	return p
}
func key(code, flags uint32) packet {
	p := packet{kind: 1}
	p.payload.keyScan = code
	p.payload.keyFlags = flags
	return p
}

func send(events ...packet) error {
	if len(events) == 0 {
		return errors.New("empty input")
	}
	n, _, err := sendInput.Call(uintptr(len(events)), uintptr(unsafe.Pointer(&events[0])), unsafe.Sizeof(events[0])) //nolint:gosec // G103: SendInput takes the array, count and native element size.
	if n != uintptr(len(events)) {
		return fmt.Errorf("desktop accepted %d of %d input events: %w", n, len(events), err)
	}
	return nil
}

var keys = map[string]uint32{
	"ctrl": 17, "control": 17, "alt": 18, "shift": 16, "win": 91,
	"backspace": 8, "tab": 9, "enter": 13, "return": 13, "esc": 27, "escape": 27, "space": 32,
	"pageup": 33, "pagedown": 34, "end": 35, "home": 36, "left": 37, "up": 38, "right": 39, "down": 40, "insert": 45, "delete": 46,
	"f1": 112, "f2": 113, "f3": 114, "f4": 115, "f5": 116, "f6": 117, "f7": 118, "f8": 119, "f9": 120, "f10": 121, "f11": 122, "f12": 123,
	"plus": 187, "minus": 189, "comma": 188, "period": 190, "slash": 191,
}

func chord(text string) ([]packet, error) {
	parts := strings.Split(strings.ToLower(text), "+")
	if len(parts) > 4 {
		return nil, errors.New("use at most four keys")
	}
	events := make([]packet, 0, len(parts)*2)
	for _, part := range parts {
		code := keys[part]
		if len(part) == 1 && strings.Contains("abcdefghijklmnopqrstuvwxyz0123456789", part) {
			code = uint32(strings.ToUpper(part)[0])
		}
		if code == 0 {
			return nil, fmt.Errorf("unknown key %q", part)
		}
		var flags uint32
		if code >= 33 && code <= 46 || code == 91 {
			flags = 1
		}
		events = append(events, key(code, flags))
	}
	for i := len(events) - 1; i >= 0; i-- {
		p := events[i]
		p.payload.keyFlags |= 2
		events = append(events, p)
	}
	return events, nil
}

func unicodeInput(text string) []packet {
	var events []packet
	for _, unit := range utf16.Encode([]rune(text)) {
		scan := uint32(unit) << 16
		events = append(events, key(scan, 4), key(scan, 4|2))
	}
	return events
}

func checkInput(ctx context.Context, t target) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	state, _, _ := keyState.Call(27)
	if state&0x8000 != 0 {
		return errors.New("desktop input stopped: Escape held")
	}
	return checkTarget(t)
}

func containsPoint(t target, p image.Point) bool {
	if !p.In(t.bounds) {
		return false
	}
	if t.handle == 0 {
		return true
	}
	root, _, _ := ancestor.Call(windowAt(p), 2)
	return root == t.handle
}

func windowAt(p image.Point) uintptr {
	var h uintptr
	if unsafe.Sizeof(uintptr(0)) == 8 {
		// WindowFromPoint receives POINT by value, including negative coordinates.
		packed := uint64(uint32(p.X)) | uint64(uint32(p.Y))<<32 //nolint:gosec // G115: Win32 POINT stores two signed 32-bit coordinates.
		h, _, _ = fromPoint.Call(uintptr(packed))
	} else {
		h, _, _ = fromPoint.Call(uintptr(p.X), uintptr(p.Y))
	}
	return h
}

func move(ctx context.Context, t target, p image.Point) error {
	if err := checkInput(ctx, t); err != nil {
		return err
	}
	if !containsPoint(t, p) {
		return errors.New("target point is outside the window or covered")
	}
	ok, _, err := setCursor.Call(uintptr(p.X), uintptr(p.Y))
	if ok == 0 {
		return fmt.Errorf("move cursor: %w", err)
	}
	return checkPointer(ctx, t, p)
}

func checkPointer(ctx context.Context, t target, p image.Point) error {
	if err := checkInput(ctx, t); err != nil {
		return err
	}
	pos, err := (winDesktop{}).cursor()
	if err != nil || pos != p || !containsPoint(t, p) {
		return errors.New("pointer or window changed, inspect the screen again")
	}
	return nil
}

func drag(ctx context.Context, t target, from, to image.Point) (err error) {
	if !containsPoint(t, to) {
		return errors.New("drag destination is covered")
	}
	if err = send(mouse(2, 0)); err != nil {
		return err
	}
	defer func() { err = errors.Join(err, send(mouse(4, 0))) }()
	last := from
	for i := 1; i <= 16; i++ {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(16 * time.Millisecond):
		}
		if err := checkPointer(ctx, t, last); err != nil {
			return err
		}
		last = from.Add(to.Sub(from).Mul(i).Div(16))
		if err := move(ctx, t, last); err != nil {
			return err
		}
	}
	return nil
}

func (winDesktop) input(ctx context.Context, t target, a action, from, to image.Point) error {
	if err := checkInput(ctx, t); err != nil {
		return err
	}
	switch a.Name {
	case "type":
		return send(unicodeInput(a.Text)...)
	case "key":
		events, err := chord(a.Key)
		if err != nil {
			return err
		}
		return send(events...)
	}
	var selected uintptr
	if a.Ref != "" {
		found := false
		for _, c := range controls(t) {
			if c.Ref == a.Ref {
				from = c.center
				selected = c.handle
				found = true
				break
			}
		}
		if !found {
			return errors.New("control unavailable, inspect controls again")
		}
	}
	if err := move(ctx, t, from); err != nil {
		return err
	}
	if selected != 0 && windowAt(from) != selected {
		return errors.New("control is disabled or covered, inspect controls again")
	}
	switch a.Name {
	case "move":
		return nil
	case "click":
		return send(mouse(2, 0), mouse(4, 0))
	case "double_click":
		return send(mouse(2, 0), mouse(4, 0), mouse(2, 0), mouse(4, 0))
	case "right_click":
		return send(mouse(8, 0), mouse(16, 0))
	case "scroll":
		return send(mouse(0x800, uint32(a.Steps*120))) //nolint:gosec // G115: wheel delta is a signed value stored in a DWORD.
	case "drag":
		return drag(ctx, t, from, to)
	}
	return errors.New("unsupported input action")
}
