//go:build computeruse

package computeruse

import (
	"bytes"
	"encoding/json"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"testing"
)

func TestResolutionAspectFit(t *testing.T) {
	for _, tt := range []struct{ source, limit, want image.Point }{
		{image.Pt(1280, 960), image.Pt(1280, 720), image.Pt(960, 720)},
		{image.Pt(1080, 1920), image.Pt(1280, 720), image.Pt(405, 720)},
		{image.Pt(3840, 2160), image.Pt(4096, 2160), image.Pt(3840, 2160)},
		{image.Pt(640, 480), image.Pt(1280, 720), image.Pt(640, 480)},
	} {
		if got := sizeFor(image.Rectangle{Max: tt.source}, tt.limit); got != tt.want {
			t.Errorf("%v within %v: got %v want %v", tt.source, tt.limit, got, tt.want)
		}
	}
}

func TestResolutionClickCropAndLargeCoordinates(t *testing.T) {
	opts := DefaultOptions()
	opts.Resolution = image.Pt(1280, 720)
	opts.SettleTimeoutMS = 0
	d := &fakeDesktop{target: target{bounds: image.Rect(0, 0, 2560, 1920)}}
	a, err := parseAction(t.Context(), `{"action":"click","region":{"x":240,"y":180,"width":480,"height":360},"x":240,"y":180}`)
	if err != nil {
		t.Fatal(err)
	}
	header, _, err := performConfigured(t.Context(), d, a, opts)
	var f frame
	if err != nil || json.Unmarshal([]byte(header), &f) != nil || f.Width != 960 || f.Height != 720 {
		t.Fatalf("%s %v", header, err)
	}
	if d.from != image.Pt(960, 720) {
		t.Fatalf("click mapped to %v", d.from)
	}
	if _, err := parseAction(t.Context(), `{"action":"click","x":3000,"y":100}`); err != nil {
		t.Fatalf("large valid coordinate rejected: %v", err)
	}
}

func TestResolutionRejectsInvalidLimits(t *testing.T) {
	for _, p := range []image.Point{image.Pt(239, 720), image.Pt(4097, 240), image.Pt(4096, 2161)} {
		opts := DefaultOptions()
		opts.Resolution = p
		if opts.validate() == nil {
			t.Errorf("accepted %v", p)
		}
	}
}

func TestSourceResolution(t *testing.T) {
	opts := DefaultOptions()
	if opts.Resolution != (image.Point{}) {
		t.Fatalf("default = %v", opts.Resolution)
	}
	if got := sizeFor(image.Rect(0, 0, 1200, 2400), opts.Resolution); got != image.Pt(1200, 2400) {
		t.Fatal(got)
	}
}

func TestDesktopFramesAboveAnthropicLimit(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 2048, 2048))
	var x uint32 = 1
	for i := 0; i < len(img.Pix); i += 4 {
		for j := 0; j < 3; j++ {
			x ^= x << 13
			x ^= x >> 17
			x ^= x << 5
			img.Pix[i+j] = byte(x)
		}
		img.Pix[i+3] = 255
	}
	for _, source := range []bool{false, true} {
		data, err := encodeFrame(img, 100, source)
		if err != nil || len(data) <= 3932160 {
			t.Fatalf("source=%v bytes=%d error=%v", source, len(data), err)
		}
	}
}

func TestLargeCoordinateClickAndCrop(t *testing.T) {
	opts := DefaultOptions()
	opts.Resolution = image.Pt(4096, 2160)
	opts.SettleTimeoutMS = 0
	d := &fakeDesktop{target: target{bounds: image.Rect(0, 0, 2200, 300)}}
	for _, tc := range []struct {
		args string
		want image.Point
	}{
		{`{"action":"click","x":2001,"y":100}`, image.Pt(2001, 100)},
		{`{"action":"click","region":{"x":1800,"y":0,"width":300,"height":240},"x":200,"y":100}`, image.Pt(2000, 100)},
	} {
		a, err := parseAction(t.Context(), tc.args)
		if err != nil {
			t.Fatal(err)
		}
		if _, _, err := performConfigured(t.Context(), d, a, opts); err != nil || d.from != tc.want {
			t.Fatalf("%s got %v, %v", tc.args, d.from, err)
		}
	}
}

func TestSourcePNGLosslessAndWide(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 2, 1))
	img.SetRGBA(0, 0, color.RGBA{R: 17, G: 51, B: 200, A: 255})
	data, err := encodeFrame(img, 88, true)
	if err != nil {
		t.Fatal(err)
	}
	decoded, err := png.Decode(bytes.NewReader(data))
	if err != nil || color.RGBAModel.Convert(decoded.At(0, 0)) != img.RGBAAt(0, 0) {
		t.Fatalf("PNG lost pixels: %v", err)
	}
	_, err = encodeFrame(image.NewRGBA(image.Rect(0, 0, 8001, 1)), 88, true)
	if err != nil {
		t.Fatalf("side limit: %v", err)
	}
}

func TestJPEGUsesRequestedQuality(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 32, 32))
	for y := 0; y < 32; y++ {
		for x := 0; x < 32; x++ {
			img.SetRGBA(x, y, color.RGBA{R: uint8(x * 8), G: uint8(y * 8), B: uint8((x + y) * 4), A: 255})
		}
	}
	data, err := encodeFrame(img, 70, false)
	if err != nil {
		t.Fatal(err)
	}
	var expected bytes.Buffer
	if err := jpeg.Encode(&expected, img, &jpeg.Options{Quality: 70}); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(data, expected.Bytes()) {
		t.Fatal("JPEG quality changed")
	}
}

func TestSourceLargeNativeCoordinate(t *testing.T) {
	opts := DefaultOptions()
	opts.SettleTimeoutMS = 0
	d := &fakeDesktop{target: target{bounds: image.Rect(0, 0, 6200, 240)}}
	a, err := parseAction(t.Context(), `{"action":"click","x":6000,"y":100}`)
	if err != nil {
		t.Fatal(err)
	}
	_, data, err := performConfigured(t.Context(), d, a, opts)
	if err != nil || d.from != image.Pt(6000, 100) {
		t.Fatalf("point=%v error=%v", d.from, err)
	}
	cfg, err := png.DecodeConfig(bytes.NewReader(data))
	if err != nil || cfg.Width != 6200 || cfg.Height != 240 {
		t.Fatalf("PNG=%+v error=%v", cfg, err)
	}
}
