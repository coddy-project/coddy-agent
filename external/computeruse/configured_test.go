//go:build computeruse

package computeruse

import (
	"encoding/json"
	"image"
	"runtime"
	"testing"
)

func TestConfiguredScalingAndPermissions(t *testing.T) {
	opts := DefaultOptions()
	opts.Resolution = image.Pt(800, 800)
	opts.SettleTimeoutMS = 0
	d := &fakeDesktop{target: target{bounds: image.Rect(0, 0, 3200, 1600)}}
	a, err := parseAction(t.Context(), `{"action":"click","region":{"x":200,"y":100,"width":200,"height":100},"x":100,"y":50}`)
	if err != nil {
		t.Fatal(err)
	}
	header, _, err := performConfigured(t.Context(), d, a, opts)
	var f frame
	if err != nil || json.Unmarshal([]byte(header), &f) != nil || f.Width != 800 || f.Height != 400 || d.from != image.Pt(900, 450) {
		t.Fatalf("header=%s point=%v err=%v", header, d.from, err)
	}
	opts.AllowMouse = false
	if _, _, err := performConfigured(t.Context(), d, a, opts); err == nil {
		t.Fatal("mouse action allowed")
	}
	opts.AllowKeyboard = false
	if _, _, err := performConfigured(t.Context(), d, action{Name: "focus", Window: "Notes"}, opts); err == nil {
		t.Fatal("focus allowed in observation-only mode")
	}
}

func TestBackendRejectsXWayland(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("Linux session")
	}
	t.Setenv("DISPLAY", ":1")
	t.Setenv("WAYLAND_DISPLAY", "wayland-0")
	t.Setenv("XDG_SESSION_TYPE", "wayland")
	if err := checkBackend("xorg"); err == nil {
		t.Fatal("xorg accepted under Wayland")
	}
	if err := checkBackend("native"); err == nil {
		t.Fatal("native accepted on Linux")
	}
	if err := checkBackend("wayland"); err != nil {
		t.Fatal(err)
	}
}

func TestConfiguredRejectsDisabledActionsBeforeDesktop(t *testing.T) {
	opts := DefaultOptions()
	opts.AllowMouse, opts.AllowKeyboard = false, false
	for _, a := range []action{{Name: "click", Window: "Notes", Ref: "save"}, {Name: "type", Text: "hi"}, {Name: "key", Key: "enter"}, {Name: "focus", Window: "Notes"}} {
		d := &fakeDesktop{target: target{bounds: image.Rect(0, 0, 320, 200)}}
		if _, _, err := performConfigured(t.Context(), d, a, opts); err == nil || d.frames != 0 || d.inputCount != 0 {
			t.Fatalf("accepted %+v: %v", a, err)
		}
	}
}
