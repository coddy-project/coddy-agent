//go:build computeruse && darwin && !ios

package computeruse

import (
	"errors"
	"image"
	"image/color"
)

type macImage struct {
	width, height int
	bytesPerRow   int
	bitsPerPixel  int
	bitmapInfo    uint32
	data          []byte
}

const (
	macAlphaMask               = 0x1f
	macAlphaNone               = 0
	macAlphaPremultipliedLast  = 1
	macAlphaPremultipliedFirst = 2
	macAlphaNoneSkipLast       = 5
	macAlphaNoneSkipFirst      = 6
	macByteOrderMask           = 0x7000
	macByteOrderDefault        = 0 << 12
	macByteOrder32Little       = 2 << 12
	macByteOrder32Big          = 4 << 12
)

func (d *macDriver) capture(_ target, r image.Rectangle) (*image.RGBA, error) {
	if r.Empty() {
		return nil, errors.New("empty macOS capture")
	}
	if !r.In(d.bounds) {
		return nil, errors.New("capture outside macOS desktop")
	}
	if err := d.checkGeometry(); err != nil {
		return nil, err
	}
	if err := d.requireCaptureConsent(); err != nil {
		return nil, err
	}
	// Quartz input and window coordinates are logical points. Do not multiply
	// by the backing scale here: CGWindowListCreateImage returns a Retina image
	// of the same logical rectangle, and the shared frame scaler normalizes it.
	native, err := d.sys.capture(cgRect{
		Origin: cgPoint{X: float64(r.Min.X), Y: float64(r.Min.Y)},
		Size:   cgSize{Width: float64(r.Dx()), Height: float64(r.Dy())},
	})
	if err != nil {
		return nil, err
	}
	return native.decode()
}

func (m macImage) decode() (*image.RGBA, error) {
	if m.width <= 0 || m.height <= 0 || int64(m.width)*int64(m.height) > 32<<20 || m.bitsPerPixel != 32 || m.bytesPerRow < m.width*4 {
		return nil, errors.New("unsupported macOS screenshot layout")
	}
	if len(m.data) < m.bytesPerRow*(m.height-1)+m.width*4 {
		return nil, errors.New("truncated macOS screenshot")
	}
	var ri, gi, bi, ai int
	alpha := m.bitmapInfo & macAlphaMask
	order := m.bitmapInfo & macByteOrderMask
	little := order == macByteOrder32Little
	if order != macByteOrderDefault && order != macByteOrder32Little && order != macByteOrder32Big {
		return nil, errors.New("unsupported macOS screenshot byte order")
	}
	switch alpha {
	case macAlphaPremultipliedFirst, macAlphaNoneSkipFirst:
		if little {
			bi, gi, ri, ai = 0, 1, 2, 3
		} else {
			ai, ri, gi, bi = 0, 1, 2, 3
		}
	case macAlphaPremultipliedLast, macAlphaNoneSkipLast:
		if little {
			ai, bi, gi, ri = 0, 1, 2, 3
		} else {
			ri, gi, bi, ai = 0, 1, 2, 3
		}
	case macAlphaNone:
		if little {
			bi, gi, ri, ai = 0, 1, 2, 3
		} else {
			ri, gi, bi, ai = 1, 2, 3, 0
		}
	default:
		return nil, errors.New("unsupported macOS screenshot alpha layout")
	}
	img := image.NewRGBA(image.Rectangle{Max: image.Pt(m.width, m.height)})
	for y := 0; y < m.height; y++ {
		row := m.data[y*m.bytesPerRow:]
		for x := 0; x < m.width; x++ {
			pixel := row[x*4:]
			r, g, b := pixel[ri], pixel[gi], pixel[bi]
			a := uint8(0xff)
			if alpha == macAlphaPremultipliedFirst || alpha == macAlphaPremultipliedLast {
				a = pixel[ai]

			}
			img.SetRGBA(x, y, color.RGBA{R: r, G: g, B: b, A: a})
		}
	}
	return img, nil
}
