//go:build computeruse

package computeruse

import (
	"errors"
	"image"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"
)

func TestWindowsHiddenControl(t *testing.T) {
	_, release, err := openNative(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	kind, err := windows.UTF16PtrFromString("Button")
	if err != nil {
		t.Fatal(err)
	}
	label, err := windows.UTF16PtrFromString("Сохранить")
	if err != nil {
		t.Fatal(err)
	}
	// WS_POPUP without WS_VISIBLE creates a hidden control for this thread.
	h, _, err := user.NewProc("CreateWindowExW").Call(0, uintptr(unsafe.Pointer(kind)), uintptr(unsafe.Pointer(label)), 0x80000000, 0, 0, 120, 40, 0, 0, 0, 0)
	if h == 0 {
		t.Fatal(err)
	}
	defer func() { _, _, _ = user.NewProc("DestroyWindow").Call(h) }()
	if controlLabel(h, readName(class, h)) != "Сохранить" || controlLabel(h, "Edit") != "" {
		t.Fatal("unexpected control label")
	}
	if _, ok := windowTarget(h); ok {
		t.Fatal("hidden window is selectable")
	}
}

// Exercise the real Windows capture path on an off-screen bitmap. This
// test never samples the operator's screen or sends any input.
func TestWindowsMemoryCapture(t *testing.T) {
	_, release, err := openNative(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	dc, _, _ := makeDC.Call(0)
	if dc == 0 {
		t.Fatal("CreateCompatibleDC")
	}
	defer func() { _, _, _ = deleteDC.Call(dc) }()
	bmp, _, _ := gdi.NewProc("CreateBitmap").Call(64, 48, 1, 32, 0)
	if bmp == 0 {
		t.Fatal("CreateBitmap")
	}
	defer func() { _, _, _ = deleteObj.Call(bmp) }()
	old, _, _ := selectObj.Call(dc, bmp)
	if old == 0 {
		t.Fatal("SelectObject")
	}
	defer func() { _, _, _ = selectObj.Call(dc, old) }()
	fill := gdi.NewProc("PatBlt")
	_, _, _ = fill.Call(dc, 0, 0, 64, 48, 0x42)
	_, _, _ = fill.Call(dc, 10, 8, 20, 10, 0x00ff0062)
	img, err := copyPixels(dc, image.Rect(10, 8, 30, 28))
	if err != nil {
		t.Fatal(err)
	}
	if img.RGBAAt(0, 0).R != 255 || img.RGBAAt(0, 19).R != 0 || img.RGBAAt(0, 0).A != 255 {
		t.Fatal("GDI crop, orientation or alpha incorrect")
	}
}

func TestWindowsInputLayout(t *testing.T) {
	size := unsafe.Sizeof(packet{})
	if size != 40 && unsafe.Sizeof(uintptr(0)) == 8 || size != 28 && unsafe.Sizeof(uintptr(0)) == 4 {
		t.Fatal(size)
	}
	events := unicodeInput("Я🙂")
	if len(events) != 6 || events[0].payload.keyScan != uint32('Я')<<16 || events[1].payload.keyFlags != 6 || events[2].payload.keyScan != 0xd83d0000 || events[4].payload.keyScan != 0xde420000 {
		t.Fatal(events)
	}
	keys, err := chord("Ctrl+Shift+A")
	if err != nil || len(keys) != 6 || keys[2].payload.keyScan != 65 || keys[5].payload.keyFlags != 2 || keys[5].payload.keyScan != 17 {
		t.Fatal(keys, err)
	}
	if _, err := chord("ctrl+invalid"); err == nil {
		t.Fatal("invalid key accepted")
	}
}

func TestSendInputShortWriteReleasesAcceptedPresses(t *testing.T) {
	events, err := chord("ctrl+shift+a")
	if err != nil {
		t.Fatal(err)
	}
	calls := 0
	err = sendWith(func(batch []packet) (int, error) {
		calls++
		if calls == 1 {
			return 2, errors.New("input busy")
		}
		if len(batch) != 2 || batch[0].payload.keyScan != 16 || batch[0].payload.keyFlags&2 == 0 || batch[1].payload.keyScan != 17 || batch[1].payload.keyFlags&2 == 0 {
			t.Errorf("incorrect recovery batch: %#v", batch)
		}
		return len(batch), nil
	}, events...)
	if err == nil || calls != 2 {
		t.Fatalf("err=%v calls=%d", err, calls)
	}
}

func TestSendInputShortWriteReleasesMouseButton(t *testing.T) {
	calls := 0
	err := sendWith(func(batch []packet) (int, error) {
		calls++
		if calls == 1 {
			return 1, errors.New("input busy")
		}
		if len(batch) != 1 || batch[0].payload.mouseFlags != 4 {
			t.Errorf("incorrect mouse recovery: %#v", batch)
		}
		return len(batch), nil
	}, mouse(2, 0), mouse(4, 0))
	if err == nil || calls != 2 {
		t.Fatalf("err=%v calls=%d", err, calls)
	}
}

func TestDPISetupFailure(t *testing.T) {
	for name, call := range map[string]func(uintptr) (uintptr, error){
		"missing": nil,
		"failed": func(uintptr) (uintptr, error) {
			return 0, errors.New("denied")
		},
	} {
		if _, err := configureDPIAwareness(call); err == nil {
			t.Errorf("%s DPI setup accepted", name)
		}
	}
}

func TestControlPositionUsesResolution(t *testing.T) {
	bounds := image.Rect(100, 50, 2660, 1970)
	if got := controlPosition(bounds, image.Pt(1380, 1010), image.Pt(1280, 720)); got != image.Pt(480, 360) {
		t.Fatalf("position = %v", got)
	}
}
