//go:build desktop && darwin

package desktop

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/ebitengine/purego/objc"

	"github.com/EvilFreelancer/coddy-agent/external/desktop/shell"
	"github.com/EvilFreelancer/coddy-agent/internal/platform"
)

// Cocoa's application loop must stay on the process's initial thread. The
// command calls Run synchronously; servers and cancellation run on goroutines.
func init() { runtime.LockOSThread() }

const nativeAvailable = true
const nativeUnavailableHint = "macOS 14 or later (isolated persistent WebKit stores) and a GUI session are required"

// What the shell asks the window for. The geometry actions are the ones the
// drag arithmetic of drag.go answers, shared with the X11 backend.
const (
	nativeUndecorate = iota
	nativeDecorate
	nativeMinimise
	nativeMaximise
	nativeClose
	nativeActivate
	nativeMoveBegin
	nativeMoveBy
	nativeResizeBegin
	nativeResizeN
	nativeResizeS
	nativeResizeW
	nativeResizeE
	nativeResizeNW
	nativeResizeNE
	nativeResizeSW
	nativeResizeSE
)

// The launcher window owns this run's application loop and popup registry.
var (
	currentMu sync.Mutex
	current   *nativeWindow
)

func activeWindow() *nativeWindow {
	currentMu.Lock()
	defer currentMu.Unlock()
	return current
}

func setActiveWindow(w *nativeWindow) {
	currentMu.Lock()
	defer currentMu.Unlock()
	current = w
}

func openNativeWindow(ctx context.Context, opts Options, url string) error {
	if err := ctx.Err(); err != nil {
		return nil
	}
	// A framework or symbol this macOS does not carry is an availability
	// failure like any other: `auto` moves on to the browser.
	if err := loadCocoa(); err != nil {
		return fmt.Errorf("%w: %s", errNativeUnavailable, err)
	}
	if !onCocoaMainThread() {
		return errors.New("desktop: the native window must run on the main OS thread")
	}
	// Both before NSApplication or any window: a headless launch must be able
	// to fall back to the browser backend without Cocoa terminating it, and
	// the release binary itself starts on macOS 13, where the named stores
	// that keep agent homes apart do not exist.
	if !isolatedStoresAvailable() || !guiSessionAvailable() {
		return fmt.Errorf("%w: %s", errNativeUnavailable, nativeUnavailableHint)
	}
	// The home keeps the identifier of its system-managed WebKit store, so
	// cookies and localStorage are not mixed between unrelated agent homes.
	store := filepath.Join(opts.Home, "desktop", "webkit")
	if err := os.MkdirAll(store, 0o700); err != nil {
		return err
	}
	identifier, err := nativeStoreID(store, opts.Log)
	if err != nil {
		return err
	}
	w, err := createNativeWindow(opts, url, identifier)
	if err != nil {
		return err
	}
	setActiveWindow(w)
	defer setActiveWindow(nil)
	if opts.Handle != nil {
		opts.Handle.Attach(w)
		defer opts.Handle.Attach(nil)
	}
	w.show()
	nsApp().Send(sel("activateIgnoringOtherApps:"), true)
	request := class("NSURLRequest").Send(sel("requestWithURL:"), class("NSURL").Send(sel("URLWithString:"), nsString(url)))
	w.webview.Send(sel("loadRequest:"), request)
	if opts.StartMinimised {
		w.window.Send(sel("miniaturize:"), objc.ID(0))
	}
	w.refreshFrame()
	done, watcherDone := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(watcherDone)
		select {
		case <-ctx.Done():
			enqueueOnMain(w.closeAll)
		case <-done:
		}
	}()
	w.run()
	close(done)
	<-watcherDone
	w.release()
	return nil
}

// createNativeWindow builds the window, its WKWebView and the delegate that
// answers for both.
//
// A panic here is the Objective-C runtime answering a message this macOS
// shapes differently, which no caller can act on and a browser can serve
// instead, so it is reported as an availability failure rather than ending a
// run that has a second backend.
func createNativeWindow(opts Options, url, identifier string) (w *nativeWindow, err error) {
	defer func() {
		if r := recover(); r != nil {
			w, err = nil, fmt.Errorf("%w: creating it raised %v", errNativeUnavailable, r)
		}
	}()
	application := nsApp()
	application.Send(sel("setActivationPolicy:"), nsApplicationActivationPolicyRegular)
	controller := objc.ID(controllerClass).Send(sel("alloc")).Send(sel("init"))
	if controller == 0 {
		return nil, errors.New("desktop: the window delegate could not be created")
	}
	defer func() {
		if w == nil {
			controller.Send(sel("release"))
		}
	}()

	configuration := class("WKWebViewConfiguration").Send(sel("alloc")).Send(sel("init"))
	defer configuration.Send(sel("release"))
	uuid := class("NSUUID").Send(sel("alloc")).Send(sel("initWithUUIDString:"), nsString(identifier))
	if uuid == 0 {
		return nil, errors.New("desktop: the WebKit store identifier was refused")
	}
	defer uuid.Send(sel("release"))
	configuration.Send(sel("setWebsiteDataStore:"), class("WKWebsiteDataStore").Send(sel("dataStoreForIdentifier:"), uuid))

	w, err = createWebWindow(controller, configuration)
	if err != nil {
		return nil, err
	}
	w.object, w.shellURL, w.log = controller, url, opts.Log
	w.downloads = map[objc.ID]string{}
	w.windows = map[objc.ID]*nativeWindow{w.webview: w}
	w.decorate(opts.Framed)
	application.Send(sel("setDelegate:"), controller)
	installMenu(controller)
	return w, nil
}

func createWebWindow(controller, configuration objc.ID) (*nativeWindow, error) {
	window := class("NSWindow").Send(sel("alloc")).Send(
		sel("initWithContentRect:styleMask:backing:defer:"),
		nsRect{Size: nsSize{Width: 1280, Height: 800}},
		nsWindowStyleMaskTitled|nsWindowStyleMaskClosable|nsWindowStyleMaskMiniaturizable|nsWindowStyleMaskResizable,
		nsBackingStoreBuffered, false)
	if window == 0 {
		return nil, errors.New("desktop: creating the native window failed")
	}
	window.Send(sel("setReleasedWhenClosed:"), false)
	window.Send(sel("setTitle:"), nsString("Coddy"))
	window.Send(sel("setMinSize:"), nsSize{Width: float64(minWindowWidth), Height: float64(minWindowHeight)})

	contentView := window.Send(sel("contentView"))
	webview := class("WKWebView").Send(sel("alloc")).Send(sel("initWithFrame:configuration:"),
		objc.Send[nsRect](contentView, sel("bounds")), configuration)
	if webview == 0 {
		window.Send(sel("release"))
		return nil, errors.New("desktop: creating the WKWebView failed")
	}
	webview.Send(sel("setAutoresizingMask:"), nsViewWidthSizable|nsViewHeightSizable)
	webview.Send(sel("setUIDelegate:"), controller)
	webview.Send(sel("setNavigationDelegate:"), controller)
	window.Send(sel("setContentView:"), webview)
	window.Send(sel("setDelegate:"), controller)
	return &nativeWindow{window: window, webview: webview,
		originalCollectionBehavior: objc.Send[uint64](window, sel("collectionBehavior"))}, nil
}

func (w *nativeWindow) show() {
	w.window.Send(sel("center"))
	w.window.Send(sel("makeKeyAndOrderFront:"), objc.ID(0))
}

// All Cocoa messages are queued onto the main thread. Returning from a shell
// request means the operation was accepted; close never blocks an HTTP handler
// waiting on an application loop that has already stopped.
type nativeWindow struct {
	mu     sync.Mutex // guards the launcher control's state
	closed bool
	chrome shell.WindowFrame
	// AppKit state is confined to the main thread. The registry and shared
	// delegate belong to the launcher, even after its actual NSWindow closes.
	object         objc.ID
	window         objc.ID
	webview        objc.ID
	panel          objc.ID
	shellResponse  bool
	shellCommitted bool
	shellURL       string
	windows        map[objc.ID]*nativeWindow
	retired        []*nativeWindow
	quitting       bool
	// Captured once, before the first decoration change.
	originalCollectionBehavior uint64
	// What each unfinished download was promised, so two of them in flight
	// never agree on the same name.
	downloads map[objc.ID]string
	log       *slog.Logger
	// Only the main-thread geometry handler reads or writes gesture geometry.
	moveStart, resizeStart windowRect
	buttonOffsets          [3]nativeButtonOffset
	buttonShift            float64
}

var _ WindowControl = (*nativeWindow)(nil)
var _ windowActivator = (*nativeWindow)(nil)

func (w *nativeWindow) Supported() bool {
	return !w.isClosed()
}

func (w *nativeWindow) isClosed() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.closed
}

func (w *nativeWindow) setClosed() {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.closed = true
}

// run gives Cocoa the thread until the last window closes.
func (w *nativeWindow) run() {
	if !w.isClosed() {
		onMainThread("the application loop", func() { nsApp().Send(sel("run")) })
	}
}

// closeAll is shared by Quit and cancellation, not the launcher close action.
func (w *nativeWindow) closeAll() {
	w.quitting = true
	for _, window := range w.windows {
		window.window.Send(sel("close"))
	}
}

func (w *nativeWindow) releaseRetired() {
	retired := w.retired
	w.retired = nil
	for _, window := range retired {
		window.webview.Send(sel("stopLoading"))
		window.webview.Send(sel("setUIDelegate:"), objc.ID(0))
		window.webview.Send(sel("setNavigationDelegate:"), objc.ID(0))
		window.window.Send(sel("setDelegate:"), objc.ID(0))
		window.window.Send(sel("release"))
		window.webview.Send(sel("release"))
		window.window, window.webview = 0, 0
	}
}

// release tears down NSApplication's delegate only when the whole run ends.
func (w *nativeWindow) release() {
	onMainThread("releasing the application", func() {
		w.closeAll()
		w.releaseRetired()
		class("NSAppleEventManager").Send(sel("sharedAppleEventManager")).Send(
			sel("removeEventHandlerForEventClass:andEventID:"), kCoreEventClass, kAEQuitApplication)
		application := nsApp()
		application.Send(sel("setDelegate:"), objc.ID(0))
		application.Send(sel("setMainMenu:"), objc.ID(0))
		w.object.Send(sel("release"))
		w.object = 0
	})
}

func (w *nativeWindow) action(action, x, y int) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed {
		return errors.New("desktop: the native window is closed")
	}
	enqueueOnMain(func() { w.perform(action, x, y) })
	return nil
}

func (w *nativeWindow) Undecorate() error        { return w.action(nativeUndecorate, 0, 0) }
func (w *nativeWindow) Decorate() error          { return w.action(nativeDecorate, 0, 0) }
func (w *nativeWindow) Minimise() error          { return w.action(nativeMinimise, 0, 0) }
func (w *nativeWindow) ToggleMaximise() error    { return w.action(nativeMaximise, 0, 0) }
func (w *nativeWindow) Close() error             { return w.action(nativeClose, 0, 0) }
func (w *nativeWindow) activate() error          { return w.action(nativeActivate, 0, 0) }
func (w *nativeWindow) BeginMove(x, y int) error { return w.action(nativeMoveBegin, x, y) }
func (w *nativeWindow) MoveBy(x, y int) error    { return w.action(nativeMoveBy, x, y) }
func (w *nativeWindow) BeginResize() error       { return w.action(nativeResizeBegin, 0, 0) }
func (w *nativeWindow) ResizeBy(dir string, x, y int) error {
	directions := map[string]int{
		"n": nativeResizeN, "s": nativeResizeS, "w": nativeResizeW, "e": nativeResizeE,
		"nw": nativeResizeNW, "ne": nativeResizeNE, "sw": nativeResizeSW, "se": nativeResizeSE,
	}
	action, ok := directions[dir]
	if !ok {
		return errors.New("desktop: unknown resize direction")
	}
	return w.action(action, x, y)
}
func (w *nativeWindow) WaitForWindow(time.Duration) bool { return w.Supported() }

// Frame is a snapshot made on the Cocoa thread, safe for the shell's HTTP handler.
func (w *nativeWindow) Frame() shell.WindowFrame {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.chrome
}

// refreshFrame measures the real standard buttons in the page's coordinate space.
// Keep AppKit's original leading gap after the group, plus room for the menu hitbox.
func (w *nativeWindow) refreshFrame() {
	w.alignStandardButtons()
	chrome := shell.WindowFrame{Kind: shell.FrameSystem}
	left, right := 1e9, 0.0
	for _, kind := range []int{0, 1, 2} {
		button := w.window.Send(sel("standardWindowButton:"), kind)
		if button == 0 {
			continue
		}
		frame := objc.Send[nsRect](button, sel("frame"))
		frame = objc.Send[nsRect](button.Send(sel("superview")), sel("convertRect:toView:"), frame, w.webview)
		left = min(left, frame.Origin.X)
		right = max(right, frame.Origin.X+frame.Size.Width)
	}
	if right > 0 {
		chrome.LeftInset = int(right + left - 2*w.buttonShift)
		if objc.Send[uint64](w.window, sel("styleMask"))&nsWindowStyleMaskFullSizeContentView != 0 {
			chrome.LeftInset += 8 + stripLeftPad
		}
	}
	w.mu.Lock()
	w.chrome = chrome
	w.mu.Unlock()
}

// The visible row starts below the 5px padding and ends at the 38px strip's edge.
const stripCentreY = (5 + 38) / 2.0

// Move the standard buttons and the menu together to preserve the gap.
const stripLeftPad = 4

type nativeButtonOffset struct {
	button, parent    objc.ID
	original, shifted float64
}

// restoreStandardButtons leaves AppKit's own subsequent changes untouched.
func (w *nativeWindow) restoreStandardButtons() {
	for i, offset := range w.buttonOffsets {
		button := w.window.Send(sel("standardWindowButton:"), i)
		if button != 0 && button == offset.button && button.Send(sel("superview")) == offset.parent {
			frame := objc.Send[nsRect](button, sel("frame"))
			if frame.Origin.X == offset.shifted {
				frame.Origin.X = offset.original
				button.Send(sel("setFrameOrigin:"), frame.Origin)
			}
		}
		w.buttonOffsets[i] = nativeButtonOffset{}
	}
	w.buttonShift = 0
}

// The inset names the menu SVG; its hitbox begins seven points earlier.
func nativeButtonShift(left, right float64) float64 {
	return stripLeftPad + max(0, min(2, float64(int(left+right))-8-right))
}

// alignStandardButtons centres the native buttons on the shell's visible row.
// An empty UnifiedCompact toolbar reserves 40px on macOS 26; keep the page's
// 38px strip and adjust only the real buttons, after AppKit lays them out.
func (w *nativeWindow) alignStandardButtons() {
	w.restoreStandardButtons()
	if objc.Send[uint64](w.window, sel("styleMask"))&nsWindowStyleMaskFullSizeContentView == 0 {
		return
	}
	// Resolve pending titlebar constraints first; otherwise AppKit's next
	// layout would reset the origins after an initial or decoration change.
	root := w.window.Send(sel("contentView"))
	for root.Send(sel("superview")) != 0 {
		root = root.Send(sel("superview"))
	}
	root.Send(sel("layoutSubtreeIfNeeded"))
	top := objc.Send[nsRect](w.window, sel("frame")).Size.Height
	left, right, count := 1e9, 0.0, 0
	for _, kind := range []int{0, 1, 2} {
		button := w.window.Send(sel("standardWindowButton:"), kind)
		if button == 0 {
			continue
		}
		frame := objc.Send[nsRect](button.Send(sel("superview")), sel("convertRect:toView:"), objc.Send[nsRect](button, sel("frame")), w.webview)
		left, right, count = min(left, frame.Origin.X), max(right, frame.Origin.X+frame.Size.Width), count+1
	}
	if count == 3 {
		w.buttonShift = nativeButtonShift(left, right)
	}
	for _, kind := range []int{0, 1, 2} {
		button := w.window.Send(sel("standardWindowButton:"), kind)
		if button == 0 {
			continue
		}
		parent := button.Send(sel("superview"))
		frame := objc.Send[nsRect](parent, sel("convertRect:toView:"), objc.Send[nsRect](button, sel("frame")), objc.ID(0))
		frame.Origin.Y = top - stripCentreY - frame.Size.Height/2
		frame = objc.Send[nsRect](parent, sel("convertRect:fromView:"), frame, objc.ID(0))
		original := frame.Origin.X
		frame.Origin.X += w.buttonShift
		w.buttonOffsets[kind] = nativeButtonOffset{button, parent, original, frame.Origin.X}
		button.Send(sel("setFrameOrigin:"), frame.Origin)
	}
}

// perform runs one shell request on Cocoa's main thread.
func (w *nativeWindow) perform(action, x, y int) {
	if w.isClosed() || w.window == 0 {
		return
	}
	switch action {
	case nativeUndecorate:
		w.restoreStandardButtons()
		w.decorate(false)
		w.refreshFrame()
	case nativeDecorate:
		w.restoreStandardButtons()
		w.decorate(true)
		w.refreshFrame()
	case nativeMinimise:
		w.window.Send(sel("miniaturize:"), objc.ID(0))
	case nativeMaximise:
		w.window.Send(sel("zoom:"), objc.ID(0))
		w.refreshFrame()
	case nativeClose:
		w.window.Send(sel("close"))
	case nativeActivate:
		w.window.Send(sel("deminiaturize:"), objc.ID(0))
		w.window.Send(sel("makeKeyAndOrderFront:"), objc.ID(0))
		nsApp().Send(sel("activateIgnoringOtherApps:"), true)
	default:
		w.geometry(action, x, y)
	}
}

// geometry is the drag arithmetic shared with X11. Cocoa only reads and sets
// frames, translating its bottom-left origin to top-left desktop points.
func (w *nativeWindow) geometry(action, x, y int) {
	switch action {
	case nativeMoveBegin:
		cur := w.frame()
		pinned := objc.Send[bool](w.window, sel("isZoomed"))
		if pinned {
			w.window.Send(sel("zoom:"), objc.ID(0))
			w.refreshFrame()
		}
		restored := w.frame()
		plan := planDragStart(pinned, cur, restored, x)
		restored.X, restored.Y = plan.X, plan.Y
		if plan.Restore {
			w.setFrame(restored)
		}
		w.moveStart = restored
	case nativeMoveBy:
		frame := w.frame()
		frame.X, frame.Y = clampMove(w.moveStart.X+x, w.moveStart.Y+y)
		w.setFrame(frame)
	case nativeResizeBegin:
		w.resizeStart = w.frame()
	default:
		directions := [...]string{"n", "s", "w", "e", "nw", "ne", "sw", "se"}
		direction := action - nativeResizeN
		if direction >= 0 && direction < len(directions) {
			if frame, ok := resizeRect(w.resizeStart, directions[direction], x, y); ok {
				w.setFrame(frame)
			}
		}
	}
}

func (w *nativeWindow) frame() windowRect {
	frame := objc.Send[nsRect](w.window, sel("frame"))
	top := desktopTop()
	return windowRect{
		X: int(frame.Origin.X), Y: int(top - (frame.Origin.Y + frame.Size.Height)),
		W: int(frame.Size.Width), H: int(frame.Size.Height),
	}
}

func (w *nativeWindow) setFrame(frame windowRect) {
	top := desktopTop()
	w.window.Send(sel("setFrame:display:"), nsRect{
		Origin: nsPoint{X: float64(frame.X), Y: top - float64(frame.Y) - float64(frame.H)},
		Size:   nsSize{Width: float64(frame.W), Height: float64(frame.H)},
	}, true)
}

// reserveDownload answers where a download may be written, and remembers it
// until the download ends. A destination must not exist - WebKit refuses a
// collision - and two downloads in flight must not be promised one name.
func (w *nativeWindow) reserveDownload(download objc.ID, suggested string) (string, bool) {
	directory := downloadsDirectory()
	if directory == "" {
		return "", false
	}
	if err := os.MkdirAll(directory, 0o700); err != nil {
		nativeWarn("the downloads folder could not be created", err)
		return "", false
	}
	name := filepath.Base(suggested)
	if name == "" || name == "." || name == ".." || name == string(filepath.Separator) {
		name = "download"
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	promised := make(map[string]bool, len(w.downloads))
	for _, path := range w.downloads {
		promised[path] = true
	}
	extension := filepath.Ext(name)
	stem := strings.TrimSuffix(name, extension)
	destination := filepath.Join(directory, name)
	for suffix := 1; promised[destination] || pathExists(destination); suffix++ {
		destination = filepath.Join(directory, fmt.Sprintf("%s-%d%s", stem, suffix, extension))
	}
	w.downloads[download] = destination
	return destination, true
}

func (w *nativeWindow) forgetDownload(download objc.ID) {
	w.mu.Lock()
	defer w.mu.Unlock()
	delete(w.downloads, download)
}

// pathExists reports whether anything at all is at path, a dangling link
// included: WebKit is handed a name nothing occupies.
func pathExists(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

func nativeWarn(message string, err error) {
	var log *slog.Logger
	if w := activeWindow(); w != nil {
		log = w.log
	}
	logger(log).Warn(message, "error", err)
}

// inDelegate runs the body of a delegate method. A panic must not cross back
// into Cocoa, which would end the process: the window keeps running, and the
// caller is given the answer the method's zero value stands for.
func inDelegate(what string, fn func()) {
	defer func() {
		if r := recover(); r != nil {
			nativeWarn(what+" failed", fmt.Errorf("%v", r))
		}
	}()
	fn()
}

// AppKit and WebKit call the shared delegate on the main thread.

func windowWillClose(_ objc.ID, _ objc.SEL, notification objc.ID) {
	inDelegate("closing the window", func() {
		root := activeWindow()
		if root == nil {
			return
		}
		closed := notification.Send(sel("object"))
		for view, window := range root.windows {
			if window.window != closed {
				continue
			}
			window.setClosed()
			delete(root.windows, view)
			if window.panel != 0 {
				window.panel.Send(sel("cancel:"), objc.ID(0))
			}
			// AppKit is still closing the window. Release our ownership
			// on the next loop turn or when run returns.
			root.retired = append(root.retired, window)
			if len(root.windows) == 0 {
				nsApp().Send(sel("stop:"), objc.ID(0))
				wakeApplicationLoop()
			} else {
				enqueueOnMain(root.releaseRetired)
			}
			return
		}
	})
}

// AppKit relays out its title bar on resizing and zooming; restore the
// unified alignment after each layout, including a decoration roundtrip.
func windowDidResize(_ objc.ID, _ objc.SEL, notification objc.ID) {
	inDelegate("laying out the title bar", func() {
		if w := activeWindow(); w != nil && !w.isClosed() && notification.Send(sel("object")) == w.window {
			w.refreshFrame()
		}
	})
}

func quitAction(_ objc.ID, _ objc.SEL, _ objc.ID) {
	inDelegate("the quit request", func() {
		if w := activeWindow(); w != nil {
			w.closeAll()
		}
	})
}

func applicationWillFinishLaunching(self objc.ID, _ objc.SEL, _ objc.ID) {
	// Replace AppKit's quit handler after it installs the standard handlers.
	// AppKit's deferred termination enters a nested loop; the Go caller must
	// instead regain control to stop its HTTP surface and exit normally.
	inDelegate("installing the quit handler", func() {
		class("NSAppleEventManager").Send(sel("sharedAppleEventManager")).Send(
			sel("setEventHandler:andSelector:forEventClass:andEventID:"),
			self, sel("handleQuitEvent:withReplyEvent:"), kCoreEventClass, kAEQuitApplication)
	})
}

// handleQuitEvent returns normally, which acknowledges the system request
// without a veto.
func handleQuitEvent(self objc.ID, cmd objc.SEL, _, _ objc.ID) { quitAction(self, cmd, 0) }

// WebKit turns both the HTML download attribute and attachment responses into
// WKDownload objects, each announced through one of the two pairs below.

func decideNavigationAction(_ objc.ID, _ objc.SEL, _, action objc.ID, handler *nativeBlock) {
	policy := wkNavigationActionPolicyAllow
	inDelegate("deciding a navigation", func() {
		if boolOf(action, "shouldPerformDownload") {
			policy = wkNavigationActionPolicyDownload
		}
	})
	handler.call(uintptr(policy))
}

func decideNavigationResponse(_ objc.ID, _ objc.SEL, view, response objc.ID, handler *nativeBlock) {
	policy := wkNavigationResponsePolicyAllow
	inDelegate("deciding a response", func() {
		answer := response.Send(sel("response"))
		isHTTP := objc.Send[bool](answer, sel("isKindOfClass:"), objc.GetClass("NSHTTPURLResponse"))
		var disposition string
		if isHTTP {
			disposition = goString(answer.Send(sel("valueForHTTPHeaderField:"), nsString("Content-Disposition")))
		}
		if !boolOf(response, "canShowMIMEType") || strings.HasPrefix(strings.ToLower(disposition), "attachment") {
			policy = wkNavigationResponsePolicyDownload
			return
		}
		if root := activeWindow(); root != nil && boolOf(response, "isForMainFrame") {
			if window := root.windows[view]; window != nil {
				url := absoluteURL(answer.Send(sel("URL")))
				window.shellResponse = isHTTP && (url == root.shellURL || url == root.shellURL+"#detached") &&
					objc.Send[int](answer, sel("statusCode")) == 200 &&
					goString(answer.Send(sel("valueForHTTPHeaderField:"), nsString(shell.MarkerHeader))) == "1"
			}
		}
	})
	handler.call(uintptr(policy))
}

func didStartNavigation(_ objc.ID, _ objc.SEL, view, _ objc.ID) {
	inDelegate("starting a navigation", func() {
		if root := activeWindow(); root != nil {
			if window := root.windows[view]; window != nil {
				window.shellResponse = false
			}
		}
	})
}

func didCommitNavigation(_ objc.ID, _ objc.SEL, view, _ objc.ID) {
	inDelegate("recording the committed page", func() {
		if root := activeWindow(); root != nil {
			if window := root.windows[view]; window != nil {
				window.shellCommitted = window.shellResponse
				window.shellResponse = false
			}
		}
	})
}

func actionBecameDownload(self objc.ID, _ objc.SEL, _, _, download objc.ID) {
	inDelegate("adopting a download", func() { download.Send(sel("setDelegate:"), self) })
}

func responseBecameDownload(self objc.ID, _ objc.SEL, _, _, download objc.ID) {
	inDelegate("adopting a download", func() { download.Send(sel("setDelegate:"), self) })
}

func decideDownloadDestination(_ objc.ID, _ objc.SEL, download, _, suggested objc.ID, handler *nativeBlock) {
	var destination objc.ID
	inDelegate("choosing a download destination", func() {
		w := activeWindow()
		if w == nil {
			return
		}
		path, ok := w.reserveDownload(download, goString(suggested))
		if !ok {
			return
		}
		destination = class("NSURL").Send(sel("fileURLWithPath:"), nsString(path))
	})
	handler.call(uintptr(destination))
}

func downloadFinished(_ objc.ID, _ objc.SEL, download objc.ID) {
	inDelegate("finishing a download", func() {
		if w := activeWindow(); w != nil {
			w.forgetDownload(download)
		}
	})
}

func downloadFailed(_ objc.ID, _ objc.SEL, download, _, _ objc.ID) {
	inDelegate("failing a download", func() {
		if w := activeWindow(); w != nil {
			w.forgetDownload(download)
		}
	})
}

// runOpenPanel answers a page's file input with the system's own picker, as a
// sheet of the window it was asked from.
func runOpenPanel(_ objc.ID, _ objc.SEL, view, parameters, _ objc.ID, handler *nativeBlock) {
	asked := false
	inDelegate("opening the file picker", func() {
		root := activeWindow()
		if root == nil || root.quitting {
			return
		}
		w := root.windows[view]
		if w == nil || w.panel != 0 {
			return
		}
		panel := class("NSOpenPanel").Send(sel("openPanel"))
		if panel == 0 {
			return
		}
		panel.Send(sel("setAllowsMultipleSelection:"), boolOf(parameters, "allowsMultipleSelection"))
		panel.Send(sel("setCanChooseDirectories:"), boolOf(parameters, "allowsDirectories"))
		panel.Send(sel("setCanChooseFiles:"), true)
		// The sheet answers after this method has returned, and WebKit's
		// handler belongs to the call: keep it alive until it is answered.
		answer := handler.retain()
		completion := objc.NewBlock(func(_ objc.Block, response int) {
			defer answer.release()
			var urls objc.ID
			w.panel = 0
			if response == nsModalResponseOK && !w.isClosed() {
				urls = panel.Send(sel("URLs"))
			}
			answer.call(uintptr(urls))
		})
		w.panel = panel
		panel.Send(sel("beginSheetModalForWindow:completionHandler:"), w.window, completion)
		// The sheet copied the block; this run's own reference is finished.
		completion.Release()
		asked = true
	})
	if !asked {
		handler.call(0)
	}
}

func createWebView(_ objc.ID, _ objc.SEL, view, configuration, action, _ objc.ID) (popup objc.ID) {
	inDelegate("opening a new window", func() {
		url, ok := externalURL(action)
		if !ok {
			return
		}
		root := activeWindow()
		target := absoluteURL(url)
		if root != nil && target == root.shellURL+"#detached" {
			source := action.Send(sel("sourceFrame"))
			window := root.windows[view]
			if root.quitting || window == nil || !window.shellCommitted || !nativeDetachAllowed(root.shellURL,
				absoluteURL(source.Send(sel("request")).Send(sel("URL"))), absoluteURL(view.Send(sel("URL"))),
				target, boolOf(source, "isMainFrame")) {
				return
			}
			child, err := createWebWindow(root.object, configuration)
			if err != nil {
				nativeWarn("opening a detached window failed", err)
				return
			}
			root.windows[child.webview] = child
			child.window.Send(sel("setTabbingMode:"), nsWindowTabbingModeDisallowed)
			child.show()
			// Returning this view lets WebKit load the requested page with
			// its opener intact. Loading it ourselves would break that link.
			popup = child.webview
			return
		}
		class("NSWorkspace").Send(sel("sharedWorkspace")).Send(sel("openURL:"), url)
	})
	return popup
}

func absoluteURL(url objc.ID) string { return goString(url.Send(sel("absoluteString"))) }

func webViewDidClose(_ objc.ID, _ objc.SEL, view objc.ID) {
	inDelegate("closing a detached window", func() {
		if root := activeWindow(); root != nil {
			if child := root.windows[view]; child != nil && child != root {
				child.window.Send(sel("close"))
			}
		}
	})
}

func nativeStoreID(dir string, log *slog.Logger) (string, error) {
	path := filepath.Join(dir, "id")
	b, err := os.ReadFile(path)
	if err == nil {
		value := strings.TrimSpace(string(b))
		if len(value) == 36 && value[8] == '-' && value[13] == '-' && value[18] == '-' && value[23] == '-' {
			// Only the version 4 identifier this function writes is kept.
			// +[WKWebsiteDataStore dataStoreForIdentifier:] raises
			// NSInvalidArgumentException for the all-zero identifier and for
			// ...0001, which WTF::UUID keeps for its own empty and deleted
			// values, and an uncaught Objective-C exception ends the process
			// instead of opening a window. Both fail the version and variant
			// bits below, so no identifier that reaches WebKit can raise.
			if decoded, decodeErr := hex.DecodeString(strings.ReplaceAll(value, "-", "")); decodeErr == nil &&
				len(decoded) == 16 && decoded[6]>>4 == 4 && decoded[8]>>6 == 0b10 {
				return value, nil
			}
		}
		err = errors.New("invalid WebKit store identifier")
	}
	if !errors.Is(err, os.ErrNotExist) && log != nil {
		log.Warn("the WebKit store identifier could not be used; creating a new store", "path", path, "error", err)
	}
	var id [16]byte
	if _, err := rand.Read(id[:]); err != nil {
		return "", err
	}
	id[6] = (id[6] & 0x0f) | 0x40
	id[8] = (id[8] & 0x3f) | 0x80
	value := fmt.Sprintf("%x-%x-%x-%x-%x", id[:4], id[4:6], id[6:8], id[8:10], id[10:])
	if _, err := platform.WritePrivateFileReplacing(path, []byte(value+"\n")); err != nil {
		return "", err
	}
	return value, nil
}
