//go:build computeruse && linux && !android

package computeruse

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"io"
	"os"
	"os/exec"
	"time"

	"github.com/godbus/dbus/v5"
	"golang.org/x/sys/unix"

	"github.com/EvilFreelancer/coddy-agent/internal/platform"
)

const gstLaunch = "/usr/bin/gst-launch-1.0"

func (b *portalBus) openFrames(ctx context.Context, session dbus.ObjectPath, node uint32, size image.Point) (waylandFrames, error) {
	if err := b.checkSession(); err != nil {
		return nil, err
	}
	if node == 0 || node == ^uint32(0) || !validPipeWireSize(size) {
		return nil, errors.New("invalid PipeWire monitor node or size")
	}
	if session == "" || session != b.session || b.owner == "" || b.conn == nil || !b.conn.SupportsUnixFDs() {
		return nil, errors.New("PipeWire requires an active Wayland portal with file descriptor passing")
	}
	obj := b.conn.Object(b.owner, portalPath)
	call := obj.CallWithContext(ctx, screenCast+"OpenPipeWireRemote", 0, session, portalOptions{})
	if call.Err != nil {
		return nil, fmt.Errorf("opening portal PipeWire connection: %w", call.Err)
	}
	remote, err := pipeWireRemote(call.Body)
	if err != nil {
		return nil, err
	}
	defer func() { _ = remote.Close() }()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := b.checkSession(); err != nil {
		return nil, err
	}
	// Never fall back to the default server or an unselected node.
	source := []string{"pipewiresrc", "fd=3", fmt.Sprintf("path=%d", node), "keepalive-time=250", "on-disconnect=error"}
	s, err := startFrameReader(b, remote, size, source)
	if err != nil {
		return nil, err
	}
	return s, nil
}

// Store converts ordinary integers to UnixFD too. Only accept a descriptor
// actually received over the bus, never a number naming a local file.
func pipeWireRemote(body []any) (*os.File, error) {
	seen := make(map[dbus.UnixFD]bool)
	for _, value := range body {
		fd, ok := value.(dbus.UnixFD)
		if !ok || fd < 0 || seen[fd] {
			continue
		}
		file := os.NewFile(uintptr(fd), "portal PipeWire remote")
		if len(body) == 1 {
			return file, nil
		}
		seen[fd] = true
		_ = file.Close()
	}
	return nil, errors.New("invalid portal PipeWire descriptor")
}

func validPipeWireSize(size image.Point) bool {
	return size.X > 0 && size.Y > 0 && size.X <= (32<<20)/size.Y
}

type pipeWireFrames struct {
	bus      *portalBus
	requests chan chan *image.RGBA
	done     chan struct{}
	cancel   context.CancelFunc
	starting bool  // accessed only by the serialized desktop calls
	err      error // published by closing done
}

// Keep a bounded tail only to identify missing elements. Never forward a
// child log, which may contain private node names or arbitrary plugin text.
type gstDiagnostics struct{ tail [1024]byte }

func (d *gstDiagnostics) Write(p []byte) (int, error) {
	n := min(len(d.tail), len(p))
	copy(d.tail[:], d.tail[n:])
	copy(d.tail[len(d.tail)-n:], p[len(p)-n:])
	return len(p), nil
}

func (d *gstDiagnostics) hint() string {
	for _, key := range []string{"on-disconnect", "keepalive-time"} {
		if bytes.Contains(d.tail[:], []byte(`no property "`+key+`" in element "pipewiresrc"`)) {
			return "GStreamer pipewiresrc lacks " + key + "; update the PipeWire plugin"
		}
	}
	for _, name := range []string{"pipewiresrc", "identity", "videorate", "videoconvert", "multipartmux", "fdsink", "videotestsrc"} {
		if bytes.Contains(d.tail[:], []byte(`no element "`+name+`"`)) {
			return "missing GStreamer element " + name
		}
	}
	return "check monitor scale and GStreamer pipewiresrc with keepalive-time and on-disconnect, identity, videorate, videoconvert, multipartmux and fdsink"
}

func startFrameReader(bus *portalBus, remote *os.File, size image.Point, source []string) (*pipeWireFrames, error) {
	if !validPipeWireSize(size) {
		return nil, errors.New("invalid PipeWire frame size")
	}
	// No scaling or queue. Drop before converting; preserve buffer boundaries
	// with multipart headers (no pixel encoding, even for static desktops).
	caps := fmt.Sprintf("video/x-raw,width=%d,height=%d", size.X, size.Y)
	args := append([]string{"-q"}, source...)
	args = append(args, "!", caps, "!", "identity", "drop-buffer-flags=corrupted+decode-only",
		"!", "videorate", "max-rate=5", "drop-only=true", "!", "videoconvert", "!", caps+",format=RGBA",
		"!", "multipartmux", "boundary=coddyframe", "!", "fdsink", "fd=4", "sync=false", "enable-last-sample=false")
	read, write, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	defer func() { _ = write.Close() }()
	// Per-action contexts expire between calls. The Wayland session owns
	// this process. Neither diagnostics nor environment come from the caller.
	ctx, cancel := context.WithCancel(context.Background())
	cmd := exec.CommandContext(ctx, gstLaunch, args...)
	cmd.Dir = "/"
	cmd.Env = []string{"LANG=C", "XDG_DATA_HOME=/dev/null", "XDG_CACHE_HOME=/dev/null"}
	cmd.ExtraFiles = []*os.File{remote, write}
	var diagnostics gstDiagnostics
	cmd.Stderr = &diagnostics
	cmd.WaitDelay = time.Second
	platform.AdaptCommand(cmd)
	if err := cmd.Start(); err != nil {
		cancel()
		_ = read.Close()
		return nil, fmt.Errorf("starting PipeWire capture (requires GStreamer gst-launch-1.0): %w", err)
	}
	s := &pipeWireFrames{bus: bus, starting: true, requests: make(chan chan *image.RGBA), done: make(chan struct{}), cancel: cancel}
	go func() {
		// Wait independently: an inherited writer must not keep a dead
		// pipeline alive. Conversely, malformed input must kill the child.
		exited := make(chan error, 1)
		go func() {
			err := cmd.Wait()
			exited <- errors.Join(err, read.Close())
		}()
		err := s.readFrames(read, size)
		cancel()
		err = errors.Join(err, <-exited)
		s.err = fmt.Errorf("PipeWire stream ended (%s): %w", diagnostics.hint(), err)
		close(s.done)
	}()
	return s, nil
}

// A 4K monitor at 5 fps sends 166 MB/s even while idle. Drain the pipe
// in the kernel where possible. RawConn.Read keeps shutdown interruptible.
func frameDiscarder(r io.Reader) (discard func(int) error, closeDiscard func()) {
	fallback := func(n int) error {
		_, err := io.CopyN(io.Discard, r, int64(n))
		return err
	}
	pipe, ok := r.(*os.File)
	if !ok {
		return fallback, func() {}
	}
	raw, err := pipe.SyscallConn()
	if err != nil {
		return fallback, func() {}
	}
	null, err := unix.Open(os.DevNull, unix.O_WRONLY|unix.O_CLOEXEC, 0)
	if err != nil {
		return fallback, func() {}
	}
	return func(left int) error {
		err := raw.Read(func(fd uintptr) bool {
			for left > 0 {
				n, err := unix.Splice(int(fd), nil, null, nil, left, unix.SPLICE_F_NONBLOCK)
				if err == unix.EINTR {
					continue
				}
				if err != nil || n == 0 {
					return err != unix.EAGAIN
				}
				left -= int(n) // splice cannot return more than left.
			}
			return true
		})
		if err != nil || left == 0 {
			return err
		}
		// A sandbox can reject splice. Read only the unconsumed suffix.
		return fallback(left)
	}, func() { _ = unix.Close(null) }
}

func (s *pipeWireFrames) readFrames(r io.Reader, size image.Point) error {
	if !validPipeWireSize(size) {
		return errors.New("invalid PipeWire frame size")
	}
	n := size.X * size.Y * 4
	header := []byte(fmt.Sprintf("--coddyframe\r\nContent-Type: video/x-raw\r\nContent-Length: %d\r\n\r\n", n))
	buf := make([]byte, len(header))
	discard, closeDiscard := frameDiscarder(r)
	defer closeDiscard()
	for {
		// Only accept a request BEFORE reading the next header. A frame
		// already in progress when an action starts is never eligible.
		var reply chan *image.RGBA
		select {
		case reply = <-s.requests:
		default:
		}
		if _, err := io.ReadFull(r, buf); err != nil {
			return err
		}
		if !bytes.Equal(buf, header) {
			return errors.New("invalid GStreamer frame format or length")
		}
		var img *image.RGBA
		if reply == nil {
			if err := discard(n); err != nil {
				return err
			}
		} else {
			img = image.NewRGBA(image.Rectangle{Max: size})
			if _, err := io.ReadFull(r, img.Pix); err != nil {
				return err
			}
		}
		if _, err := io.ReadFull(r, buf[:2]); err != nil {
			return err
		}
		if string(buf[:2]) != "\r\n" {
			return errors.New("invalid GStreamer frame trailer")
		}
		if reply != nil {
			reply <- img // private one-slot channel, even if the caller left
		}
	}
}

func (s *pipeWireFrames) status(ctx context.Context) error {
	err := s.bus.checkSession()
	if err == nil && ctx.Err() != nil {
		err = fmt.Errorf("waiting for PipeWire frame: %w", ctx.Err())
	}
	// The session watcher cancels the action on Done. Check the transport
	// last so neither that cancellation nor checkSession hides the cause.
	select {
	case <-s.done:
		return s.err
	default:
		return err
	}
}

func (s *pipeWireFrames) frame(ctx context.Context) (*image.RGBA, error) {
	if err := s.status(ctx); err != nil {
		return nil, err
	}
	timeout := 5 * time.Second
	if s.starting {
		// The isolated process scans system plugins before its first frame.
		timeout = 15 * time.Second
		s.starting = false
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	reply := make(chan *image.RGBA, 1)
	select {
	case <-ctx.Done():
		return nil, s.status(ctx)
	case <-s.done:
		return nil, s.err
	case s.requests <- reply:
	}
	select {
	case <-ctx.Done():
		return nil, s.status(ctx)
	case <-s.done:
		return nil, s.err
	case img := <-reply:
		if err := s.status(ctx); err != nil {
			return nil, err
		}
		return img, nil
	}
}

func (s *pipeWireFrames) Done() <-chan struct{} { return s.done }

func (s *pipeWireFrames) stop() {
	s.cancel()
	<-s.done
}
