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
	"unicode"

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

func (m xorgKeymap) textChords(text string) [][]byte {
	chords := make([][]byte, 0, len(text))
	for _, r := range text {
		if r > '~' {
			return nil
		}
		stroke, err := m.stroke(xproto.Keysym(r)) //nolint:gosec // G115: validated printable ASCII.
		if err != nil {
			return nil
		}
		chords = append(chords, stroke)
	}
	return chords
}

func (m xorgKeymap) keyChord(key string) ([][]byte, error) {
	parts := strings.Split(strings.ToLower(key), "+")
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

// xgb does not generate XKB bindings.
func (d *xorgDesktop) xkbOpcode() (byte, error) {
	ext, err := xproto.QueryExtension(d.conn, uint16(len("XKEYBOARD")), "XKEYBOARD").Reply()
	if err != nil {
		return 0, fmt.Errorf("query Xorg keyboard extension: %w", err)
	}
	if ext == nil || !ext.Present {
		return 0, errors.New("xorg: keyboard input requires XKB")
	}
	r, err := d.xkbReply([]byte{ext.MajorOpcode, 0, 2, 0, 1, 0, 0, 0}) // XkbUseExtension, version 1.0
	if err != nil {
		return 0, fmt.Errorf("enable Xorg keyboard extension: %w", err)
	}
	if len(r) < 32 || r[1] == 0 {
		return 0, errors.New("xorg: keyboard input requires XKB 1.0")
	}
	return ext.MajorOpcode, nil
}

func (d *xorgDesktop) xkbReply(req []byte) ([]byte, error) {
	cookie := d.conn.NewCookie(true, true)
	d.conn.NewRequest(req, cookie)
	return cookie.Reply()
}

func (d *xorgDesktop) keyboardState(m xorgKeymap) (byte, error) {
	opcode, err := d.xkbOpcode()
	if err != nil {
		return 0, err
	}
	return d.xkbState(opcode, m)
}

func (d *xorgDesktop) xkbState(opcode byte, m xorgKeymap) (byte, error) {
	r, err := d.xkbReply([]byte{opcode, 4, 2, 0, 0, 1, 0, 0}) // XkbGetState, XkbUseCoreKbd
	if err != nil {
		return 0, fmt.Errorf("read Xorg keyboard state: %w", err)
	}
	if len(r) < 32 {
		return 0, errors.New("invalid Xorg keyboard state")
	}
	mods, group := r[8], r[12]
	if mods == 0 {
		return group, nil
	}
	// Num Lock does not change ordinary letters, punctuation or named keys.
	// Permit it only if its modifier slot does not also carry another key.
	numLock, _ := m.lookup(0xff7f)
	if numLock != 0 {
		mapping, err := xproto.GetModifierMapping(d.conn).Reply()
		if err != nil {
			return 0, fmt.Errorf("read Xorg modifier mapping: %w", err)
		}
		if mapping != nil && len(mapping.Keycodes) == 8*int(mapping.KeycodesPerModifier) {
			width := int(mapping.KeycodesPerModifier)
			for i := range 8 {
				row := mapping.Keycodes[i*width : (i+1)*width]
				if mods == 1<<i && slices.Contains(row, xproto.Keycode(numLock)) && !slices.ContainsFunc(row, func(code xproto.Keycode) bool { return code != 0 && code != xproto.Keycode(numLock) }) {
					return group, nil
				}
			}
		}
	}
	return 0, errors.New("xorg: keyboard modifiers are active; release them before input")
}

func (d *xorgDesktop) checkNoKeysDown() error {
	down, err := d.keysDown()
	if err != nil {
		return err
	}
	if slices.ContainsFunc(down, func(b byte) bool { return b != 0 }) {
		return errors.New("xorg: keyboard input stopped: a key is held")
	}
	return nil
}

func (d *xorgDesktop) keyInput(ctx context.Context, a action, m xorgKeymap) error {
	opcode, err := d.xkbOpcode()
	if err != nil {
		return err
	}
	group, err := d.xkbState(opcode, m)
	if err != nil {
		return err
	}
	var chords [][]byte
	if a.Name == "type" {
		if err := portableText(a.Text); err != nil {
			return err
		}
		if group == 0 {
			chords = m.textChords(a.Text)
		}
		if chords == nil {
			if err := d.checkNoKeysDown(); err != nil {
				return err
			}
			return d.insertText(ctx, m, a.Text)
		}
	} else {
		chords, err = m.keyChord(a.Key)
		if err != nil {
			return err
		}
		if group != 0 {
			for i, code := range chords[0] {
				editing := i == 1 && len(chords[0]) == 2 && xorgEditingShortcut(a.Key)
				if err := d.checkShortcutGroup(opcode, code, group, editing); err != nil {
					return err
				}
			}
		}
	}
	firstBatch := true
	for batch := range slices.Chunk(chords, 16) {
		if err := ctx.Err(); err != nil {
			return err
		}
		if !firstBatch {
			active, err := d.xkbState(opcode, m)
			if err != nil {
				return err
			}
			if active != group {
				return errors.New("xorg: keyboard input stopped: the active layout changed")
			}
		}
		firstBatch = false
		if err := d.checkNoKeysDown(); err != nil {
			return err
		}
		if err := d.sendKeyBatch(batch); err != nil {
			return err
		}
	}
	return nil
}

func xorgEditingShortcut(key string) bool {
	switch strings.ToLower(key) {
	case "ctrl+a", "ctrl+c", "ctrl+v", "control+a", "control+c", "control+v":
		// Toolkits such as GTK can use the primary group's physical key for
		// standard shortcuts when the active group is non-Latin.
		return true
	default:
		return false
	}
}

func (d *xorgDesktop) checkShortcutGroup(opcode, code, group byte, editing bool) error {
	// XkbGetMap: request the symbols for exactly one core keyboard key.
	const keySymsMask = 1 << 1
	var req [28]byte
	req[0], req[1], req[2], req[5] = opcode, 8, 7, 1
	req[8], req[12], req[13] = keySymsMask, code, 1
	r, err := d.xkbReply(req[:])
	if err != nil {
		return fmt.Errorf("read Xorg shortcut key groups: %w", err)
	}
	const symbols = 48 // 40-byte GetMap reply header, then 8-byte key descriptor.
	if len(r) < symbols || xgb.Get16(r[12:]) != keySymsMask || r[17] != code || r[20] != 1 {
		return errors.New("invalid Xorg shortcut key map")
	}
	groups, width, count := r[44]&0x0f, int(r[45]), int(xgb.Get16(r[46:]))
	if groups == 0 || width == 0 || count != width*int(groups) || len(r) < symbols+4*count {
		return errors.New("invalid Xorg shortcut key group")
	}
	// Single-group keys (Backspace, modifiers) do not depend on the layout.
	if groups == 1 {
		return nil
	}
	if group >= groups {
		return errors.New("xorg: ambiguous shortcut key group")
	}
	for i := range min(width, 2) {
		sym := xgb.Get32(r[symbols+4*(int(group)*width+i):])
		if sym == xgb.Get32(r[symbols+4*i:]) {
			continue
		}
		if !editing || !xorgCyrillicKeysym(sym) {
			return errors.New("xorg: key meaning differs in the active layout")
		}
	}
	return nil
}

func xorgCyrillicKeysym(sym uint32) bool {
	const unicodeKeysym = 0x01000000
	return sym >= 0x06a1 && sym <= 0x06ff || sym >= unicodeKeysym && sym <= unicodeKeysym+unicode.MaxRune &&
		unicode.Is(unicode.Cyrillic, rune(sym-unicodeKeysym))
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
