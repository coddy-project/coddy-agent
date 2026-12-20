//go:build !windows

package computeruse

import (
	"errors"
	"image"
)

type target struct {
	bounds image.Rectangle
}

const NativeAvailable = false

func openNative() (driver, func(), error) {
	return nil, nil, errors.New("set CODDY_COMPUTER_USE_PYTHON to use the portable driver")
}
