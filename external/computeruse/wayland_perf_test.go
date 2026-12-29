//go:build computeruse && linux && !android

package computeruse

import (
	"bytes"
	"fmt"
	"image"
	"io"
	"os"
	"testing"
)

// Measure the reader in isolation, excluding the compositor and GStreamer.
func BenchmarkWaylandFrame(b *testing.B) {
	for _, size := range []image.Point{{1920, 1080}, {3840, 2160}} {
		n := size.X * size.Y * 4
		header := fmt.Sprintf("--coddyframe\r\nContent-Type: video/x-raw\r\nContent-Length: %d\r\n\r\n", n)
		data := make([]byte, len(header)+n+2)
		copy(data, header)
		copy(data[len(data)-2:], "\r\n")
		b.Run("idle-pipe"+size.String(), func(b *testing.B) {
			benchmarkIdlePipe(b, data[:n])
		})
		b.Run("capture"+size.String(), func(b *testing.B) {
			s := pipeWireFrames{requests: make(chan chan *image.RGBA, 1)}
			reply := make(chan *image.RGBA, 1)
			r := bytes.NewReader(data)
			b.ReportAllocs()
			b.SetBytes(int64(n))
			for b.Loop() {
				r.Reset(data)
				s.requests <- reply
				if err := s.readFrames(r, size); err != io.EOF {
					b.Fatal(err)
				}
				<-reply
			}
		})
	}
}

func benchmarkIdlePipe(b *testing.B, frame []byte) {
	r, w, err := os.Pipe()
	if err != nil {
		b.Fatal(err)
	}
	defer func() { _ = r.Close() }()
	discard, done := frameDiscarder(r)
	defer done()
	go func() {
		defer func() { _ = w.Close() }()
		for {
			if _, err := w.Write(frame); err != nil {
				return
			}
		}
	}()
	b.ReportAllocs()
	b.SetBytes(int64(len(frame)))
	for b.Loop() {
		if err := discard(len(frame)); err != nil {
			b.Fatal(err)
		}
	}
}
