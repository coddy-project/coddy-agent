//go:build computeruse && darwin && !ios

package computeruse

import (
	"errors"
	"fmt"
	"image"
	"math"
	"runtime"
	"structs"
	"sync"
	"unicode/utf16"
	"unsafe"

	"github.com/ebitengine/purego"
)

type cgPoint struct {
	_ structs.HostLayout
	X float64
	Y float64
}

type cgSize struct {
	_      structs.HostLayout
	Width  float64
	Height float64
}

type cgRect struct {
	_      structs.HostLayout
	Origin cgPoint
	Size   cgSize
}

type macDisplay struct {
	id             uint32
	bounds         image.Rectangle
	scaleX, scaleY float64
}

type macSystem interface {
	accessibilityTrusted() (bool, error)
	screenCaptureAllowed() (bool, error)
	displays() ([]macDisplay, error)
	cursor() (cgPoint, error)
	mouse(kind uint32, p cgPoint, button uint32, clickState int64) error
	scroll(steps int32) error
	key(code uint16, down bool, flags uint64) error
	unicode(text string) error
	capture(cgRect) (macImage, error)
}

type coreGraphicsSystem struct {
	cg, appServices, coreFoundation uintptr
	calls                           macCalls
}

type macCalls struct {
	axIsProcessTrustedWithOptions   func(uintptr) bool
	cgPreflightScreenCaptureAccess  func() bool
	cgMainDisplayID                 func() uint32
	cgDisplayBounds                 func(uint32) cgRect
	cgDisplayPixelsWide             func(uint32) uint
	cgDisplayPixelsHigh             func(uint32) uint
	cgEventCreate                   func(uintptr) uintptr
	cgEventGetLocation              func(uintptr) cgPoint
	cgEventCreateMouseEvent         func(uintptr, uint32, cgPoint, uint32) uintptr
	cgEventCreateKeyboardEvent      func(uintptr, uint16, bool) uintptr
	cgEventKeyboardSetUnicodeString func(uintptr, int64, *uint16)
	cgEventPost                     func(uint32, uintptr)
	cgEventCreateScrollWheelEvent2  func(uintptr, uint32, uint32, int32, int32, int32) uintptr
	cgEventSetIntegerValueField     func(uintptr, uint32, int64)
	cgEventSetFlags                 func(uintptr, uint64)
	cgWindowListCreateImage         func(cgRect, uint32, uint32, uint32) uintptr
	cgImageGetWidth                 func(uintptr) uint
	cgImageGetHeight                func(uintptr) uint
	cgImageGetBytesPerRow           func(uintptr) uint
	cgImageGetBitsPerPixel          func(uintptr) uint
	cgImageGetBitmapInfo            func(uintptr) uint32
	cgImageGetDataProvider          func(uintptr) uintptr
	cgDataProviderCopyData          func(uintptr) uintptr
	cfDataGetLength                 func(uintptr) int64
	cfDataGetBytePtr                func(uintptr) *byte
	cfRelease                       func(uintptr)
}

const (
	coreGraphicsPath        = "/System/Library/Frameworks/CoreGraphics.framework/CoreGraphics"
	applicationServicesPath = "/System/Library/Frameworks/ApplicationServices.framework/ApplicationServices"
	coreFoundationPath      = "/System/Library/Frameworks/CoreFoundation.framework/CoreFoundation"

	macHIDEventTap = 0
)

func openMacSystem() (macSystem, func(), error) {
	s := &coreGraphicsSystem{}
	var err error
	if s.cg, err = purego.Dlopen(coreGraphicsPath, purego.RTLD_LAZY|purego.RTLD_GLOBAL); err != nil {
		return nil, nil, fmt.Errorf("loading CoreGraphics: %w", err)
	}
	if s.appServices, err = purego.Dlopen(applicationServicesPath, purego.RTLD_LAZY|purego.RTLD_GLOBAL); err != nil {
		_ = purego.Dlclose(s.cg)
		return nil, nil, fmt.Errorf("loading ApplicationServices: %w", err)
	}
	if s.coreFoundation, err = purego.Dlopen(coreFoundationPath, purego.RTLD_LAZY|purego.RTLD_GLOBAL); err != nil {
		_ = purego.Dlclose(s.appServices)
		_ = purego.Dlclose(s.cg)
		return nil, nil, fmt.Errorf("loading CoreFoundation: %w", err)
	}
	closeSystem := func() {
		_ = purego.Dlclose(s.coreFoundation)
		_ = purego.Dlclose(s.appServices)
		_ = purego.Dlclose(s.cg)
	}
	if err = s.register(); err != nil {
		closeSystem()
		return nil, nil, err
	}
	var once sync.Once
	return s, func() { once.Do(closeSystem) }, nil
}

func registerMacFunc(handle uintptr, name string, out any) (err error) {
	defer func() {
		if recovered := recover(); recovered != nil {
			err = fmt.Errorf("registering %s: %v", name, recovered)
		}
	}()
	symbol, err := purego.Dlsym(handle, name)
	if err != nil {
		return fmt.Errorf("resolving %s: %w", name, err)
	}
	purego.RegisterFunc(out, symbol)
	return nil
}

func (s *coreGraphicsSystem) register() error {
	required := []struct {
		handle uintptr
		name   string
		out    any
	}{
		{s.appServices, "AXIsProcessTrustedWithOptions", &s.calls.axIsProcessTrustedWithOptions},
		{s.cg, "CGPreflightScreenCaptureAccess", &s.calls.cgPreflightScreenCaptureAccess},
		{s.cg, "CGMainDisplayID", &s.calls.cgMainDisplayID},
		{s.cg, "CGDisplayBounds", &s.calls.cgDisplayBounds},
		{s.cg, "CGDisplayPixelsWide", &s.calls.cgDisplayPixelsWide},
		{s.cg, "CGDisplayPixelsHigh", &s.calls.cgDisplayPixelsHigh},
		{s.cg, "CGEventCreate", &s.calls.cgEventCreate},
		{s.cg, "CGEventGetLocation", &s.calls.cgEventGetLocation},
		{s.cg, "CGEventCreateMouseEvent", &s.calls.cgEventCreateMouseEvent},
		{s.cg, "CGEventCreateKeyboardEvent", &s.calls.cgEventCreateKeyboardEvent},
		{s.cg, "CGEventKeyboardSetUnicodeString", &s.calls.cgEventKeyboardSetUnicodeString},
		{s.cg, "CGEventPost", &s.calls.cgEventPost},
		{s.cg, "CGEventCreateScrollWheelEvent2", &s.calls.cgEventCreateScrollWheelEvent2},
		{s.cg, "CGEventSetIntegerValueField", &s.calls.cgEventSetIntegerValueField},
		{s.cg, "CGEventSetFlags", &s.calls.cgEventSetFlags},
		{s.cg, "CGWindowListCreateImage", &s.calls.cgWindowListCreateImage},
		{s.cg, "CGImageGetWidth", &s.calls.cgImageGetWidth},
		{s.cg, "CGImageGetHeight", &s.calls.cgImageGetHeight},
		{s.cg, "CGImageGetBytesPerRow", &s.calls.cgImageGetBytesPerRow},
		{s.cg, "CGImageGetBitsPerPixel", &s.calls.cgImageGetBitsPerPixel},
		{s.cg, "CGImageGetBitmapInfo", &s.calls.cgImageGetBitmapInfo},
		{s.cg, "CGImageGetDataProvider", &s.calls.cgImageGetDataProvider},
		{s.cg, "CGDataProviderCopyData", &s.calls.cgDataProviderCopyData},
		{s.coreFoundation, "CFDataGetLength", &s.calls.cfDataGetLength},
		{s.coreFoundation, "CFDataGetBytePtr", &s.calls.cfDataGetBytePtr},
		{s.coreFoundation, "CFRelease", &s.calls.cfRelease},
	}
	for _, item := range required {
		if err := registerMacFunc(item.handle, item.name, item.out); err != nil {
			return err
		}
	}
	return nil
}

func (s *coreGraphicsSystem) accessibilityTrusted() (bool, error) {
	if s.calls.axIsProcessTrustedWithOptions == nil {
		return false, errors.New("AXIsProcessTrustedWithOptions is unavailable")
	}
	return s.calls.axIsProcessTrustedWithOptions(0), nil
}

func (s *coreGraphicsSystem) screenCaptureAllowed() (bool, error) {
	if s.calls.cgPreflightScreenCaptureAccess == nil {
		return false, errors.New("CGPreflightScreenCaptureAccess is unavailable")
	}
	return s.calls.cgPreflightScreenCaptureAccess(), nil
}

func (s *coreGraphicsSystem) release(ref uintptr) {
	if ref != 0 {
		s.calls.cfRelease(ref)
	}
}

func (s *coreGraphicsSystem) displays() ([]macDisplay, error) {
	// Expose only the primary display. A full multi-monitor capture could copy
	// sensitive pixels from screens the script never selected.
	id := s.calls.cgMainDisplayID()
	if id == 0 {
		return nil, errors.New("macOS reports no primary display")
	}
	rect, err := macLogicalRect(s.calls.cgDisplayBounds(id))
	if err != nil {
		return nil, err
	}
	pixelWidth, pixelHeight := s.calls.cgDisplayPixelsWide(id), s.calls.cgDisplayPixelsHigh(id)
	if pixelWidth == 0 || pixelHeight == 0 {
		return nil, errors.New("macOS display reports zero pixels")
	}
	return []macDisplay{{
		id: id, bounds: rect,
		scaleX: float64(pixelWidth) / float64(rect.Dx()),
		scaleY: float64(pixelHeight) / float64(rect.Dy()),
	}}, nil
}

func macLogicalRect(r cgRect) (image.Rectangle, error) {
	values := []float64{r.Origin.X, r.Origin.Y, r.Size.Width, r.Size.Height}
	for _, value := range values {
		if math.IsNaN(value) || math.IsInf(value, 0) || math.Abs(value-math.Round(value)) > 0.001 {
			return image.Rectangle{}, errors.New("macOS display bounds are not integral logical points")
		}
	}
	x, y := int(math.Round(r.Origin.X)), int(math.Round(r.Origin.Y))
	return image.Rect(x, y, x+int(math.Round(r.Size.Width)), y+int(math.Round(r.Size.Height))), nil
}

func (s *coreGraphicsSystem) cursor() (cgPoint, error) {
	event := s.calls.cgEventCreate(0)
	if event == 0 {
		return cgPoint{}, errors.New("CGEventCreate returned no event")
	}
	defer s.release(event)
	return s.calls.cgEventGetLocation(event), nil
}

func (s *coreGraphicsSystem) mouse(kind uint32, p cgPoint, button uint32, clickState int64) error {
	event := s.calls.cgEventCreateMouseEvent(0, kind, p, button)
	if event == 0 {
		return errors.New("CGEventCreateMouseEvent returned no event")
	}
	defer s.release(event)
	if clickState != 0 {
		s.calls.cgEventSetIntegerValueField(event, macMouseEventClickState, clickState)
	}
	s.calls.cgEventPost(macHIDEventTap, event)
	return nil
}

func (s *coreGraphicsSystem) key(code uint16, down bool, flags uint64) error {
	event := s.calls.cgEventCreateKeyboardEvent(0, code, down)
	if event == 0 {
		return errors.New("CGEventCreateKeyboardEvent returned no event")
	}
	defer s.release(event)
	s.calls.cgEventSetFlags(event, flags)
	s.calls.cgEventPost(macHIDEventTap, event)
	return nil
}

func (s *coreGraphicsSystem) unicode(text string) error {
	encoded := utf16.Encode([]rune(text))
	if len(encoded) == 0 || len(encoded) > 20 {
		return errors.New("invalid Unicode keyboard event length")
	}
	for _, down := range []bool{true, false} {
		event := s.calls.cgEventCreateKeyboardEvent(0, 0, down)
		if event == 0 {
			return errors.New("CGEventCreateKeyboardEvent returned no Unicode event")
		}
		s.calls.cgEventKeyboardSetUnicodeString(event, int64(len(encoded)), &encoded[0])
		s.calls.cgEventPost(macHIDEventTap, event)
		s.release(event)
	}
	runtime.KeepAlive(encoded)
	return nil
}

func (s *coreGraphicsSystem) scroll(steps int32) error {
	const lineUnit = 1
	event := s.calls.cgEventCreateScrollWheelEvent2(0, lineUnit, 1, steps, 0, 0)
	if event == 0 {
		return errors.New("CGEventCreateScrollWheelEvent2 returned no event")
	}
	defer s.release(event)
	s.calls.cgEventPost(macHIDEventTap, event)
	return nil
}

func (s *coreGraphicsSystem) capture(rect cgRect) (result macImage, err error) {
	const onScreenOnly = 1
	imageRef := s.calls.cgWindowListCreateImage(rect, onScreenOnly, 0, 0)
	if imageRef == 0 {
		return macImage{}, errors.New("CGWindowListCreateImage returned no image")
	}
	defer s.release(imageRef)
	width, height := s.calls.cgImageGetWidth(imageRef), s.calls.cgImageGetHeight(imageRef)
	if width == 0 || height == 0 || width > (32<<20)/height {
		return macImage{}, errors.New("invalid macOS screenshot dimensions")
	}
	provider := s.calls.cgImageGetDataProvider(imageRef)
	if provider == 0 {
		return macImage{}, errors.New("macOS screenshot has no data provider")
	}
	dataRef := s.calls.cgDataProviderCopyData(provider)
	if dataRef == 0 {
		return macImage{}, errors.New("cannot copy macOS screenshot data")
	}
	defer s.release(dataRef)
	length := s.calls.cfDataGetLength(dataRef)
	if length <= 0 || length > 128<<20 {
		return macImage{}, errors.New("invalid macOS screenshot data length")
	}
	ptr := s.calls.cfDataGetBytePtr(dataRef)
	if ptr == nil {
		return macImage{}, errors.New("macOS screenshot data is empty")
	}
	data := append([]byte(nil), unsafe.Slice(ptr, int(length))...) //nolint:gosec // G103: CFData owns exactly length bytes; copy before the deferred CFRelease.
	return macImage{
		width: int(width), height: int(height),
		bytesPerRow:  int(s.calls.cgImageGetBytesPerRow(imageRef)),
		bitsPerPixel: int(s.calls.cgImageGetBitsPerPixel(imageRef)),
		bitmapInfo:   s.calls.cgImageGetBitmapInfo(imageRef),
		data:         data,
	}, nil
}
