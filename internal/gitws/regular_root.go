package gitws

import (
	"fmt"
	"os"
)

// OpenRegularIn opens a regular file under root, rejecting a final symlink,
// a file replaced during lookup, and a FIFO without waiting for a writer.
func OpenRegularIn(root *os.Root, name string) (*os.File, error) {
	info, err := root.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%q is not a regular file", name)
	}
	return openRegularIn(root, lookedFile{name: name, info: info})
}
