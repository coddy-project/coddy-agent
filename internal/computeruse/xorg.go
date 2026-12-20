//go:build computeruse && linux && !android

package computeruse

import (
	"context"
	"errors"
	"fmt"
	"image"
	"math"
	"math/bits"
	"os"
	"strings"

	"github.com/jezek/xgb"
	"github.com/jezek/xgb/xproto"
	"github.com/jezek/xgb/xtest"
)

type xorgDesktop struct {
	portableDriver
	conn   *xgb.Conn
	screen xproto.ScreenInfo
	layout xorgPixelLayout
}

func openXorg(ctx context.Context) (driver, func(), error) {
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	display := os.Getenv("DISPLAY")
	if !xorgLocalDisplay(display) {
		return nil, nil, errors.New("computer_use requires a local Xorg display")
	}
	c, err := xgb.NewConnDisplay(display)
	if err != nil {
		return nil, nil, fmt.Errorf("open Xorg display: %w", err)
	}
	d, err := newXorgDesktop(ctx, c)
	if err != nil {
		c.Close()
		return nil, nil, err
	}
	return d, c.Close, nil
}

func xorgLocalDisplay(display string) bool {
	value, ok := strings.CutPrefix(strings.TrimPrefix(display, "unix"), ":")
	if !ok {
		return false
	}
	number, screen, hasScreen := strings.Cut(value, ".")
	digits := func(s string) bool {
		return s != "" && strings.IndexFunc(s, func(r rune) bool { return r < '0' || r > '9' }) < 0
	}
	return digits(number) && (!hasScreen || digits(screen))
}

func newXorgDesktop(ctx context.Context, c *xgb.Conn) (*xorgDesktop, error) {
	setup := xproto.Setup(c)
	if c.DefaultScreen < 0 || c.DefaultScreen >= len(setup.Roots) {
		return nil, errors.New("xorg: display has no selected screen")
	}
	if err := xtest.Init(c); err != nil {
		return nil, fmt.Errorf("xorg: requires XTEST: %w", err)
	}
	d := &xorgDesktop{conn: c, screen: setup.Roots[c.DefaultScreen]}
	bounds, err := d.rootBounds()
	if err != nil {
		return nil, err
	}
	d.portableDriver = portableDriver{bounds: bounds}
	d.layout, err = xorgLayout(setup, d.screen)
	if err != nil {
		return nil, err
	}
	return d, ctx.Err()
}

func (d *xorgDesktop) rootBounds() (image.Rectangle, error) {
	r, err := xproto.GetGeometry(d.conn, xproto.Drawable(d.screen.Root)).Reply()
	if err != nil {
		return image.Rectangle{}, fmt.Errorf("read Xorg root geometry: %w", err)
	}
	if r == nil || r.Width == 0 || r.Height == 0 || r.Width > math.MaxInt16 || r.Height > math.MaxInt16 {
		return image.Rectangle{}, errors.New("unsupported Xorg root dimensions")
	}
	return image.Rect(0, 0, int(r.Width), int(r.Height)), nil
}

func (d *xorgDesktop) checkTarget(t target) error {
	bounds, err := d.rootBounds()
	if err != nil {
		return err
	}
	if bounds != d.bounds || bounds != t.bounds {
		return errors.New("xorg: desktop size changed, inspect the screen again")
	}
	return nil
}

func (d *xorgDesktop) capture(t target, bounds image.Rectangle) (*image.RGBA, error) {
	if err := d.checkTarget(t); err != nil {
		return nil, err
	}
	if bounds.Empty() || !bounds.In(t.bounds) || bounds.Dx()*bounds.Dy() > 1<<25 {
		return nil, errors.New("xorg: capture exceeds root bounds or size limit")
	}
	r, err := xproto.GetImage(d.conn, xproto.ImageFormatZPixmap, xproto.Drawable(d.screen.Root),
		int16(bounds.Min.X), int16(bounds.Min.Y), uint16(bounds.Dx()), uint16(bounds.Dy()), math.MaxUint32).Reply() //nolint:gosec // G115: bounds are within the checked 16-bit display dimensions.
	if err != nil {
		return nil, fmt.Errorf("capture Xorg desktop: %w", err)
	}
	if r == nil || r.Depth != d.screen.RootDepth || r.Visual != d.screen.RootVisual {
		return nil, errors.New("unexpected Xorg capture format")
	}
	return d.layout.decode(bounds, r.Data)
}

func (d *xorgDesktop) pointer() (*xproto.QueryPointerReply, error) {
	r, err := xproto.QueryPointer(d.conn, d.screen.Root).Reply()
	if err != nil {
		return nil, fmt.Errorf("read Xorg pointer: %w", err)
	}
	if r == nil || !r.SameScreen || r.Root != d.screen.Root {
		return nil, errors.New("pointer is not on the selected Xorg screen")
	}
	return r, nil
}

func (d *xorgDesktop) cursor() (image.Point, error) {
	r, err := d.pointer()
	if err != nil {
		return image.Point{}, err
	}
	return image.Pt(int(r.RootX), int(r.RootY)), nil
}

type xorgPixelLayout struct {
	bpp, pad         int
	bigEndian        bool
	red, green, blue uint32
}

func xorgLayout(setup *xproto.SetupInfo, screen xproto.ScreenInfo) (xorgPixelLayout, error) {
	for _, depth := range screen.AllowedDepths {
		if depth.Depth != screen.RootDepth {
			continue
		}
		for _, visual := range depth.Visuals {
			if visual.VisualId != screen.RootVisual || visual.Class != xproto.VisualClassTrueColor {
				continue
			}
			for _, format := range setup.PixmapFormats {
				if format.Depth == screen.RootDepth {
					layout := xorgPixelLayout{int(format.BitsPerPixel), int(format.ScanlinePad), setup.ImageByteOrder == xproto.ImageOrderMSBFirst, visual.RedMask, visual.GreenMask, visual.BlueMask}
					if layout.valid() {
						return layout, nil
					}
				}
			}
		}
	}
	return xorgPixelLayout{}, errors.New("unsupported Xorg root pixel layout")
}

func (l xorgPixelLayout) valid() bool {
	if l.bpp != 16 && l.bpp != 24 && l.bpp != 32 || l.pad != 8 && l.pad != 16 && l.pad != 32 {
		return false
	}
	var used uint32
	for _, mask := range []uint32{l.red, l.green, l.blue} {
		if mask == 0 || mask&used != 0 || bits.Len32(mask) > l.bpp {
			return false
		}
		maxValue := mask >> bits.TrailingZeros32(mask)
		if maxValue&(maxValue+1) != 0 {
			return false
		}
		used |= mask
	}
	return true
}

func (l xorgPixelLayout) decode(bounds image.Rectangle, data []byte) (*image.RGBA, error) {
	if !l.valid() {
		return nil, errors.New("unsupported Xorg pixel layout")
	}
	width, height := bounds.Dx(), bounds.Dy()
	stride := ((width*l.bpp + l.pad - 1) / l.pad) * (l.pad / 8)
	if len(data) < stride*height {
		return nil, errors.New("truncated Xorg screenshot")
	}
	// GetImage owns its reply bytes. On the common little-endian XRGB8888
	// display, reuse that buffer instead of allocating a second full frame.
	if l.bpp == 32 && !l.bigEndian && l.red == 0xff0000 && l.green == 0xff00 && l.blue == 0xff {
		pix := data[:stride*height]
		for i := 0; i < len(pix); i += 4 {
			pix[i], pix[i+2], pix[i+3] = pix[i+2], pix[i], 255
		}
		return &image.RGBA{Pix: pix, Stride: stride, Rect: bounds}, nil
	}
	img := image.NewRGBA(bounds)
	masks := [3]uint32{l.red, l.green, l.blue}
	var shifts [3]int
	var maxima [3]uint64
	for i, mask := range masks {
		shifts[i] = bits.TrailingZeros32(mask)
		maxima[i] = uint64(mask >> shifts[i])
	}
	bytesPerPixel := l.bpp / 8
	for y := range height {
		row := data[y*stride:]
		out := img.Pix[y*img.Stride:]
		for x := range width {
			var pixel uint32
			for b := range bytesPerPixel {
				offset := b
				if l.bigEndian {
					offset = bytesPerPixel - 1 - b
				}
				pixel |= uint32(row[x*bytesPerPixel+offset]) << (8 * b)
			}
			for i, mask := range masks {
				v := uint64((pixel & mask) >> shifts[i])
				out[4*x+i] = byte((255*v + maxima[i]/2) / maxima[i]) //nolint:gosec // G115: the channel is scaled to 0..255.
			}
			out[4*x+3] = 255
		}
	}
	return img, nil
}
