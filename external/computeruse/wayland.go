//go:build computeruse && linux && !android

package computeruse

import (
	"context"
	"crypto/rand"
	"errors"
	"image"
	"image/draw"

	"github.com/godbus/dbus/v5"
)

type waylandFrames interface {
	frame(context.Context) (*image.RGBA, error)
	stop()
}

type waylandStreamPortal interface {
	openFrames(context.Context, dbus.ObjectPath, uint32, image.Point) (waylandFrames, error)
}

type waylandDriver struct {
	portableDriver
	ctx     context.Context
	portal  waylandPortal
	session dbus.ObjectPath
	stream  uint32
	frames  waylandFrames
	devices uint32
	broken  bool
	pointer image.Point
}

func openWayland(ctx context.Context) (driver, func(), error) {
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	l, _ := ctx.Value(leaseKey{}).(*lease)
	if get, ok := ctx.Value(waylandSessionKey{}).(func() (*WaylandSession, error)); ok {
		owner, err := get()
		if err != nil {
			return nil, nil, err
		}
		if owner != nil {
			return owner.acquire(ctx, l)
		}
	}
	if l != nil && l.platform != nil {
		d, ok := l.platform.(*waylandDriver)
		if !ok || d.broken {
			return nil, nil, errors.New("desktop backend or stream changed during script")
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
	cleanup := d.close
	if l == nil {
		return d, cleanup, nil
	}
	l.platform = d
	l.cleanup = cleanup
	return d, func() {}, nil
}

func (d *waylandDriver) close() {
	d.frames.stop()
	d.portal.close()
}

func (*waylandDriver) transientFrame()                  {}
func (d *waylandDriver) actionContext() context.Context { return d.ctx }

func waylandOptions(ctx context.Context) Options {
	if opts, ok := ctx.Value(optionsKey{}).(Options); ok {
		return opts
	}
	return DefaultOptions()
}

func startWayland(ctx context.Context, p waylandPortal) (*waylandDriver, error) {
	opts := waylandOptions(ctx)
	var requested uint32
	if opts.AllowKeyboard {
		requested |= 1
	}
	if opts.AllowMouse {
		requested |= 2
	}
	api := remoteDesktop
	if requested == 0 {
		api = screenCast
	}
	created, err := p.request(ctx, api+"CreateSession", portalOptions{"session_handle_token": dbus.MakeVariant("coddy_" + rand.Text())})
	if err != nil {
		return nil, err
	}
	// The portal specifies a string (not an object path) in the result map.
	handle, _ := created["session_handle"].Value().(string)
	session := dbus.ObjectPath(handle)
	if !session.IsValid() || session == "/" {
		return nil, errors.New("invalid Wayland session handle")
	}
	if requested != 0 {
		if _, err = p.request(ctx, remoteDesktop+"SelectDevices", portalOptions{"types": dbus.MakeVariant(requested)}, session); err != nil {
			return nil, err
		}
	}
	if _, err = p.request(ctx, screenCast+"SelectSources", portalOptions{"types": dbus.MakeVariant(uint32(1)), "multiple": dbus.MakeVariant(false)}, session); err != nil {
		return nil, err
	}
	result, err := p.request(ctx, api+"Start", portalOptions{}, session, "")
	if err != nil {
		return nil, err
	}
	// A partial grant is observation-only, including accessibility input.
	devices, _ := result["devices"].Value().(uint32)
	if devices != requested {
		devices = 0
	}
	// Keep nested variant signatures intact: godbus decodes structs as []any.
	streams, _ := result["streams"].Value().([][]any)
	if result["streams"].Signature().String() != "a(ua{sv})" || len(streams) != 1 || len(streams[0]) != 2 {
		return nil, errors.New("using Wayland requires one monitor stream")
	}
	node, _ := streams[0][0].(uint32)
	props, _ := streams[0][1].(portalOptions)
	// KDE can omit position. Both frames and absolute input are stream-relative.
	var pos, dim struct{ X, Y int32 }
	if origin, ok := props["position"]; ok && (origin.Signature().String() != "(ii)" || origin.Store(&pos) != nil) {
		return nil, errors.New("invalid Wayland monitor position")
	}
	if node == 0 || node == ^uint32(0) || props["source_type"].Value() != uint32(1) ||
		props["size"].Signature().String() != "(ii)" || props["size"].Store(&dim) != nil ||
		dim.X <= 0 || dim.Y <= 0 || int64(dim.X)*int64(dim.Y) > 32<<20 {
		return nil, errors.New("using Wayland requires a monitor with a known size up to 32 megapixels")
	}
	d := &waylandDriver{
		portableDriver: portableDriver{bounds: image.Rect(0, 0, int(dim.X), int(dim.Y))},
		ctx:            ctx, portal: p, session: session, stream: node, pointer: image.Pt(-1, -1),
		devices: devices,
	}
	d.frames, err = p.openFrames(ctx, session, node, d.bounds.Size())
	if err != nil {
		return nil, err
	}
	if b, ok := p.(*portalBus); ok {
		if stream, ok := d.frames.(interface{ Done() <-chan struct{} }); ok {
			b.streamDone = stream.Done()
		}
	}
	return d, nil
}

// RemoteDesktop exposes no cursor query. Never report the last requested
// position as independent evidence of physical pointer movement.
func (*waylandDriver) untrackedPointer()              {}
func (d *waylandDriver) cursor() (image.Point, error) { return d.pointer, nil }
func (*waylandDriver) singleCapture()                 {}

func (d *waylandDriver) capture(_ target, r image.Rectangle) (*image.RGBA, error) {
	img, err := d.frames.frame(d.ctx)
	if err != nil {
		d.broken = d.ctx.Err() == nil && !errors.Is(err, context.DeadlineExceeded)
		return nil, err
	}
	if img == nil || img.Bounds() != d.bounds || img.Stride != 4*d.bounds.Dx() || len(img.Pix) != img.Stride*d.bounds.Dy() {
		d.broken = true
		return nil, errors.New("invalid Wayland RGBA frame; check the selected monitor size and use 100% scale")
	}
	if r == d.bounds {
		return img, nil
	}
	if r.Empty() || !r.In(d.bounds) {
		return nil, errors.New("outside shared monitor")
	}
	frame := image.NewRGBA(image.Rectangle{Max: r.Size()})
	draw.Draw(frame, frame.Bounds(), img, r.Min, draw.Src)
	return frame, nil
}
