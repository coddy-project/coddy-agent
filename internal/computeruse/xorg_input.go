//go:build computeruse && linux && !android

package computeruse

import (
	"context"
	"errors"
	"fmt"
	"image"
	"slices"
	"strings"
	"time"

	"github.com/jezek/xgb"
	"github.com/jezek/xgb/xproto"
	"github.com/jezek/xgb/xtest"
)

type xorgKeymap struct {
	min    xproto.Keycode
	stride int
	syms   []xproto.Keysym
}

func (d *xorgDesktop) keymap() (xorgKeymap, error) {
	setup := xproto.Setup(d.conn)
	count := int(setup.MaxKeycode) - int(setup.MinKeycode) + 1
	if count < 1 || count > 255 || setup.MinKeycode < 8 {
		return xorgKeymap{}, errors.New("unsupported Xorg keycode range")
	}
	r, err := xproto.GetKeyboardMapping(d.conn, setup.MinKeycode, byte(count)).Reply()
	if err != nil {
		return xorgKeymap{}, fmt.Errorf("read Xorg keyboard mapping: %w", err)
	}
	if r == nil || r.KeysymsPerKeycode == 0 || len(r.Keysyms) != count*int(r.KeysymsPerKeycode) {
		return xorgKeymap{}, errors.New("invalid Xorg keyboard mapping")
	}
	return xorgKeymap{setup.MinKeycode, int(r.KeysymsPerKeycode), r.Keysyms}, nil
}

// Only the primary group's unshifted and shifted levels are supported.
func (m xorgKeymap) lookup(sym xproto.Keysym) (byte, bool) {
	for level := range min(m.stride, 2) {
		for i := level; i < len(m.syms); i += m.stride {
			if m.syms[i] == sym {
				return byte(m.min + xproto.Keycode(i/m.stride)), level == 1 //nolint:gosec // G115: keymap rows are bounded by the maximum keycode.
			}
		}
	}
	return 0, false
}

func (m xorgKeymap) stroke(sym xproto.Keysym) ([]byte, error) {
	code, shifted := m.lookup(sym)
	if code == 0 {
		return nil, fmt.Errorf("xorg: key %#x is not available in the primary layout", sym)
	}
	if !shifted {
		return []byte{code}, nil
	}
	shift, _ := m.lookup(0xffe1) // Shift_L
	if shift == 0 || shift == code {
		return nil, errors.New("xorg: keyboard has no usable shift key")
	}
	return []byte{shift, code}, nil
}

func (m xorgKeymap) chords(a action) ([][]byte, error) {
	if a.Name == "type" {
		if err := portableText(a.Text); err != nil {
			return nil, err
		}
		chords := make([][]byte, 0, len(a.Text))
		for i := range len(a.Text) {
			stroke, err := m.stroke(xproto.Keysym(a.Text[i]))
			if err != nil {
				return nil, err
			}
			chords = append(chords, stroke)
		}
		return chords, nil
	}
	parts := strings.Split(strings.ToLower(a.Key), "+")
	if len(parts) > 4 {
		return nil, errors.New("use at most four keys")
	}
	var chord []byte
	for _, part := range parts {
		sym, ok := portableKey(part)
		if !ok {
			return nil, fmt.Errorf("unknown key %q", part)
		}
		stroke, err := m.stroke(xproto.Keysym(sym))
		if err != nil {
			return nil, err
		}
		if len(stroke) == 2 && !slices.Contains(chord, stroke[0]) {
			chord = append(chord, stroke[0])
		}
		code := stroke[len(stroke)-1]
		if slices.Contains(chord, code) {
			return nil, fmt.Errorf("duplicate key %q", part)
		}
		chord = append(chord, code)
	}
	return [][]byte{chord}, nil
}

func (d *xorgDesktop) keysDown() ([]byte, error) {
	r, err := xproto.QueryKeymap(d.conn).Reply()
	if err != nil {
		return nil, fmt.Errorf("read Xorg keys: %w", err)
	}
	if r == nil || len(r.Keys) != 32 {
		return nil, errors.New("invalid Xorg key state")
	}
	return r.Keys, nil
}

// XKB GetState is needed to distinguish the active layout from the primary
// layout described by the core mapping. xgb does not generate XKB bindings.
func (d *xorgDesktop) keyboardState(m xorgKeymap) error {
	ext, err := xproto.QueryExtension(d.conn, uint16(len("XKEYBOARD")), "XKEYBOARD").Reply()
	if err != nil {
		return fmt.Errorf("query Xorg keyboard extension: %w", err)
	}
	if ext == nil || !ext.Present {
		return errors.New("xorg: keyboard input requires XKB")
	}
	request := func(op byte, arg uint16) ([]byte, error) {
		var req [8]byte
		req[0], req[1] = ext.MajorOpcode, op
		xgb.Put16(req[2:], 2)
		xgb.Put16(req[4:], arg)
		cookie := d.conn.NewCookie(true, true)
		d.conn.NewRequest(req[:], cookie)
		return cookie.Reply()
	}
	r, err := request(0, 1) // XkbUseExtension, version 1.0
	if err != nil {
		return fmt.Errorf("enable Xorg keyboard extension: %w", err)
	}
	if len(r) < 32 || r[1] == 0 {
		return errors.New("xorg: keyboard input requires XKB 1.0")
	}
	r, err = request(4, 0x100) // XkbGetState, XkbUseCoreKbd
	if err != nil {
		return fmt.Errorf("read Xorg keyboard state: %w", err)
	}
	if len(r) < 32 || r[12] != 0 {
		return errors.New("xorg: keyboard input requires the primary layout")
	}
	mods := r[8]
	if mods == 0 {
		return nil
	}
	// Num Lock does not change ordinary letters, punctuation or named keys.
	// Permit it only if its modifier slot does not also carry another key.
	numLock, _ := m.lookup(0xff7f)
	if numLock != 0 {
		mapping, err := xproto.GetModifierMapping(d.conn).Reply()
		if err != nil {
			return fmt.Errorf("read Xorg modifier mapping: %w", err)
		}
		if mapping != nil && len(mapping.Keycodes) == 8*int(mapping.KeycodesPerModifier) {
			width := int(mapping.KeycodesPerModifier)
			for i := range 8 {
				row := mapping.Keycodes[i*width : (i+1)*width]
				if mods == 1<<i && slices.Contains(row, xproto.Keycode(numLock)) && !slices.ContainsFunc(row, func(code xproto.Keycode) bool { return code != 0 && code != xproto.Keycode(numLock) }) {
					return nil
				}
			}
		}
	}
	return errors.New("xorg: keyboard modifiers are active; release them before input")
}

func (d *xorgDesktop) keyInput(ctx context.Context, a action, m xorgKeymap) error {
	chords, err := m.chords(a)
	if err != nil {
		return err
	}
	if err := d.keyboardState(m); err != nil {
		return err
	}
	for batch := range slices.Chunk(chords, 16) {
		if err := ctx.Err(); err != nil {
			return err
		}
		down, err := d.keysDown()
		if err != nil {
			return err
		}
		if slices.ContainsFunc(down, func(b byte) bool { return b != 0 }) {
			return errors.New("xorg: keyboard input stopped: a key is held")
		}
		if err := d.sendKeyBatch(batch); err != nil {
			return err
		}
	}
	return nil
}

func (d *xorgDesktop) sendKeyBatch(chords [][]byte) error {
	type event struct {
		cookie xtest.FakeInputCookie
		code   byte
		down   bool
	}
	var events []event
	for _, chord := range chords {
		for _, code := range chord {
			events = append(events, event{xtest.FakeInputChecked(d.conn, xproto.KeyPress, code, 0, 0, 0, 0, 0), code, true})
		}
		for _, code := range slices.Backward(chord) {
			events = append(events, event{xtest.FakeInputChecked(d.conn, xproto.KeyRelease, code, 0, 0, 0, 0, 0), code, false})
		}
	}
	// Process all checked cookies behind one server round trip, not one per key event.
	_, err := xproto.GetInputFocus(d.conn).Reply()
	var held [256]bool
	for _, e := range events {
		if checkErr := e.cookie.Check(); checkErr != nil {
			err = errors.Join(err, checkErr)
		} else {
			held[e.code] = e.down
		}
	}
	if err != nil {
		for code, down := range held {
			if down {
				err = errors.Join(err, d.fakeInput(xproto.KeyRelease, byte(code), 0, image.Point{}))
			}
		}
		return fmt.Errorf("send Xorg keyboard batch: %w", err)
	}
	return nil
}

func (d *xorgDesktop) fakeInput(kind, code byte, root xproto.Window, p image.Point) error {
	err := xtest.FakeInputChecked(d.conn, kind, code, 0, root, int16(p.X), int16(p.Y), 0).Check() //nolint:gosec // G115: positions are zero or checked against 16-bit display dimensions.
	if err != nil {
		return fmt.Errorf("send XTEST input: %w", err)
	}
	return nil
}

func (d *xorgDesktop) pressButton(ctx context.Context, code byte, during func() error) (err error) {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := d.fakeInput(xproto.ButtonPress, code, 0, image.Point{}); err != nil {
		return err
	}
	defer func() { err = errors.Join(err, d.fakeInput(xproto.ButtonRelease, code, 0, image.Point{})) }()
	if during != nil {
		return during()
	}
	return nil
}

func (d *xorgDesktop) checkPointer(want image.Point) error {
	actual, err := d.cursor()
	if err != nil {
		return err
	}
	if actual != want {
		return errors.New("xorg: pointer moved, inspect the screen again")
	}
	return nil
}

func (d *xorgDesktop) move(ctx context.Context, to image.Point) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if !to.In(d.bounds) {
		return errors.New("pointer position is outside the Xorg desktop")
	}
	if err := d.fakeInput(xproto.MotionNotify, 0, d.screen.Root, to); err != nil {
		return err
	}
	return d.checkPointer(to)
}

func (d *xorgDesktop) checkEscape(escape byte) error {
	down, err := d.keysDown()
	if err != nil {
		return err
	}
	if escape != 0 && down[escape/8]&(1<<(escape%8)) != 0 {
		return errors.New("xorg: desktop input stopped: Escape held")
	}
	return nil
}

func (d *xorgDesktop) drag(ctx context.Context, from, to image.Point, escape byte) error {
	last := from
	for i := 1; i <= 16; i++ {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(16 * time.Millisecond):
		}
		if err := d.checkEscape(escape); err != nil {
			return err
		}
		if err := d.checkPointer(last); err != nil {
			return err
		}
		last = from.Add(to.Sub(from).Mul(i).Div(16))
		if err := d.move(ctx, last); err != nil {
			return err
		}
	}
	return nil
}

func (d *xorgDesktop) input(ctx context.Context, t target, a action, from, to image.Point) (image.Point, error) {
	if err := ctx.Err(); err != nil {
		return image.Point{}, err
	}
	if err := d.checkTarget(t); err != nil {
		return image.Point{}, err
	}
	if a.Window != "" || a.Ref != "" {
		return image.Point{}, errWindowScope
	}
	m, err := d.keymap()
	if err != nil {
		return image.Point{}, err
	}
	if a.Name == "type" || a.Name == "key" {
		return image.Point{}, d.keyInput(ctx, a, m)
	}
	return d.pointerInput(ctx, a, from, to, m)
}

func (d *xorgDesktop) pointerInput(ctx context.Context, a action, from, to image.Point, m xorgKeymap) (image.Point, error) {
	var button byte = 1
	var count = 1
	var during func() error
	escape, _ := m.lookup(0xff1b)
	switch a.Name {
	case "move", "click":
	case "right_click":
		button = 3
	case "double_click":
		count = 2
	case "scroll":
		if a.Steps == 0 || a.Steps > 20 || a.Steps < -20 {
			return image.Point{}, errors.New("scroll requires 1..20 signed steps")
		}
		button, count = 4, a.Steps
		if count < 0 {
			button, count = 5, -count
		}
	case "drag":
		if !to.In(d.bounds) {
			return image.Point{}, errors.New("drag destination is outside the Xorg desktop")
		}
		during = func() error { return d.drag(ctx, from, to, escape) }
	default:
		return image.Point{}, errors.New("unsupported Xorg input action")
	}
	if err := d.checkEscape(escape); err != nil {
		return image.Point{}, err
	}
	p, err := d.pointer()
	if err != nil {
		return image.Point{}, err
	}
	if p.Mask&(xproto.KeyButMaskButton1|xproto.KeyButMaskButton2|xproto.KeyButMaskButton3|xproto.KeyButMaskButton4|xproto.KeyButMaskButton5) != 0 {
		return image.Point{}, errors.New("xorg: desktop input stopped: a pointer button is held")
	}
	if err := d.move(ctx, from); err != nil {
		return image.Point{}, err
	}
	if a.Name == "move" {
		return from, nil
	}
	for range count {
		if err := d.checkPointer(from); err != nil {
			return image.Point{}, err
		}
		if err := d.pressButton(ctx, button, during); err != nil {
			return image.Point{}, err
		}
	}
	if a.Name == "drag" {
		return to, nil
	}
	return from, nil
}
