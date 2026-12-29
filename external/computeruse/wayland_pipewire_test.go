//go:build computeruse && linux && !android

package computeruse

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"io"
	"os"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/cucumber/godog"
	"github.com/godbus/dbus/v5"
)

func TestPipeWireFrameProcess(t *testing.T) {
	if _, err := os.Stat(gstLaunch); errors.Is(err, os.ErrNotExist) {
		t.Skip("system GStreamer is not installed")
	}
	bus := &portalBus{}
	s, err := startFrameReader(bus, nil, image.Pt(8, 6), []string{"videotestsrc", "is-live=true", "pattern=red"})
	if err != nil {
		t.Fatal(err)
	}
	defer s.stop()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := s.frame(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled read: %v", err)
	}
	for range 2 {
		img, err := s.frame(t.Context())
		if err != nil {
			if strings.Contains(err.Error(), "missing GStreamer element") {
				t.Skip(err)
			}
			t.Fatal(err)
		}
		if img.Bounds().Size() != image.Pt(8, 6) || img.RGBAAt(0, 0) != (color.RGBA{R: 255, A: 255}) {
			t.Fatalf("wrong frame: %v, %v", img.Bounds(), img.RGBAAt(0, 0))
		}
	}
	bus.closed = true
	if _, err := s.frame(t.Context()); !errors.Is(err, errPortalClosed) {
		t.Fatalf("read after revocation: %v", err)
	}
}

func TestPipeWireRejectsMalformedMultipart(t *testing.T) {
	for _, frame := range []string{
		"partial",
		"--coddyframe\r\nContent-Type: video/x-raw\r\nContent-Length: 4\r\n\r\n1234\r\n",
		"--coddyframe\r\nContent-Type: video/x-raw\r\nContent-Length: 8\r\n\r\n12345678XX",
		"--coddyframe\r\nContent-Type: video/x-raw\r\nContent-Length: 8\r\n\r\n1234567",
	} {
		s := &pipeWireFrames{requests: make(chan chan *image.RGBA, 1)}
		reply := make(chan *image.RGBA, 1)
		s.requests <- reply
		if err := s.readFrames(bytes.NewBufferString(frame), image.Pt(2, 1)); err == nil || len(reply) != 0 {
			t.Fatalf("bad frame published: %v, %d frames", err, len(reply))
		}
	}
}

func TestPipeWireGStreamer(t *testing.T) {
	const header = "--coddyframe\r\nContent-Type: video/x-raw\r\nContent-Length: 4\r\n\r\n"
	var s *pipeWireFrames
	var w *io.PipeWriter
	var frames []*image.RGBA
	suite := godog.TestSuite{Options: &godog.Options{Format: "progress", Paths: []string{"../../features/wayland_gstreamer.feature"}, TestingT: t}, ScenarioInitializer: func(sc *godog.ScenarioContext) {
		sc.Step(`^a Wayland video stream already sending raw frames$`, func() error {
			r, writer := io.Pipe()
			w = writer
			s = &pipeWireFrames{requests: make(chan chan *image.RGBA, 1), done: make(chan struct{}), cancel: func() { _ = writer.Close() }}
			t.Cleanup(s.stop)
			go func() {
				s.err = s.readFrames(r, image.Pt(1, 1))
				_ = r.Close()
				close(s.done)
			}()
			_, err := io.WriteString(w, header)
			return err
		})
		sc.Step(`^two actions request a frame each$`, func() error {
			for _, pixel := range []string{"RED!", "BLUE"} {
				reply := make(chan *image.RGBA, 1)
				s.requests <- reply
				if _, err := io.WriteString(w, "IDLE\r\n"+header+pixel+"\r\n"+header); err != nil {
					return err
				}
				select {
				case img := <-reply:
					frames = append(frames, img)
				default:
					return errors.New("no complete frame")
				}
			}
			s.stop()
			return nil
		})
		sc.Step(`^both frames are complete, distinct and still readable after shutdown$`, func() error {
			if len(frames) != 2 || string(frames[0].Pix) != "RED!" || string(frames[1].Pix) != "BLUE" {
				return errors.New("stale or damaged frame")
			}
			return nil
		})
	}}
	if suite.Run() != 0 {
		t.Fatal("GStreamer transport failed")
	}
}

func TestPipeWireProcessFailureWhileIdle(t *testing.T) {
	if _, err := os.Stat(gstLaunch); errors.Is(err, os.ErrNotExist) {
		t.Skip("system GStreamer is not installed")
	}
	s, err := startFrameReader(&portalBus{}, nil, image.Pt(2, 1), []string{"coddy-private-invalid-source"})
	if err != nil {
		t.Fatal(err)
	}
	defer s.stop()
	s.bus.streamDone = s.Done()
	select {
	case <-s.Done():
	case <-time.After(10 * time.Second):
		t.Fatal("process death did not close Done")
	}
	for range 2 {
		if img, err := s.frame(t.Context()); img != nil || err == nil || !strings.Contains(err.Error(), "pipewiresrc") || strings.Contains(err.Error(), "coddy-private") {
			t.Fatalf("unexpected terminal result %v: %v", img, err)
		}
	}
}

func TestPipeWireInvalidSize(t *testing.T) {
	for _, size := range []image.Point{{}, {X: -1, Y: 1}, {X: 1, Y: 32<<20 + 1}, {X: int(^uint(0) >> 1), Y: 9}} {
		if validPipeWireSize(size) {
			t.Fatalf("invalid size accepted: %v", size)
		}
	}
}

func TestPipeWireRejectsOrdinaryIntegers(t *testing.T) {
	for _, body := range [][]any{nil, {int32(17)}, {uint32(17)}, {dbus.UnixFDIndex(0)}, {dbus.UnixFD(-1)}} {
		if file, err := pipeWireRemote(body); file != nil || err == nil {
			t.Fatalf("accepted non-descriptor reply: %v", body)
		}
	}
}

func TestPipeWireCancelAcceptedRequest(t *testing.T) {
	s := &pipeWireFrames{bus: &portalBus{}, requests: make(chan chan *image.RGBA), done: make(chan struct{})}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	result := make(chan error, 1)
	go func() { _, err := s.frame(ctx); result <- err }()
	var stale chan *image.RGBA
	select {
	case stale = <-s.requests:
	case err := <-result:
		t.Fatalf("request not accepted: %v", err)
	}
	cancel()
	if err := <-result; !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	select {
	case stale <- &image.RGBA{}:
	default:
		t.Fatal("abandoned request blocked the reader")
	}
	fresh := image.NewRGBA(image.Rect(0, 0, 1, 1))
	go func() {
		img, err := s.frame(t.Context())
		if err == nil && img != fresh {
			err = errors.New("stale frame")
		}
		result <- err
	}()
	select {
	case reply := <-s.requests:
		reply <- fresh
	case err := <-result:
		t.Fatalf("request not accepted: %v", err)
	}
	if err := <-result; err != nil {
		t.Fatal(err)
	}
}

func TestPipeWirePluginDiagnostics(t *testing.T) {
	var diagnostics gstDiagnostics
	for _, chunk := range []string{strings.Repeat("private", 5000), `WARNING: erroneous pipeline: no ele`, `ment "multipartmux" private`} {
		if n, err := diagnostics.Write([]byte(chunk)); err != nil || n != len(chunk) {
			t.Fatalf("short write: %d %v", n, err)
		}
	}
	if got := diagnostics.hint(); got != "missing GStreamer element multipartmux" {
		t.Fatal(got)
	}
}

func TestPipeWireMissingProperty(t *testing.T) {
	for _, key := range []string{"on-disconnect", "keepalive-time"} {
		var diagnostics gstDiagnostics
		if _, err := diagnostics.Write([]byte(`private: no property "` + key + `" in element "pipewiresrc"`)); err != nil {
			t.Fatal(err)
		}
		if got := diagnostics.hint(); got != "GStreamer pipewiresrc lacks "+key+"; update the PipeWire plugin" {
			t.Fatal(got)
		}
	}
}

func TestPipeWireTerminalErrorPrecedesSessionCancellation(t *testing.T) {
	s := &pipeWireFrames{bus: &portalBus{}, requests: make(chan chan *image.RGBA), done: make(chan struct{})}
	s.bus.streamDone = s.Done()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	result := make(chan error, 1)
	go func() { _, err := s.frame(ctx); result <- err }()
	select {
	case <-s.requests:
	case err := <-result:
		t.Fatalf("request not accepted: %v", err)
	}
	s.err = errors.New("missing GStreamer element multipartmux")
	close(s.done)
	cancel()
	if err := <-result; err != s.err {
		t.Fatalf("lost terminal error while waiting: %v", err)
	}
	if img, err := s.frame(ctx); err != s.err || img != nil {
		t.Fatalf("lost terminal error after shutdown: %v", err)
	}
}

func TestPipeWireRepeatedShutdown(t *testing.T) {
	if _, err := os.Stat(gstLaunch); errors.Is(err, os.ErrNotExist) {
		t.Skip("system GStreamer is not installed")
	}
	pipes := func() map[string]bool {
		entries, err := os.ReadDir("/proc/self/fd")
		if err != nil {
			t.Skip("requires procfs")
		}
		out := map[string]bool{}
		for _, entry := range entries {
			target, err := os.Readlink("/proc/self/fd/" + entry.Name())
			if err == nil && strings.HasPrefix(target, "pipe:[") {
				out[target] = true
			}
		}
		return out
	}
	before := pipes()
	for range 3 {
		s, err := startFrameReader(&portalBus{}, nil, image.Pt(8, 6), []string{"videotestsrc", "is-live=true"})
		if err != nil {
			t.Fatal(err)
		}
		s.stop()
		s.stop()
		select {
		case <-s.Done():
		default:
			t.Fatal("reader still alive after shutdown")
		}
	}
	for p := range pipes() {
		if !before[p] {
			t.Errorf("pipe still open after stop: %s", p)
		}
	}
}

func TestPipeWireDiscardBoundary(t *testing.T) {
	for _, truncated := range []bool{false, true} {
		r, w, err := os.Pipe()
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = r.Close() }()
		const size = 256 << 10
		go func() {
			defer func() { _ = w.Close() }()
			data := make([]byte, size)
			if truncated {
				data = data[:size-1]
			} else {
				data = append(data, '!')
			}
			if _, err := w.Write(data); err != nil {
				t.Error(err)
			}
		}()
		discard, closeDiscard := frameDiscarder(r)
		err = discard(size)
		closeDiscard()
		if truncated {
			if !errors.Is(err, io.EOF) {
				t.Fatalf("short idle frame: %v", err)
			}
		} else if trailer, readErr := io.ReadAll(r); err != nil || readErr != nil || string(trailer) != "!" {
			t.Fatalf("frame boundary: %v %v %d", err, readErr, len(trailer))
		}
	}
}

func TestPipeWireFirstFrameStartupBudget(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := &pipeWireFrames{bus: &portalBus{}, requests: make(chan chan *image.RGBA), done: make(chan struct{}), starting: true}
		go func() {
			reply := <-s.requests
			select {
			case <-time.After(6 * time.Second):
				reply <- image.NewRGBA(image.Rect(0, 0, 1, 1))
			case <-t.Context().Done():
			}
		}()
		if _, err := s.frame(t.Context()); err != nil {
			t.Fatal(err)
		}
		start := time.Now()
		if _, err := s.frame(t.Context()); !errors.Is(err, context.DeadlineExceeded) || time.Since(start) != 5*time.Second {
			t.Fatalf("subsequent frame: %v after %v", err, time.Since(start))
		}
	})
}
