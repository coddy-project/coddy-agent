//go:build !unix

package fs

import "os"

func openNonblock(path string) (*os.File, error) { return os.Open(path) }
