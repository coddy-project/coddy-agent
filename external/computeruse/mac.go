//go:build computeruse && darwin && !ios

package computeruse

import (
	"context"
	"errors"
	"fmt"
	"image"
	"math"
	"strings"
)

const NativeAvailable = true

type macDriver struct {
	portableDriver
	sys     macSystem
	display macDisplay
}

func openNative(ctx context.Context) (driver, func(), error) {
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	l, _ := ctx.Value(leaseKey{}).(*lease)
	if l != nil && l.platform != nil {
		d, ok := l.platform.(*macDriver)
		if !ok {
			return nil, nil, errors.New("desktop backend changed during script")
		}
		return d, func() {}, nil
	}
	sys, closeSystem, err := openMacSystem()
	if err != nil {
		return nil, nil, err
	}
	d, err := startMac(ctx, sys)
	if err != nil {
		closeSystem()
		return nil, nil, err
	}
	if l == nil {
		return d, closeSystem, nil
	}
	l.platform = d
	l.cleanup = closeSystem
	return d, func() {}, nil
}

func startMac(ctx context.Context, sys macSystem) (*macDriver, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if sys == nil {
		return nil, errors.New("macOS desktop backend is unavailable")
	}
	displays, err := sys.displays()
	if err != nil {
		return nil, fmt.Errorf("reading macOS displays: %w", err)
	}
	if len(displays) != 1 {
		return nil, errors.New("macOS backend must expose exactly the primary display")
	}
	display := displays[0]
	if display.bounds.Empty() || display.scaleX <= 0 || display.scaleY <= 0 || math.IsNaN(display.scaleX) || math.IsNaN(display.scaleY) {
		return nil, errors.New("macOS reported an invalid display geometry")
	}
	return &macDriver{portableDriver: portableDriver{bounds: display.bounds}, sys: sys, display: display}, nil
}

// A display reconfiguration invalidates every cached point mapping. Refuse
// input rather than clicking or cropping at coordinates of the old topology.
func (d *macDriver) checkGeometry() error {
	displays, err := d.sys.displays()
	if err != nil {
		return fmt.Errorf("checking macOS display geometry: %w", err)
	}
	if len(displays) != 1 || displays[0] != d.display {
		return errors.New("macOS display geometry changed, start a new script")
	}
	return nil
}

func (d *macDriver) requireInputConsent() error {
	trusted, err := d.sys.accessibilityTrusted()
	if err != nil {
		return fmt.Errorf("checking Accessibility consent: %w", err)
	}
	if !trusted {
		return errors.New("computer_use requires Accessibility permission for Coddy")
	}
	return nil
}

func (d *macDriver) requireCaptureConsent() error {
	allowed, err := d.sys.screenCaptureAllowed()
	if err != nil {
		return fmt.Errorf("checking Screen Recording consent: %w", err)
	}
	if !allowed {
		return errors.New("computer_use requires Screen Recording permission for Coddy")
	}
	return nil
}

func (d *macDriver) cursor() (image.Point, error) {
	if err := d.checkGeometry(); err != nil {
		return image.Point{}, err
	}
	p, err := d.sys.cursor()
	if err != nil {
		return image.Point{}, err
	}
	return image.Pt(int(math.Floor(p.X)), int(math.Floor(p.Y))), nil
}

func macCGPoint(p image.Point) cgPoint {
	return cgPoint{X: float64(p.X), Y: float64(p.Y)}
}

func (d *macDriver) input(ctx context.Context, _ target, a action, from, to image.Point) (image.Point, error) {
	if err := ctx.Err(); err != nil {
		return image.Point{}, err
	}
	if err := d.checkGeometry(); err != nil {
		return image.Point{}, err
	}
	if err := d.requireInputConsent(); err != nil {
		return image.Point{}, err
	}
	switch a.Name {
	case "type":
		for _, chunk := range macTextChunks(a.Text) {
			if err := ctx.Err(); err != nil {
				return image.Point{}, err
			}
			if err := d.sys.unicode(chunk); err != nil {
				return image.Point{}, err
			}
		}
		return image.Point{}, nil
	case "key":
		codes, err := macKeyChord(a.Key)
		if err != nil {
			return image.Point{}, err
		}
		return image.Point{}, d.pressKeys(ctx, codes)
	case "move", "scroll", "click", "right_click", "double_click", "drag":
	default:
		return image.Point{}, errors.New("unsupported macOS action")
	}
	if err := ctx.Err(); err != nil {
		return image.Point{}, err
	}
	if !from.In(d.bounds) || a.Name == "drag" && !to.In(d.bounds) {
		return image.Point{}, errors.New("outside macOS desktop")
	}
	if err := d.sys.mouse(macEventMouseMoved, macCGPoint(from), macMouseButtonLeft, 0); err != nil {
		return image.Point{}, err
	}
	switch a.Name {
	case "move":
		return from, nil
	case "scroll":
		if err := d.sys.scroll(int32(a.Steps)); err != nil { //nolint:gosec // G115: validate bounds steps to +/-20.
			return image.Point{}, err
		}
		return from, nil
	}
	button := uint32(macMouseButtonLeft)
	down, up := uint32(macEventLeftMouseDown), uint32(macEventLeftMouseUp)
	if a.Name == "right_click" {
		button = macMouseButtonRight
		down, up = macEventRightMouseDown, macEventRightMouseUp
	}
	if err := ctx.Err(); err != nil {
		return image.Point{}, err
	}
	if err := d.sys.mouse(down, macCGPoint(from), button, 1); err != nil {
		return image.Point{}, err
	}
	released := false
	clickState := int64(1)
	defer func() {
		if !released {
			_ = d.sys.mouse(up, macCGPoint(from), button, clickState)
		}
	}()
	if a.Name == "drag" {
		if err := ctx.Err(); err != nil {
			return image.Point{}, err
		}
		if err := d.sys.mouse(macEventLeftMouseDragged, macCGPoint(to), button, 0); err != nil {
			return image.Point{}, err
		}
	}
	if err := ctx.Err(); err != nil {
		return image.Point{}, err
	}
	endpoint := from
	if a.Name == "drag" {
		endpoint = to
	}
	if err := d.sys.mouse(up, macCGPoint(endpoint), button, 1); err != nil {
		return image.Point{}, err
	}
	released = true
	if a.Name == "double_click" {
		if err := ctx.Err(); err != nil {
			return image.Point{}, err
		}
		if err := d.sys.mouse(down, macCGPoint(from), button, 2); err != nil {
			return image.Point{}, err
		}
		released = false
		clickState = 2
		if err := d.sys.mouse(up, macCGPoint(from), button, 2); err != nil {
			return image.Point{}, err
		}
		released = true
	}
	return endpoint, nil
}

func (d *macDriver) pressKeys(ctx context.Context, codes []uint16) (err error) {
	var flags uint64
	pressed := 0
	defer func() {
		for i := pressed - 1; i >= 0; i-- {
			flags &^= macModifierFlags[codes[i]]
			err = errors.Join(err, d.sys.key(codes[i], false, flags))
		}
	}()
	for _, code := range codes {
		if err = ctx.Err(); err != nil {
			return err
		}
		flags |= macModifierFlags[code]
		pressed++
		if err = d.sys.key(code, true, flags); err != nil {
			return err
		}
	}
	return nil
}

// CGEventKeyboardSetUnicodeString accepts a short UTF-16 buffer. Chunking by
// UTF-16 code units keeps surrogate pairs intact without reducing text to ASCII.
func macTextChunks(text string) []string {
	var chunks []string
	start := 0
	units := 0
	for i, r := range text {
		n := 1
		if r > 0xffff {
			n = 2
		}
		if units+n > 20 {
			chunks = append(chunks, text[start:i])
			start = i
			units = 0
		}
		units += n
	}
	if start < len(text) {
		chunks = append(chunks, text[start:])
	}
	return chunks
}

// Quartz flags for Command, Shift, Option and Control, keyed by virtual key code.
var macModifierFlags = map[uint16]uint64{55: 1 << 20, 56: 1 << 17, 58: 1 << 19, 59: 1 << 18}

func macKeyChord(chord string) ([]uint16, error) {
	parts := strings.Split(strings.ToLower(chord), "+")
	if len(parts) > 4 {
		return nil, errors.New("use at most four keys")
	}
	codes := make([]uint16, 0, len(parts))
	seen := map[uint16]bool{}
	for _, part := range parts {
		part = strings.TrimSpace(part)
		code, ok := macKeyCodes[part]
		if !ok && len(part) == 1 {
			code, ok = macCharacterKeyCodes[part[0]]
		}
		if !ok || seen[code] {
			return nil, fmt.Errorf("invalid key %q", part)
		}
		seen[code] = true
		codes = append(codes, code)
	}
	return codes, nil
}

const (
	macEventLeftMouseDown    = 1
	macEventLeftMouseUp      = 2
	macEventRightMouseDown   = 3
	macEventRightMouseUp     = 4
	macEventMouseMoved       = 5
	macEventLeftMouseDragged = 6

	macMouseEventClickState = 1
	macMouseButtonLeft      = 0
	macMouseButtonRight     = 1
)

// Virtual key codes in the ANSI layout, as declared by HIToolbox Events.h.
var macKeyCodes = map[string]uint16{
	"ctrl": 59, "control": 59, "shift": 56, "alt": 58, "option": 58,
	"cmd": 55, "command": 55, "super": 55, "win": 55,
	"backspace": 51, "tab": 48, "enter": 36, "return": 36, "esc": 53, "escape": 53, "space": 49,
	"home": 115, "left": 123, "up": 126, "right": 124, "down": 125,
	"pageup": 116, "pagedown": 121, "end": 119, "delete": 117,
	"f1": 122, "f2": 120, "f3": 99, "f4": 118, "f5": 96, "f6": 97,
	"f7": 98, "f8": 100, "f9": 101, "f10": 109, "f11": 103, "f12": 111,
	"plus": 24, "minus": 27, "period": 47, "comma": 43, "slash": 44,
}

var macCharacterKeyCodes = map[byte]uint16{
	'a': 0, 's': 1, 'd': 2, 'f': 3, 'h': 4, 'g': 5, 'z': 6, 'x': 7, 'c': 8, 'v': 9,
	'b': 11, 'q': 12, 'w': 13, 'e': 14, 'r': 15, 'y': 16, 't': 17,
	'1': 18, '2': 19, '3': 20, '4': 21, '6': 22, '5': 23, '=': 24, '9': 25, '7': 26, '-': 27, '8': 28, '0': 29,
	']': 30, 'o': 31, 'u': 32, '[': 33, 'i': 34, 'p': 35, 'l': 37, 'j': 38, '\'': 39, 'k': 40,
	';': 41, '\\': 42, ',': 43, '/': 44, 'n': 45, 'm': 46, '.': 47, '`': 50,
}
