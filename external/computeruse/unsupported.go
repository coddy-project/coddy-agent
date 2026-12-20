//go:build computeruse && !windows && (!linux || android) && (!darwin || ios)

package computeruse

import (
	"context"
	"errors"
)

const NativeAvailable = false

func openNative(context.Context) (driver, func(), error) {
	return nil, nil, errors.New("computer_use is not supported on this platform")
}
