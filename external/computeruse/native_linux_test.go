//go:build computeruse && linux && !android

package computeruse

import (
	"bytes"
	"image/png"
	"testing"
)

func TestLinuxDesktopLease(t *testing.T) {
	t.Setenv("DISPLAY", startXorgTestDisplay(t))
	t.Setenv("XAUTHORITY", t.TempDir()+"/Xauthority")
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", "")
	t.Setenv("XDG_SESSION_TYPE", "x11")
	t.Setenv("WAYLAND_DISPLAY", "wayland-test")
	if _, closeDriver, err := openNative(t.Context()); err == nil {
		closeDriver()
		t.Fatal("Wayland denial fell back to X11")
	}
	t.Setenv("WAYLAND_DISPLAY", "")
	ctx, release, err := Acquire(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	ctx = WithWaylandSession(ctx, func() (*WaylandSession, error) { t.Fatal("Xorg initialized Wayland"); return nil, nil })
	first, closeFirst, err := openNative(ctx)
	if err != nil {
		t.Fatal(err)
	}
	closeFirst()
	second, closeSecond, err := openNative(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer closeSecond()
	if first != second {
		t.Fatal("reconnected to Xorg in the same script")
	}
	_, data, err := RunNative(ctx, `{"action":"screenshot","region":{"x":7,"y":11,"width":80,"height":60}}`)
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := png.DecodeConfig(bytes.NewReader(data))
	if err != nil || cfg.Width != 80 || cfg.Height != 60 {
		t.Fatalf("cropped screenshot: %+v, %v", cfg, err)
	}
}
