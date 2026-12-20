//go:build computeruse

package computeruse

import (
	"context"
	"errors"
	"fmt"
	"image"
	"runtime"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

const NativeAvailable = true

var (
	user       = windows.NewLazySystemDLL("user32.dll")
	gdi        = windows.NewLazySystemDLL("gdi32.dll")
	dpi        = user.NewProc("SetThreadDpiAwarenessContext")
	getRect    = user.NewProc("GetWindowRect")
	title      = user.NewProc("GetWindowTextW")
	class      = user.NewProc("GetClassNameW")
	iconic     = user.NewProc("IsIconic")
	metrics    = user.NewProc("GetSystemMetrics")
	foreground = user.NewProc("SetForegroundWindow")
	cursorPos  = user.NewProc("GetCursorPos")
	getDC      = user.NewProc("GetDC")
	releaseDC  = user.NewProc("ReleaseDC")
	makeDC     = gdi.NewProc("CreateCompatibleDC")
	deleteDC   = gdi.NewProc("DeleteDC")
	bitmap     = gdi.NewProc("CreateCompatibleBitmap")
	deleteObj  = gdi.NewProc("DeleteObject")
	selectObj  = gdi.NewProc("SelectObject")
	bitBlt     = gdi.NewProc("BitBlt")
	dib        = gdi.NewProc("GetDIBits")
)

type winDesktop struct{}

type target struct {
	handle uintptr
	pid    uint32
	bounds image.Rectangle
}

func configureDPIAwareness(set func(uintptr) (uintptr, error)) (uintptr, error) {
	if set == nil {
		return 0, errors.New("thread DPI awareness control is unavailable")
	}
	old, err := set(^uintptr(3)) // DPI_AWARENESS_CONTEXT_PER_MONITOR_AWARE_V2
	if old == 0 {
		if err == nil {
			err = errors.New("the system rejected per-monitor DPI awareness")
		}
		return 0, fmt.Errorf("configure desktop DPI awareness: %w", err)
	}
	return old, nil
}

func openNative(context.Context) (driver, func(), error) {
	runtime.LockOSThread()
	var setDPI func(uintptr) (uintptr, error)
	if dpi.Find() == nil {
		setDPI = func(context uintptr) (uintptr, error) {
			old, _, err := dpi.Call(context)
			return old, err
		}
	}
	old, err := configureDPIAwareness(setDPI)
	if err != nil {
		runtime.UnlockOSThread()
		return nil, nil, err
	}
	return winDesktop{}, func() {
		_, _, _ = dpi.Call(old)
		runtime.UnlockOSThread()
	}, nil
}

type windowInfo struct {
	ID     string `json:"id"`
	Title  string `json:"title"`
	Active bool   `json:"active"`
	t      target
}

type control struct {
	Ref    string `json:"ref"`
	Class  string `json:"class"`
	Label  string `json:"label,omitempty"`
	X      int    `json:"x"`
	Y      int    `json:"y"`
	center image.Point
	handle uintptr
}

func metric(index uintptr) int {
	v, _, _ := metrics.Call(index)
	return int(int32(v)) //nolint:gosec // G115: GetSystemMetrics returns a signed 32-bit value.
}
func screen() image.Rectangle { return image.Rect(0, 0, metric(0), metric(1)) }
func rect(h uintptr) image.Rectangle {
	var r [4]int32
	ok, _, _ := getRect.Call(h, uintptr(unsafe.Pointer(&r))) //nolint:gosec // G103: RECT output lives through this synchronous syscall.
	if ok == 0 {
		return image.Rectangle{}
	}
	return image.Rect(int(r[0]), int(r[1]), int(r[2]), int(r[3]))
}

func readName(proc *windows.LazyProc, h uintptr) string {
	var buf [256]uint16
	_, _, _ = proc.Call(h, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf))) //nolint:gosec // G103: fixed UTF-16 buffer and matching character limit.
	return windows.UTF16ToString(buf[:])
}

func windowTarget(h uintptr) (target, bool) {
	hwnd := windows.HWND(h)
	if !windows.IsWindowVisible(hwnd) {
		return target{}, false
	}
	minimized, _, _ := iconic.Call(h)
	var pid uint32
	_, err := windows.GetWindowThreadProcessId(hwnd, &pid)
	r := rect(h)
	if err != nil || pid == 0 || minimized != 0 || r.Empty() {
		return target{}, false
	}
	return target{h, pid, r}, true
}

func id(t target) string { return fmt.Sprintf("win:%x:%d", t.handle, t.pid) }

var visitWindow = windows.NewCallback(func(h uintptr, list *[]windowInfo) uintptr {
	t, ok := windowTarget(h)
	if ok {
		name := readName(title, h)
		if name != "" {
			*list = append(*list, windowInfo{id(t), name, h == uintptr(windows.GetForegroundWindow()), t})
		}
	}
	return 1
})

func listWindows() ([]windowInfo, error) {
	list := []windowInfo{}
	if err := windows.EnumWindows(visitWindow, unsafe.Pointer(&list)); err != nil { //nolint:gosec // G103: callback parameter is valid for this synchronous enumeration.
		return nil, err
	}
	return list, nil
}
func (winDesktop) windows() (any, error) { return listWindows() }

func (winDesktop) resolve(selector string, focus bool) (target, error) {
	if selector == "" {
		return target{bounds: screen()}, nil
	}
	list, err := listWindows()
	if err != nil {
		return target{}, err
	}
	var t target
	for _, w := range list {
		if selector == w.ID || (!strings.HasPrefix(selector, "win:") && strings.EqualFold(selector, w.Title)) {
			if t.handle != 0 {
				return target{}, errors.New("ambiguous window title, select a window ID")
			}
			t = w.t
		}
	}
	if t.handle == 0 {
		return target{}, errors.New("visible window not found, call computer.windows()")
	}
	if focus && uintptr(windows.GetForegroundWindow()) != t.handle {
		_, _, _ = foreground.Call(t.handle)
	}
	return t, checkTarget(t)
}

func checkTarget(t target) error {
	if t.handle == 0 {
		if t.bounds != screen() {
			return errors.New("display changed, capture a new screenshot")
		}
		return nil
	}
	now, ok := windowTarget(t.handle)
	if !ok || t != now || uintptr(windows.GetForegroundWindow()) != t.handle {
		return errors.New("window moved, closed or lost focus, inspect windows before continuing")
	}
	return nil
}

type controlList struct {
	t          target
	items      []control
	resolution image.Point
}

var messageTimeout = user.NewProc("SendMessageTimeoutW")

// GetWindowText cannot read another process's child control labels. Use
// WM_GETTEXT only for buttons and static labels, never for input fields.
func controlLabel(h uintptr, kind string) string {
	if kind != "Button" && kind != "Static" {
		return ""
	}
	const wmGetText, abortIfHung = 0x000D, 0x0002
	var buf [256]uint16
	ok, _, _ := messageTimeout.Call(h, wmGetText, uintptr(len(buf)), uintptr(unsafe.Pointer(&buf[0])), abortIfHung, 25, 0) //nolint:gosec // G103: WM_GETTEXT receives the UTF-16 buffer and character count.
	if ok == 0 {
		return ""
	}
	return windows.UTF16ToString(buf[:])
}

var visitControl = windows.NewCallback(func(h uintptr, list *controlList) uintptr {
	if len(list.items) >= 200 {
		return 0
	}
	if !windows.IsWindowVisible(windows.HWND(h)) {
		return 1
	}
	r := rect(h).Intersect(list.t.bounds)
	if r.Empty() {
		return 1
	}
	p := r.Min.Add(r.Size().Div(2))
	position := controlPosition(list.t.bounds, p, list.resolution)
	kind := readName(class, h)
	label := controlLabel(h, kind)
	ref := fmt.Sprintf("%s:%x", id(list.t), h)
	list.items = append(list.items, control{ref, kind, label, position.X, position.Y, p, h})
	return 1
})

func controlPosition(bounds image.Rectangle, p, resolution image.Point) image.Point {
	return framePoint(bounds, sizeFor(bounds, resolution), p)
}

func controls(t target) []control { return controlsFor(t, DefaultOptions().Resolution) }

func controlsFor(t target, resolution image.Point) []control {
	list := controlList{t: t, items: []control{}, resolution: resolution}
	windows.EnumChildWindows(windows.HWND(t.handle), visitControl, unsafe.Pointer(&list)) //nolint:gosec // G103: callback parameter lives through enumeration.
	return list.items
}
func (winDesktop) controls(t target) (any, error) { return controls(t), checkTarget(t) }
func (winDesktop) configuredControls(t target, resolution image.Point) (any, error) {
	return controlsFor(t, resolution), checkTarget(t)
}

func (winDesktop) cursor() (image.Point, error) {
	var p [2]int32
	ok, _, err := cursorPos.Call(uintptr(unsafe.Pointer(&p))) //nolint:gosec // G103: stack POINT output for GetCursorPos.
	if ok == 0 {
		return image.Point{}, fmt.Errorf("read cursor: %w", err)
	}
	return image.Pt(int(p[0]), int(p[1])), nil
}

// Capture only the requested rectangle. A window capture uses its DC,
// with coordinates relative to the window, including the non-client area.
func (winDesktop) capture(t target, r image.Rectangle) (*image.RGBA, error) {
	if err := checkTarget(t); err != nil {
		return nil, err
	}
	if r.Empty() || !r.In(t.bounds) || r.Dx() > 16384 || r.Dy() > 16384 || int64(r.Dx())*int64(r.Dy()) > 34000000 {
		return nil, errors.New("unsupported capture dimensions")
	}
	var dc uintptr
	if t.handle == 0 {
		dc, _, _ = getDC.Call(0)
	} else {
		dc, _, _ = windowDC.Call(t.handle)
	}
	if dc == 0 {
		return nil, errors.New("desktop unavailable")
	}
	defer func() { _, _, _ = releaseDC.Call(t.handle, dc) }()
	img, err := copyPixels(dc, r.Sub(t.bounds.Min))
	if err != nil {
		return nil, err
	}
	return img, checkTarget(t)
}

func copyPixels(dc uintptr, r image.Rectangle) (*image.RGBA, error) {
	mem, _, _ := makeDC.Call(dc)
	if mem == 0 {
		return nil, errors.New("create capture context failed")
	}
	defer func() { _, _, _ = deleteDC.Call(mem) }()
	w, h := uintptr(r.Dx()), uintptr(r.Dy())
	bmp, _, _ := bitmap.Call(dc, w, h)
	if bmp == 0 {
		return nil, errors.New("create capture bitmap failed")
	}
	defer func() { _, _, _ = deleteObj.Call(bmp) }()
	old, _, _ := selectObj.Call(mem, bmp)
	if old == 0 {
		return nil, errors.New("select capture bitmap failed")
	}
	p := r.Min
	ok, _, err := bitBlt.Call(mem, 0, 0, w, h, dc, uintptr(p.X), uintptr(p.Y), 0x00CC0020)
	_, _, _ = selectObj.Call(mem, old)
	if ok == 0 {
		return nil, fmt.Errorf("capture desktop: %w", err)
	}
	// BITMAPINFOHEADER: top-down 32-bit uncompressed BGRA.
	header := [10]int32{40, int32(r.Dx()), -int32(r.Dy()), 32<<16 | 1} //nolint:gosec // G115: dimensions checked against 16384 before capture.
	img := image.NewRGBA(image.Rectangle{Max: r.Size()})
	n, _, err := dib.Call(dc, bmp, 0, h, uintptr(unsafe.Pointer(&img.Pix[0])), uintptr(unsafe.Pointer(&header)), 0) //nolint:gosec // G103: allocation exactly matches 32-bit DIB stride and height.
	if n != h {
		return nil, fmt.Errorf("read desktop bitmap: %w", err)
	}
	for i := 0; i < len(img.Pix); i += 4 {
		img.Pix[i], img.Pix[i+2], img.Pix[i+3] = img.Pix[i+2], img.Pix[i], 255
	}
	return img, nil
}

var windowDC = user.NewProc("GetWindowDC")
