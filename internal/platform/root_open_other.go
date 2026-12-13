//go:build !unix

package platform

import "os"

// OpenRootNonblocking opens a rooted path for reading. Unix FIFO semantics
// do not apply on these platforms.
func OpenRootNonblocking(root *os.Root, name string) (*os.File, error) {
	return root.Open(name)
}
