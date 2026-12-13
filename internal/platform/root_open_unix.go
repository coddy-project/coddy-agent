//go:build unix

package platform

import (
	"os"
	"syscall"
)

// OpenRootNonblocking opens a rooted path for reading without waiting on a
// FIFO. Callers must still check the opened descriptor before reading it.
func OpenRootNonblocking(root *os.Root, name string) (*os.File, error) {
	return root.OpenFile(name, syscall.O_RDONLY|syscall.O_NONBLOCK, 0)
}
