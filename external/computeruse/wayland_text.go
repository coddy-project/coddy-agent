//go:build computeruse && linux && !android

package computeruse

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/godbus/dbus/v5"
)

type waylandTextTarget struct {
	window, field xorgAccessibleRef
	caret         int32
}

func guardedWaylandText(ctx context.Context, grant func(context.Context) error, snapshot func(context.Context) (waylandTextTarget, error), write func(context.Context, waylandTextTarget) error) error {
	if err := grant(ctx); err != nil {
		return err
	}
	before, err := snapshot(ctx)
	if err != nil {
		return err
	}
	current, err := snapshot(ctx)
	if err != nil {
		return err
	}
	if current != before {
		return errors.New("the active window, focused field or caret changed")
	}
	if err := grant(ctx); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return write(ctx, current)
}

func (d *waylandDriver) insertWaylandText(ctx context.Context, text string) error {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	p, ok := d.portal.(interface {
		keyboardSessionActive(context.Context, dbus.ObjectPath) error
	})
	if !ok {
		return errors.New("cannot confirm active Wayland keyboard permission")
	}
	var bus *dbus.Conn
	defer func() {
		if bus != nil {
			_ = bus.Close()
		}
	}()
	err := guardedWaylandText(ctx, func(ctx context.Context) error {
		return p.keyboardSessionActive(ctx, d.session)
	}, func(ctx context.Context) (waylandTextTarget, error) {
		if bus == nil {
			var err error
			bus, err = xorgAccessibilityBus(ctx)
			if err != nil {
				return waylandTextTarget{}, err
			}
		}
		return findWaylandTextTarget(ctx, bus)
	}, func(ctx context.Context, target waylandTextTarget) error {
		return insertAccessibleText(ctx, bus.Object(target.field.Name, target.field.Path), target.caret, text)
	})
	if err != nil {
		return fmt.Errorf("wayland: layout-independent typing: %w", err)
	}
	return nil
}

func findWaylandTextTarget(ctx context.Context, bus *dbus.Conn) (waylandTextTarget, error) {
	var result waylandTextTarget
	children := func(obj dbus.BusObject) ([]xorgAccessibleRef, error) {
		var refs []xorgAccessibleRef
		err := obj.CallWithContext(ctx, xorgAccessible+".GetChildren", 0).Store(&refs)
		return refs, err
	}
	apps, err := children(bus.Object("org.a11y.atspi.Registry", "/org/a11y/atspi/accessible/root"))
	if err != nil {
		return result, err
	}
	const maxWindows = 128
	if len(apps) > maxWindows {
		return result, errors.New("too many accessibility applications to verify focus")
	}
	windows := 0
	seen := make(map[xorgAccessibleRef]bool)
	for _, app := range apps {
		if !strings.HasPrefix(app.Name, ":") || !app.Path.IsValid() {
			return result, errors.New("invalid accessibility application")
		}
		roots, err := children(bus.Object(app.Name, app.Path))
		if err != nil {
			return result, err
		}
		for _, ref := range roots {
			if ref.Name != app.Name || !ref.Path.IsValid() || ref.Path == "/org/a11y/atspi/null" {
				return result, errors.New("invalid accessibility window")
			}
			if seen[ref] {
				continue
			}
			seen[ref] = true
			windows++
			if windows > maxWindows {
				return result, errors.New("too many accessibility windows to verify focus")
			}
			state, err := accessibilityState(ctx, bus.Object(ref.Name, ref.Path))
			if err != nil {
				return result, err
			}
			const activeShowingVisible = 1<<1 | 1<<25 | 1<<30
			const invalid = 1<<6 | 1<<15 | 1<<27
			if state&activeShowingVisible != activeShowingVisible || state&invalid != 0 {
				continue
			}
			if result.window.Name != "" {
				return result, errors.New("multiple active accessibility windows")
			}
			result.window = ref
		}
	}
	if result.window.Name == "" {
		return result, errors.New("no active accessibility window")
	}
	field, err := accessibleFocusedEditable(ctx, bus, []xorgAccessibleRef{result.window}, false)
	if err != nil {
		return result, err
	}
	if field == nil {
		return result, errors.New("no focused accessibility-enabled editable field in the active window")
	}
	result.field = xorgAccessibleRef{field.Destination(), field.Path()}
	result.caret, err = xorgInsertionPoint(ctx, field)
	return result, err
}
