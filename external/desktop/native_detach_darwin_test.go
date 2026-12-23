//go:build desktop && darwin

package desktop

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/ebitengine/purego/objc"

	"github.com/EvilFreelancer/coddy-agent/external/desktop/shell"
)

func TestNativeDetachIntegration(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	home := t.TempDir()
	cmd := nativeTestCommand(ctx, os.Args[0], "-test.run=^TestNativeDetachIntegration$")
	cmd.Env = append(cmd.Env, "CODDY_NATIVE_DETACH_HELPER=1", "HOME="+home,
		"CFFIXED_USER_HOME="+home, "CODDY_HOME="+filepath.Join(home, "coddy"))
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("native detach: %v\n%s", err, output)
	}
}

func nativeDetachIntegration() error {
	ctx, cancel := context.WithTimeout(context.Background(), 80*time.Second)
	defer cancel()
	handle := NewWindowHandle()
	reports := make(chan string, 8)
	serverStopped := make(chan struct{})
	driver := make(chan error, 1)
	go func() {
		err := driveNativeDetach(ctx, handle, reports)
		driver <- err
		if err != nil {
			cancel()
		}
	}()
	err := Run(ctx, Options{Home: os.Getenv("CODDY_HOME"), Window: WindowNative, Handle: handle,
		Serve: func(ctx context.Context, addr string) error {
			defer close(serverStopped)
			ln, err := net.Listen("tcp", addr)
			if err != nil {
				return err
			}
			mux := http.NewServeMux()
			mux.HandleFunc(shell.Prefix, func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set(shell.MarkerHeader, "1")
				_, _ = fmt.Fprint(w, `<!doctype html>
					<button style="width:150px;height:120px" onclick="detach()">Detach</button>
					<script>
					const report = msg => fetch('/report?value=' + encodeURIComponent(msg));
					const depth = window.depth = opener ? opener.depth + 1 : 0;
					const detach = () => {
						if (!window.open('/desktop/#detached', '_blank', 'popup,width=800,height=600')) report('no WindowProxy');
					};
					report(location.hash === (depth ? '#detached' : '') ? String(depth) : 'wrong shell');
				</script>`)
			})
			mux.HandleFunc("/report", func(w http.ResponseWriter, r *http.Request) {
				select {
				case reports <- r.URL.Query().Get("value"):
				case <-r.Context().Done():
				}
				w.WriteHeader(http.StatusNoContent)
			})
			srv := &http.Server{Handler: mux, ReadHeaderTimeout: 5 * time.Second}
			go func() { _ = srv.Serve(ln) }()
			<-ctx.Done()
			return srv.Close()
		},
	})
	if err != nil {
		return err
	}
	if err := <-driver; err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("closing the last detached window did not stop Run: %w", err)
	}
	select {
	case <-serverStopped:
		return nil
	default:
		return errors.New("Run returned before the HTTP server stopped")
	}
}

func driveNativeDetach(ctx context.Context, handle *WindowHandle, reports <-chan string) error {
	wait := func(want string, bound time.Duration) error {
		select {
		case got := <-reports:
			if got != want {
				return fmt.Errorf("shell reported %q, want %q", got, want)
			}
			return nil
		case <-time.After(bound):
			return fmt.Errorf("shell never reported %q", want)
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	eval := func(view objc.ID, script string) {
		view.Send(sel("evaluateJavaScript:completionHandler:"), nsString(script), objc.ID(0))
	}
	if err := wait("0", 55*time.Second); err != nil {
		return err
	}
	if err := nativePointerGesture(ctx, 70, 70, 0, 0, 1); err != nil {
		return err
	}
	if err := wait("1", 5*time.Second); err != nil {
		return err
	}
	var child, childView, grandchildView objc.ID
	if err := nativeOnMain(ctx, func(w *nativeWindow) {
		child = nsApp().Send(sel("keyWindow"))
		mask := objc.Send[uint64](child, sel("styleMask"))
		if child == 0 || child == w.window || mask&nsWindowStyleMaskTitled == 0 || mask&nsWindowStyleMaskFullSizeContentView != 0 {
			return
		}
		childView = child.Send(sel("contentView"))
		clickDetachedWindow(child)
	}); err != nil {
		return err
	}
	if childView == 0 {
		return errors.New("detached shell did not have its own normally framed window")
	}
	if err := wait("2", 5*time.Second); err != nil {
		return err
	}
	if err := nativeOnMain(ctx, func(_ *nativeWindow) {
		grandchildView = nsApp().Send(sel("keyWindow")).Send(sel("contentView"))
	}); err != nil {
		return err
	}
	if grandchildView == 0 || grandchildView == childView {
		return errors.New("nested detach did not create its own window")
	}
	if err := handle.Close(); err != nil {
		return err
	}
	if err := nativeOnMain(ctx, func(_ *nativeWindow) {
		eval(childView, "window.close()")
		eval(grandchildView, "report('still serving')")
	}); err != nil {
		return err
	}
	if err := wait("still serving", 5*time.Second); err != nil {
		return err
	}
	deadline := time.NewTimer(5 * time.Second)
	defer deadline.Stop()
	for {
		var remaining int
		if err := nativeOnMain(ctx, func(w *nativeWindow) { remaining = len(w.windows) }); err != nil {
			return err
		}
		if remaining == 1 {
			break
		}
		select {
		case <-deadline.C:
			return fmt.Errorf("%d native windows remain after closing the launcher and intermediate child", remaining)
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(25 * time.Millisecond):
		}
	}
	return nativeOnMain(ctx, func(_ *nativeWindow) { eval(grandchildView, "window.close()") })
}

func clickDetachedWindow(window objc.ID) {
	frame := objc.Send[nsRect](window, sel("frame"))
	windowNumber := objc.Send[int64](window, sel("windowNumber"))
	for _, kind := range []int{1, 2} { // left mouse down, left mouse up
		event := class("NSEvent").Send(sel("mouseEventWithType:location:modifierFlags:timestamp:windowNumber:context:eventNumber:clickCount:pressure:"),
			kind, nsPoint{X: 70, Y: frame.Size.Height - 70}, uint64(0), objc.Send[float64](class("NSProcessInfo").Send(sel("processInfo")), sel("systemUptime")),
			windowNumber, objc.ID(0), int64(1), int64(1), float64(1))
		nsApp().Send(sel("sendEvent:"), event)
	}
}
