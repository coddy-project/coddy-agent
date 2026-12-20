//go:build computeruse && linux && !android

package computeruse

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/godbus/dbus/v5"
	"github.com/jezek/xgb/res"
	"github.com/jezek/xgb/xproto"
)

const (
	xorgAccessible = "org.a11y.atspi.Accessible"
	xorgText       = "org.a11y.atspi.Text"
	xorgEditable   = "org.a11y.atspi.EditableText"
)

type xorgAccessibleRef struct {
	Name string
	Path dbus.ObjectPath
}

func xorgAccessibilityBus(ctx context.Context) (*dbus.Conn, error) {
	local := func(address string) bool {
		return strings.HasPrefix(address, "unix:") && !strings.Contains(address, ";")
	}
	address := os.Getenv("DBUS_SESSION_BUS_ADDRESS")
	if !local(address) {
		return nil, errors.New("a local D-Bus session is required")
	}
	session, err := dbus.Connect(address, dbus.WithContext(ctx))
	if err != nil {
		return nil, err
	}
	defer session.Close() //nolint:errcheck // Closing a read-only discovery connection cannot change its result.
	if err := session.Object("org.a11y.Bus", "/org/a11y/bus").CallWithContext(ctx, "org.a11y.Bus.GetAddress", 0).Store(&address); err != nil {
		return nil, err
	}
	if !local(address) {
		return nil, errors.New("the accessibility bus is not local")
	}
	return dbus.Connect(address, dbus.WithContext(ctx))
}

func (d *xorgDesktop) inputFocus() (xproto.Window, error) {
	r, err := xproto.GetInputFocus(d.conn).Reply()
	if err != nil {
		return 0, err
	}
	if r == nil || r.Focus == xproto.WindowNone || r.Focus == xproto.Window(xproto.InputFocusPointerRoot) || r.Focus == d.screen.Root {
		return 0, errors.New("no focused application window")
	}
	return r.Focus, nil
}

func (d *xorgDesktop) focusPID(focus xproto.Window) (uint32, error) {
	if err := res.Init(d.conn); err != nil {
		return 0, err
	}
	r, err := res.QueryClientIds(d.conn, 1, []res.ClientIdSpec{{Client: uint32(focus), Mask: res.ClientIdMaskLocalClientPID}}).Reply()
	if err != nil {
		return 0, err
	}
	if r != nil {
		for _, id := range r.Ids {
			if id.Spec.Mask == res.ClientIdMaskLocalClientPID && len(id.Value) == 1 && id.Value[0] != 0 {
				return id.Value[0], nil
			}
		}
	}
	return 0, errors.New("cannot identify the process owning the focused X window")
}

func accessibilityState(ctx context.Context, obj dbus.BusObject) (uint32, error) {
	var state []uint32
	if err := obj.CallWithContext(ctx, xorgAccessible+".GetState", 0).Store(&state); err != nil {
		return 0, err
	}
	if len(state) != 2 {
		return 0, errors.New("invalid accessibility state")
	}
	return state[0], nil
}

func xorgAccessibleState(ctx context.Context, obj dbus.BusObject) (focused, editable bool, err error) {
	state, err := accessibilityState(ctx, obj)
	if err != nil {
		return false, false, err
	}
	// AT-SPI state enum positions. The field must be editable, enabled and sensitive.
	const mask = 1<<7 | 1<<8 | 1<<24
	return state&(1<<12) != 0, state&mask == mask, nil
}

func xorgFocusedEditable(ctx context.Context, bus *dbus.Conn, pid uint32) (dbus.BusObject, error) {
	var apps []xorgAccessibleRef
	registry := bus.Object("org.a11y.atspi.Registry", "/org/a11y/atspi/accessible/root")
	if err := registry.CallWithContext(ctx, xorgAccessible+".GetChildren", 0).Store(&apps); err != nil {
		return nil, err
	}
	var queue []xorgAccessibleRef
	for _, app := range apps {
		if !strings.HasPrefix(app.Name, ":") || !app.Path.IsValid() {
			continue
		}
		var appPID uint32
		if err := bus.BusObject().CallWithContext(ctx, "org.freedesktop.DBus.GetConnectionUnixProcessID", 0, app.Name).Store(&appPID); err != nil {
			continue // Registry entries can disappear as unrelated applications exit.
		}
		if appPID == pid {
			queue = append(queue, app)
		}
	}
	field, err := accessibleFocusedEditable(ctx, bus, queue, true)
	if err == nil && field == nil {
		return nil, errors.New("no focused accessibility-enabled editable field in the active X window's process")
	}
	return field, err
}

func accessibleFocusedEditable(ctx context.Context, bus *dbus.Conn, queue []xorgAccessibleRef, pruneEditable bool) (dbus.BusObject, error) {
	const maxNodes = 512
	seen := make(map[xorgAccessibleRef]bool)
	var field dbus.BusObject
	for len(queue) > 0 {
		ref := queue[0]
		queue = queue[1:]
		if seen[ref] {
			continue
		}
		if len(seen) == maxNodes {
			return nil, errors.New("focused application's accessibility tree is too large")
		}
		seen[ref] = true
		obj := bus.Object(ref.Name, ref.Path)
		focused, editable, err := xorgAccessibleState(ctx, obj)
		if err != nil {
			return nil, err
		}
		if focused && editable {
			if field != nil {
				return nil, errors.New("more than one editable field reports focus")
			}
			field = obj
			if pruneEditable {
				continue
			}
		}
		var children []xorgAccessibleRef
		if err := obj.CallWithContext(ctx, xorgAccessible+".GetChildren", 0).Store(&children); err != nil {
			return nil, err
		}
		for _, child := range children {
			if child.Name == ref.Name && child.Path.IsValid() && child.Path != "/org/a11y/atspi/null" && !seen[child] {
				if len(queue) >= maxNodes {
					return nil, errors.New("focused application's accessibility tree is too large")
				}
				queue = append(queue, child)
			}
		}
	}
	return field, nil
}

func xorgInsertionPoint(ctx context.Context, field dbus.BusObject) (int32, error) {
	var selections int32
	if err := field.CallWithContext(ctx, xorgText+".GetNSelections", 0).Store(&selections); err != nil {
		return 0, err
	}
	if selections != 0 {
		return 0, errors.New("clear the text selection before layout-independent typing")
	}
	var caret dbus.Variant
	if err := field.CallWithContext(ctx, "org.freedesktop.DBus.Properties.Get", 0, xorgText, "CaretOffset").Store(&caret); err != nil {
		return 0, err
	}
	position, ok := caret.Value().(int32)
	if !ok || position < 0 {
		return 0, errors.New("the focused field has no usable text caret")
	}
	return position, nil
}

func (d *xorgDesktop) insertText(ctx context.Context, m xorgKeymap, text string) error {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	if err := d.insertAccessibleText(ctx, m, text); err != nil {
		return fmt.Errorf("xorg: layout-independent typing: %w", err)
	}
	return nil
}

func (d *xorgDesktop) insertAccessibleText(ctx context.Context, m xorgKeymap, text string) error {
	focus, err := d.inputFocus()
	if err != nil {
		return err
	}
	pid, err := d.focusPID(focus)
	if err != nil {
		return err
	}
	bus, err := xorgAccessibilityBus(ctx)
	if err != nil {
		return err
	}
	defer bus.Close() //nolint:errcheck // Closing the bus does not change the insertion result.
	field, err := xorgFocusedEditable(ctx, bus, pid)
	if err != nil {
		return err
	}
	if _, err := d.keyboardState(m); err != nil {
		return err
	}
	if err := d.checkNoKeysDown(); err != nil {
		return err
	}
	if focused, editable, err := xorgAccessibleState(ctx, field); err != nil {
		return err
	} else if !focused || !editable {
		return errors.New("the editable field lost focus")
	}
	position, err := xorgInsertionPoint(ctx, field)
	if err != nil {
		return err
	}
	if current, err := d.inputFocus(); err != nil {
		return err
	} else if current != focus {
		return errors.New("the active X window changed")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return insertAccessibleText(ctx, field, position, text)
}

func insertAccessibleText(ctx context.Context, field dbus.BusObject, position int32, text string) error {
	// AT-SPI offsets are characters; the InsertText length is in UTF-8 bytes.
	var inserted bool
	if err := field.CallWithContext(ctx, xorgEditable+".InsertText", 0, position, text, int32(len(text))).Store(&inserted); err != nil { //nolint:gosec // G115: portableText bounds input to 256 runes.
		return fmt.Errorf("text insertion was not confirmed: %w", err)
	}
	if !inserted {
		return errors.New("the focused field declined text insertion")
	}
	return nil
}
