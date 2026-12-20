//go:build computeruse && linux && !android

package computeruse

import (
	"image"
	"testing"
)

// Measure conversion of a fresh X11 reply, excluding X server round trips.
func BenchmarkXorgDecode(b *testing.B) {
	layout := xorgPixelLayout{32, 32, false, 0xff0000, 0xff00, 0xff}
	for _, size := range []image.Point{{1920, 1080}, {3840, 2160}} {
		b.Run(size.String(), func(b *testing.B) {
			bounds := image.Rectangle{Max: size}
			data := make([]byte, size.X*size.Y*4)
			b.SetBytes(int64(len(data)))
			b.ReportAllocs()
			for b.Loop() {
				if _, err := layout.decode(bounds, data); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
