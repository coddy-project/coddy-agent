//go:build computeruse

// Package computeruse maps model-visible frames to desktop coordinates.
package computeruse

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"image/png"
	"math"
	"os"
	"runtime"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"golang.org/x/image/draw"
)

// One lease spans the script, so another Coddy session cannot move the
// pointer between a click and the text intended for the clicked control.
var busy = make(chan struct{}, 1)

type leaseKey struct{}
type optionsKey struct{}

// TransientFrame identifies a capture that must not be saved as a chat asset.
func TransientFrame(ctx context.Context) bool {
	l, _ := ctx.Value(leaseKey{}).(*lease)
	if l == nil {
		return false
	}
	_, ok := l.platform.(interface{ transientFrame() })
	return ok
}

// Desktop calls are serialized by evalDispatch. Keep the last observed
// pointer only for this batch, never across permission dialogs.
type lease struct {
	pointer  *image.Point
	platform driver
	cleanup  func()
}

func Acquire(ctx context.Context) (context.Context, func(), error) {
	if ctx.Value(leaseKey{}) != nil {
		return ctx, func() {}, nil
	}
	select {
	case busy <- struct{}{}:
		l := &lease{}
		return context.WithValue(ctx, leaseKey{}, l), func() {
			defer func() { <-busy }()
			if l.platform != nil {
				l.cleanup()
			}
		}, nil
	default:
		return ctx, nil, errors.New("another script controls the desktop")
	}
}

type region struct {
	X      *int `json:"x"`
	Y      *int `json:"y"`
	Width  int  `json:"width"`
	Height int  `json:"height"`
}

type action struct {
	Name    string  `json:"action"`
	Window  string  `json:"window"`
	Region  *region `json:"region"`
	X       *int    `json:"x"`
	Y       *int    `json:"y"`
	ToX     *int    `json:"to_x"`
	ToY     *int    `json:"to_y"`
	Steps   int     `json:"steps"`
	Timeout int     `json:"timeout_ms"`
	Text    string  `json:"text"`
	Key     string  `json:"key"`
	Ref     string  `json:"ref"`
}

type driver interface {
	windows() (any, error)
	resolve(selector string, focus bool) (target, error)
	controls(target) (any, error)
	capture(target, image.Rectangle) (*image.RGBA, error)
	cursor() (image.Point, error)
	input(context.Context, target, action, image.Point, image.Point) (image.Point, error)
}

type frame struct {
	Action  string `json:"action"`
	Width   int    `json:"width"`
	Height  int    `json:"height"`
	X       int    `json:"x"`
	Y       int    `json:"y"`
	Changed bool   `json:"changed"`
}

func size(r image.Rectangle) image.Point { return sizeFor(r, DefaultOptions().Resolution) }

func sizeFor(r image.Rectangle, resolution image.Point) image.Point {
	if resolution == (image.Point{}) {
		return r.Size()
	}
	scale := min(1.0, float64(resolution.X)/float64(r.Dx()), float64(resolution.Y)/float64(r.Dy()))
	return image.Pt(max(1, int(math.Round(float64(r.Dx())*scale))), max(1, int(math.Round(float64(r.Dy())*scale))))
}

func cropFor(bounds image.Rectangle, r *region, resolution image.Point) (image.Rectangle, error) {
	if r == nil {
		return bounds, nil
	}
	s := sizeFor(bounds, resolution)
	if r.X == nil || r.Y == nil || *r.X < 0 || *r.Y < 0 || r.Width < 1 || r.Height < 1 || *r.X > s.X-r.Width || *r.Y > s.Y-r.Height {
		return image.Rectangle{}, errors.New("region must be inside the full frame")
	}
	return image.Rect(*r.X*bounds.Dx()/s.X, *r.Y*bounds.Dy()/s.Y,
		((*r.X+r.Width)*bounds.Dx()+s.X-1)/s.X, ((*r.Y+r.Height)*bounds.Dy()+s.Y-1)/s.Y).Add(bounds.Min), nil
}

func point(bounds image.Rectangle, x, y *int) (image.Point, error) {
	return pointFor(bounds, x, y, DefaultOptions().Resolution)
}

func pointFor(bounds image.Rectangle, x, y *int, resolution image.Point) (image.Point, error) {
	s := sizeFor(bounds, resolution)
	if x == nil || y == nil || *x < 0 || *x >= s.X || *y < 0 || *y >= s.Y {
		return image.Point{}, fmt.Errorf("x,y must be inside the %dx%d frame", s.X, s.Y)
	}
	px, py := *x, *y
	return image.Pt((2*px+1)*bounds.Dx()/(2*s.X), (2*py+1)*bounds.Dy()/(2*s.Y)).Add(bounds.Min), nil
}

// Return the frame pixel whose center is closest to a native point. This is
// the exact inverse of point for positions produced by it.
func framePoint(bounds image.Rectangle, s image.Point, p image.Point) image.Point {
	p = p.Sub(bounds.Min)
	return image.Pt((2*p.X+1)*s.X/(2*bounds.Dx()), (2*p.Y+1)*s.Y/(2*bounds.Dy()))
}

func validateFor(a action, bounds image.Rectangle, resolution image.Point) (from, to image.Point, err error) {
	switch a.Name {
	case "screenshot", "controls", "focus":
	case "wait":
		if a.Timeout < 1 || a.Timeout > 5000 {
			err = errors.New("timeout_ms must be 1..5000")
		}
	case "type":
		if a.Text == "" || utf8.RuneCountInString(a.Text) > 256 || strings.IndexFunc(a.Text, unicode.IsControl) >= 0 {
			err = errors.New("type requires 1..256 characters without control codes")
		}
	case "key":
		if a.Key == "" || len(a.Key) > 50 {
			err = errors.New("invalid key chord")
		}
	case "move", "scroll", "click", "right_click", "double_click", "drag":
		if a.Ref != "" {
			if a.Window == "" || !strings.HasSuffix(a.Name, "click") || a.X != nil || a.Y != nil || a.Region != nil {
				err = errors.New("use a control ref with a window click only")
			}
			return
		}
		if bounds.Empty() {
			if a.X == nil || a.Y == nil || *a.X < 0 || *a.Y < 0 || a.Name == "drag" && (a.ToX == nil || a.ToY == nil || *a.ToX < 0 || *a.ToY < 0) {
				err = errors.New("coordinates must be non-negative")
			}
		} else {
			from, err = pointFor(bounds, a.X, a.Y, resolution)
			if err == nil && a.Name == "drag" {
				to, err = pointFor(bounds, a.ToX, a.ToY, resolution)
			}
		}
		if a.Name == "scroll" && (a.Steps == 0 || a.Steps < -20 || a.Steps > 20) {
			err = errors.New("scroll requires 1..20 signed steps")
		}
	default:
		err = errors.New("unknown computer action")
	}
	return
}

// RunNative returns metadata separately so JavaScript never sees pixel data.
func RunNative(ctx context.Context, args string) (string, []byte, error) {
	return RunConfigured(ctx, args, DefaultOptions())
}

func RunConfigured(ctx context.Context, args string, opts Options) (string, []byte, error) {
	if err := opts.validate(); err != nil {
		return "", nil, err
	}
	a, err := parseAction(ctx, args)
	if err != nil {
		return "", nil, err
	}
	if err := opts.checkAction(a); err != nil {
		return "", nil, err
	}
	if err := checkBackend(opts.Backend); err != nil {
		return "", nil, err
	}
	d, closeDriver, err := openNative(context.WithValue(ctx, optionsKey{}, opts))
	if err != nil {
		return "", nil, err
	}
	defer closeDriver()
	if !backendMatches(opts.Backend, d) {
		return "", nil, errors.New("desktop backend changed during selection")
	}
	if scoped, ok := d.(interface{ actionContext() context.Context }); ok {
		ctx = scoped.actionContext()
	}
	return performConfigured(ctx, d, a, opts)
}

// Do not let a malformed scope silently turn into global input. JSON null
// otherwise decodes into a zero-valued window, crop or control reference.
func checkFields(args string, a action) error {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal([]byte(args), &fields); err != nil {
		return err
	}
	for name, value := range fields {
		if string(value) == "null" {
			return fmt.Errorf("null %s is not a desktop argument", name)
		}
		valid := false
		switch name {
		case "action":
			valid = true
		case "window":
			valid = strings.TrimSpace(a.Window) != "" && a.Name != "windows"
		case "region":
			valid = a.Name != "windows" && a.Name != "controls" && a.Name != "focus"
		case "ref":
			valid = a.Ref != "" && strings.HasSuffix(a.Name, "click")
		case "x", "y":
			valid = a.Name == "move" || a.Name == "drag" || a.Name == "scroll" || strings.HasSuffix(a.Name, "click")
		case "to_x", "to_y":
			valid = a.Name == "drag"
		case "timeout_ms":
			valid = a.Name == "wait"
		case "steps":
			valid = a.Name == "scroll"
		case "key":
			valid = a.Name == "key"
		case "text":
			valid = a.Name == "type"
		}
		if !valid {
			return fmt.Errorf("%s is invalid for %s", name, a.Name)
		}
	}
	return nil
}

func parseAction(ctx context.Context, args string) (action, error) {
	var a action
	dec := json.NewDecoder(strings.NewReader(args))
	dec.DisallowUnknownFields()
	if !json.Valid([]byte(args)) || dec.Decode(&a) != nil {
		return action{}, errors.New("invalid computer_use arguments")
	}
	if err := checkFields(args, a); err != nil {
		return action{}, err
	}
	if err := ctx.Err(); err != nil {
		return action{}, err
	}
	if a.Name != "windows" && a.Name != "focus" && a.Name != "controls" {
		// No portal or OS consent prompt for an invalid action. Check the actual
		// coordinates again once the selected display and crop are known.
		if _, _, err := validateFor(a, image.Rectangle{}, image.Point{}); err != nil {
			return action{}, err
		}
	}
	return a, nil
}

func perform(ctx context.Context, d driver, a action) (string, []byte, error) {
	return performConfigured(ctx, d, a, DefaultOptions())
}

func performConfigured(ctx context.Context, d driver, a action, opts Options) (string, []byte, error) {
	if err := opts.validate(); err != nil {
		return "", nil, err
	}
	if err := opts.checkAction(a); err != nil {
		return "", nil, err
	}
	session, _ := ctx.Value(leaseKey{}).(*lease)
	_, untracked := d.(interface{ untrackedPointer() })
	if untracked {
		session = nil
	}
	before, err := d.cursor()
	if err != nil {
		return "", nil, err
	}
	if session != nil && session.pointer != nil && before != *session.pointer {
		return "", nil, errors.New("pointer moved between desktop calls, start a new script")
	}
	if session != nil {
		session.pointer = &before
	}
	if a.Name == "windows" {
		if a.Window != "" || a.Region != nil {
			return "", nil, errors.New("use computer.windows() outside a window or region")
		}
		list, err := d.windows()
		return metadata(list, nil, err)
	}
	if (a.Name == "controls" || a.Name == "focus") && (a.Window == "" || a.Region != nil) {
		return "", nil, errors.New("select a window first")
	}
	t, err := d.resolve(a.Window, a.Name == "focus")
	if err != nil {
		return "", nil, err
	}
	if a.Name == "controls" {
		if configured, ok := d.(interface {
			configuredControls(target, image.Point) (any, error)
		}); ok {
			list, err := configured.configuredControls(t, opts.Resolution)
			return metadata(list, nil, err)
		}
		list, err := d.controls(t)
		return metadata(list, nil, err)
	}
	bounds, err := cropFor(t.bounds, a.Region, opts.Resolution)
	if err != nil {
		return "", nil, err
	}
	from, to, err := validateFor(a, bounds, opts.Resolution)
	if err != nil {
		return "", nil, err
	}
	img, err := d.capture(t, bounds)
	if err != nil {
		return "", nil, err
	}
	changed := false
	if a.Name != "screenshot" && a.Name != "focus" {
		delay := time.Duration(a.Timeout) * time.Millisecond
		if a.Name != "wait" {
			if err := ctx.Err(); err != nil {
				return "", nil, err
			}
			if current, err := d.cursor(); err != nil || current != before {
				return "", nil, errors.New("pointer moved during capture, input cancelled")
			}
			endpoint, err := d.input(ctx, t, a, from, to)
			if err != nil {
				return "", nil, err
			}
			if session != nil && (a.X != nil || a.Ref != "") {
				session.pointer = &endpoint
			}
			delay = time.Duration(opts.SettleTimeoutMS) * time.Millisecond
		}
		img, changed, err = waitForFrame(ctx, d, t, bounds, img, delay)
		if err != nil {
			return "", nil, err
		}
	}
	pos, err := d.cursor()
	if err != nil {
		return "", nil, err
	}
	s := sizeFor(bounds, opts.Resolution)
	if img.Bounds().Size() != s {
		small := image.NewRGBA(image.Rectangle{Max: s})
		draw.ApproxBiLinear.Scale(small, small.Bounds(), img, img.Bounds(), draw.Src, nil)
		img = small
	}
	picture, err := encodeFrame(img, opts.JPEGQuality, opts.Resolution == (image.Point{}))
	if err != nil {
		return "", nil, err
	}
	if untracked {
		pos = image.Pt(-1, -1)
	} else {
		pos = framePoint(bounds, s, pos)
	}
	return metadata(frame{a.Name, s.X, s.Y, pos.X, pos.Y, changed}, picture, ctx.Err())
}

func encodeFrame(img image.Image, quality int, source bool) ([]byte, error) {
	var buf bytes.Buffer
	var err error
	if source {
		err = png.Encode(&buf, img)
	} else {
		err = jpeg.Encode(&buf, img, &jpeg.Options{Quality: quality})
	}
	if err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func metadata(v any, data []byte, err error) (string, []byte, error) {
	if err != nil {
		return "", nil, err
	}
	b, err := json.Marshal(v)
	return string(b), data, err
}

// A change followed by a quiet sample usually means repainting has finished.
// A static view or continuous animation still returns within the deadline.
func waitForFrame(ctx context.Context, d driver, t target, bounds image.Rectangle, prev *image.RGBA, delay time.Duration) (*image.RGBA, bool, error) {
	// A streaming driver can wait for one fresh frame after the settle delay.
	_, once := d.(interface{ singleCapture() })
	deadline := time.Now().Add(delay)
	interval := 80 * time.Millisecond
	if once {
		interval = delay
	}
	changed := false
	for {
		select {
		case <-ctx.Done():
			return nil, false, ctx.Err()
		case <-time.After(min(interval, time.Until(deadline))):
		}
		next, err := d.capture(t, bounds)
		if err != nil {
			return nil, false, err
		}
		same := bytes.Equal(prev.Pix, next.Pix)
		if !same {
			changed = true
		}
		if once || changed && same || !time.Now().Before(deadline) {
			return next, changed, nil
		}
		prev = next
	}
}

// Options is a per-tool snapshot; it contains no shared mutable state.
type Options struct {
	Backend                                string
	Resolution                             image.Point
	JPEGQuality, SettleTimeoutMS           int
	AllowMouse, AllowKeyboard              bool
	ScriptMaxActions, ScriptDefaultActions int // zero for direct calls
}

func DefaultOptions() Options {
	return Options{Backend: "auto", JPEGQuality: 88, SettleTimeoutMS: 450, AllowMouse: true, AllowKeyboard: true}
}
func (o Options) validate() error {
	if o.Backend != "auto" && o.Backend != "xorg" && o.Backend != "wayland" && o.Backend != "native" {
		return errors.New("invalid desktop backend")
	}
	if o.Resolution != (image.Point{}) && (o.Resolution.X < 240 || o.Resolution.Y < 240 || o.Resolution.X > 4096 || o.Resolution.Y > 4096 || int64(o.Resolution.X)*int64(o.Resolution.Y) > 4096*2160) || o.JPEGQuality < 1 || o.JPEGQuality > 100 || o.SettleTimeoutMS < 0 || o.SettleTimeoutMS > 5000 {
		return errors.New("invalid screenshot settings")
	}
	return nil
}
func (o Options) checkAction(a action) error {
	switch a.Name {
	case "move", "click", "double_click", "right_click", "scroll", "drag":
		if !o.AllowMouse {
			return errors.New("mouse input disabled")
		}
	case "type", "key":
		if !o.AllowKeyboard {
			return errors.New("keyboard input disabled")
		}
	case "focus":
		if !o.AllowMouse && !o.AllowKeyboard {
			return errors.New("focus disabled in observation-only mode")
		}
	}
	return nil
}
func checkBackend(backend string) error {
	wayland := strings.EqualFold(os.Getenv("XDG_SESSION_TYPE"), "wayland") || os.Getenv("WAYLAND_DISPLAY") != ""
	switch backend {
	case "auto":
		return nil
	case "xorg":
		if runtime.GOOS == "linux" && !wayland && os.Getenv("DISPLAY") != "" {
			return nil
		}
	case "wayland":
		// A user service without a display can discover Wayland in openNative.
		if runtime.GOOS == "linux" && (wayland || os.Getenv("DISPLAY") == "") {
			return nil
		}
	case "native":
		if runtime.GOOS == "windows" || runtime.GOOS == "darwin" {
			return nil
		}
	}
	return fmt.Errorf("desktop backend %q is unavailable for this session", backend)
}
