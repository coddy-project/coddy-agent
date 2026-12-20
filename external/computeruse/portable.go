//go:build computeruse && ((linux && !android) || (darwin && !ios))

package computeruse

import (
	"errors"
	"image"
)

// A desktop-only backend must never interpret a window-scoped action as global input.
type portableDriver struct{ bounds image.Rectangle }

var errWindowScope = errors.New("window selection requires the Windows driver")

func (portableDriver) windows() (any, error)        { return nil, errWindowScope }
func (portableDriver) controls(target) (any, error) { return nil, errWindowScope }
func (d portableDriver) resolve(selector string, focus bool) (target, error) {
	if selector != "" || focus {
		return target{}, errWindowScope
	}
	if d.bounds.Empty() {
		return target{}, errors.New("empty desktop")
	}
	return target(d), nil
}
