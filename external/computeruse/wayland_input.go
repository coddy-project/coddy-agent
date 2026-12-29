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
	"unicode/utf8"
)

func (d *waylandDriver) input(ctx context.Context, _ target, a action, from, to image.Point) (image.Point, error) {
	if err := ctx.Err(); err != nil {
		return d.pointer, err
	}
	required := uint32(2)
	if a.Name == "type" || a.Name == "key" {
		required = 1
	}
	if d.broken || d.devices&required == 0 {
		return d.pointer, errors.New("sending Wayland input requires a live stream and consent for the requested devices")
	}
	switch a.Name {
	case "type":
		if err := portableText(a.Text); err != nil {
			return d.pointer, err
		}
		if len(a.Text) != utf8.RuneCountInString(a.Text) {
			return d.pointer, d.insertWaylandText(ctx, a.Text)
		}
		for _, r := range a.Text {
			if err := d.press(ctx, "NotifyKeyboardKeysym", []int32{r}, nil); err != nil {
				return d.pointer, err
			}
		}
		return d.pointer, nil
	case "key":
		var keys []int32
		parts := strings.Split(a.Key, "+")
		if len(parts) > 4 {
			return d.pointer, errors.New("use at most four keys")
		}
		for _, part := range parts {
			key, ok := portableKey(strings.ToLower(strings.TrimSpace(part)))
			if !ok || key > 0xffff {
				return d.pointer, fmt.Errorf("invalid key %q", part)
			}
			if slices.Contains(keys, int32(key)) {
				return d.pointer, fmt.Errorf("duplicate key %q", part)
			}
			keys = append(keys, int32(key))
		}
		if len(keys) == 2 && keys[0] == 0xffe3 { // Control_L
			// GTK matches editing accelerators by physical key even when
			// the active layout cannot map the corresponding Latin keysym.
			var code int32
			switch keys[1] {
			case 'a':
				code = 30
			case 'c':
				code = 46
			case 'v':
				code = 47
			}
			if code != 0 {
				return d.pointer, d.press(ctx, "NotifyKeyboardKeycode", []int32{29, code}, nil)
			}
		}
		return d.pointer, d.press(ctx, "NotifyKeyboardKeysym", keys, nil)
	case "click", "double_click", "right_click", "drag", "move", "scroll":
	default:
		return d.pointer, errors.New("unsupported Wayland action")
	}
	if err := d.move(ctx, from); err != nil {
		return d.pointer, err
	}
	switch a.Name {
	case "move":
		return d.pointer, nil
	case "scroll":
		// The portal's positive vertical axis points down. Script steps point up.
		return d.pointer, d.portal.notify(ctx, d.session, "NotifyPointerAxisDiscrete", uint32(0), -int32(a.Steps)) //nolint:gosec // G115: validate bounds steps to +/-20.
	}
	button := int32(0x110) // Linux BTN_LEFT
	if a.Name == "right_click" {
		button++
	}
	var drag func() error
	if a.Name == "drag" {
		drag = func() error { return d.move(ctx, to) }
	}
	err := d.press(ctx, "NotifyPointerButton", []int32{button}, drag)
	if err == nil && a.Name == "double_click" {
		err = d.press(ctx, "NotifyPointerButton", []int32{button}, nil)
	}
	return d.pointer, err
}

func (d *waylandDriver) move(ctx context.Context, p image.Point) error {
	if !p.In(d.bounds) {
		return errors.New("outside shared monitor")
	}
	if err := d.portal.notify(ctx, d.session, "NotifyPointerMotionAbsolute", d.stream, float64(p.X), float64(p.Y)); err != nil {
		return err
	}
	d.pointer = p
	return nil
}

func (d *waylandDriver) press(ctx context.Context, method string, keys []int32, held func() error) (err error) {
	pressed := 0
	defer func() {
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Second)
		defer cancel()
		for i := pressed - 1; i >= 0; i-- {
			err = errors.Join(err, d.portal.notify(cleanup, d.session, method, keys[i], uint32(0)))
		}
	}()
	for _, key := range keys {
		if err = ctx.Err(); err != nil {
			return err
		}
		// If the reply is lost, the compositor may still have seen the press.
		pressed++
		if err = d.portal.notify(ctx, d.session, method, key, uint32(1)); err != nil {
			return err
		}
	}
	if held != nil {
		return held()
	}
	return nil
}
