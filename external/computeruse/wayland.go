//go:build computeruse && linux && !android

package computeruse

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"image"
	"image/draw"
	"image/png"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"syscall"

	"github.com/godbus/dbus/v5"
	"golang.org/x/sys/unix"
)

type waylandDriver struct {
	portableDriver
	ctx     context.Context
	portal  waylandPortal
	session dbus.ObjectPath
	stream  uint32
	pointer image.Point
}

func openWayland(ctx context.Context) (driver, func(), error) {
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	l, _ := ctx.Value(leaseKey{}).(*lease)
	if l != nil && l.platform != nil {
		d, ok := l.platform.(*waylandDriver)
		if !ok {
			return nil, nil, errors.New("desktop backend changed during script")
		}
		d.ctx = ctx
		return d, func() {}, nil
	}
	bus, err := connectPortal(ctx)
	if err != nil {
		return nil, nil, err
	}
	return attachWayland(ctx, l, bus)
}

func attachWayland(ctx context.Context, l *lease, bus waylandPortal) (driver, func(), error) {
	d, err := startWayland(ctx, bus)
	if err != nil {
		bus.close()
		return nil, nil, err
	}
	if l == nil {
		return d, bus.close, nil
	}
	l.platform = d
	l.cleanup = bus.close
	return d, func() {}, nil
}

func startWayland(ctx context.Context, p waylandPortal) (*waylandDriver, error) {
	created, err := p.request(ctx, remoteDesktop+"CreateSession", portalOptions{"session_handle_token": dbus.MakeVariant("coddy_" + rand.Text())})
	if err != nil {
		return nil, err
	}
	// The portal specifies a string (not an object path) in the result map.
	handle, _ := created["session_handle"].Value().(string)
	session := dbus.ObjectPath(handle)
	if !session.IsValid() || session == "/" {
		return nil, errors.New("invalid Wayland session handle")
	}
	const keyboardAndPointer = uint32(3)
	if _, err = p.request(ctx, remoteDesktop+"SelectDevices", portalOptions{"types": dbus.MakeVariant(keyboardAndPointer)}, session); err != nil {
		return nil, err
	}
	if _, err = p.request(ctx, screenCast+"SelectSources", portalOptions{"types": dbus.MakeVariant(uint32(1)), "multiple": dbus.MakeVariant(false)}, session); err != nil {
		return nil, err
	}
	result, err := p.request(ctx, remoteDesktop+"Start", portalOptions{}, session, "")
	if err != nil {
		return nil, err
	}
	if result["devices"].Value() != keyboardAndPointer {
		return nil, errors.New("using Wayland requires keyboard and pointer consent")
	}
	// Keep nested variant signatures intact: godbus decodes structs as []any.
	streams, _ := result["streams"].Value().([][]any)
	if result["streams"].Signature().String() != "a(ua{sv})" || len(streams) != 1 || len(streams[0]) != 2 {
		return nil, errors.New("using Wayland requires one monitor stream")
	}
	node, _ := streams[0][0].(uint32)
	props, _ := streams[0][1].(portalOptions)
	// KDE can omit position. Absolute input is stream-relative, and capture
	// verifies that the entire screenshot matches the sole stream before input.
	var pos, dim struct{ X, Y int32 }
	if origin, ok := props["position"]; ok && (origin.Signature().String() != "(ii)" || origin.Store(&pos) != nil || pos.X != 0 || pos.Y != 0) {
		return nil, errors.New("using Wayland requires a monitor at (0,0)")
	}
	if node == 0 || props["source_type"].Value() != uint32(1) ||
		props["size"].Signature().String() != "(ii)" || props["size"].Store(&dim) != nil ||
		dim.X <= 0 || dim.Y <= 0 || int64(dim.X)*int64(dim.Y) > 32<<20 {
		return nil, errors.New("using Wayland requires a monitor at (0,0) with a known size up to 32 megapixels")
	}
	return &waylandDriver{
		portableDriver: portableDriver{bounds: image.Rect(0, 0, int(dim.X), int(dim.Y))},
		ctx:            ctx, portal: p, session: session, stream: node, pointer: image.Pt(-1, -1),
	}, nil
}

// RemoteDesktop exposes no cursor query. Never report the last requested
// position as independent evidence of physical pointer movement.
func (*waylandDriver) untrackedPointer()              {}
func (d *waylandDriver) cursor() (image.Point, error) { return d.pointer, nil }
func (*waylandDriver) singleCapture()                 {}

func (d *waylandDriver) capture(_ target, r image.Rectangle) (*image.RGBA, error) {
	result, err := d.portal.request(d.ctx, screenshotPortal, portalOptions{"interactive": dbus.MakeVariant(false)}, "")
	if err != nil {
		return nil, err
	}
	uri, _ := result["uri"].Value().(string)
	img, err := waylandScreenshot(uri, d.bounds.Size())
	if err != nil {
		return nil, err
	}
	if rgba, ok := img.(*image.RGBA); ok && rgba.Bounds() == r {
		return rgba, nil
	}
	frame := image.NewRGBA(image.Rectangle{Max: r.Size()})
	draw.Draw(frame, frame.Bounds(), img, r.Min, draw.Src)
	return frame, nil
}

func waylandScreenshot(uri string, size image.Point) (image.Image, error) {
	u, err := url.Parse(uri)
	if err != nil || u.Scheme != "file" || u.Host != "" || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || !filepath.IsAbs(u.Path) || filepath.Clean(u.Path) != u.Path {
		return nil, errors.New("invalid Wayland screenshot URI")
	}
	fd, err := unix.Openat2(unix.AT_FDCWD, u.Path, &unix.OpenHow{Flags: unix.O_RDONLY | unix.O_NONBLOCK | unix.O_CLOEXEC | unix.O_NOCTTY, Resolve: unix.RESOLVE_NO_SYMLINKS})
	if err != nil {
		return nil, errors.New("cannot open Wayland screenshot safely")
	}
	f := os.NewFile(uintptr(fd), "portal screenshot")
	defer func() { _ = f.Close() }()
	const limit = 64 << 20
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() > limit || int64(info.Sys().(*syscall.Stat_t).Uid) != int64(os.Geteuid()) {
		return nil, errors.New("invalid Wayland screenshot file")
	}
	// Read once, so the pixels and header always refer to the same bytes.
	data := make([]byte, info.Size())
	if _, err := io.ReadFull(f, data); err != nil {
		return nil, errors.New("invalid Wayland screenshot data")
	}
	cfg, err := png.DecodeConfig(bytes.NewReader(data))
	if err != nil || image.Pt(cfg.Width, cfg.Height) != size {
		return nil, errors.New("the Wayland screenshot does not match the shared monitor; use a single unscaled monitor")
	}
	return png.Decode(bytes.NewReader(data))
}
