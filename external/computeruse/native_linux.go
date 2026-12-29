//go:build computeruse && linux && !android

package computeruse

import (
	"context"
	"errors"
	"os"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/godbus/dbus/v5"
)

const NativeAvailable = true

func openNative(ctx context.Context) (driver, func(), error) {
	if strings.EqualFold(os.Getenv("XDG_SESSION_TYPE"), "wayland") || os.Getenv("WAYLAND_DISPLAY") != "" {
		return openWayland(ctx)
	}
	if os.Getenv("DISPLAY") == "" {
		if managerHasWayland(ctx) {
			return openWayland(ctx)
		}
		if err := ctx.Err(); err != nil {
			return nil, nil, err
		}
		return nil, nil, errors.New("computer_use requires a graphical desktop session")
	}
	l, _ := ctx.Value(leaseKey{}).(*lease)
	if l == nil {
		return openXorg(ctx)
	}
	if l.platform != nil {
		if _, ok := l.platform.(*xorgDesktop); !ok {
			return nil, nil, errors.New("desktop backend changed during script")
		}
		return l.platform, func() {}, nil
	}
	d, closeDriver, err := openXorg(ctx)
	if err != nil {
		return nil, nil, err
	}
	l.platform, l.cleanup = d, closeDriver
	return d, func() {}, nil
}

// A user service can start before the compositor imports its environment.
// Probe only the existing user bus and never install its values in the process.
func managerHasWayland(ctx context.Context) bool {
	address, err := localSessionBusAddress()
	if err != nil {
		return false
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	conn, err := dbus.Connect(address, dbus.WithContext(ctx))
	if err != nil {
		return false
	}
	manager := conn.Object("org.freedesktop.systemd1", "/org/freedesktop/systemd1")
	var reply dbus.Variant
	err = manager.CallWithContext(ctx, "org.freedesktop.DBus.Properties.Get", dbus.FlagNoAutoStart,
		"org.freedesktop.systemd1.Manager", "Environment").Store(&reply)
	if closeErr := conn.Close(); err != nil || closeErr != nil {
		return false
	}
	env, _ := reply.Value().([]string)
	for _, entry := range env {
		key, value, ok := strings.Cut(entry, "=")
		if ok && ((key == "WAYLAND_DISPLAY" && value != "") || (key == "XDG_SESSION_TYPE" && strings.EqualFold(value, "wayland"))) {
			return true
		}
	}
	return false
}

// X11 and the RemoteDesktop portal both accept X key symbols.
var namedKeysyms = map[string]uint32{
	"ctrl": 0xffe3, "control": 0xffe3, "shift": 0xffe1, "alt": 0xffe9, "super": 0xffeb, "win": 0xffeb,
	"backspace": 0xff08, "tab": 0xff09, "enter": 0xff0d, "return": 0xff0d, "esc": 0xff1b, "escape": 0xff1b, "space": 32,
	"home": 0xff50, "left": 0xff51, "up": 0xff52, "right": 0xff53, "down": 0xff54, "pageup": 0xff55, "pagedown": 0xff56, "end": 0xff57, "insert": 0xff63, "delete": 0xffff,
	"plus": '+', "minus": '-', "period": '.', "comma": ',', "slash": '/',
	"f1": 0xffbe, "f2": 0xffbf, "f3": 0xffc0, "f4": 0xffc1, "f5": 0xffc2, "f6": 0xffc3, "f7": 0xffc4, "f8": 0xffc5, "f9": 0xffc6, "f10": 0xffc7, "f11": 0xffc8, "f12": 0xffc9,
}

func portableKey(name string) (uint32, bool) {
	if len(name) == 1 && name[0] >= 32 && name[0] <= 126 {
		return uint32(name[0]), true
	}
	v, ok := namedKeysyms[strings.ToLower(name)]
	return v, ok
}

func portableText(text string) error {
	if text == "" || !utf8.ValidString(text) || utf8.RuneCountInString(text) > 256 || strings.IndexFunc(text, unicode.IsControl) >= 0 {
		return errors.New("type requires 1..256 Unicode characters without control codes")
	}
	return nil
}
