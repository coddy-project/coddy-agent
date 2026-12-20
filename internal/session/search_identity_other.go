//go:build !unix && !windows

package session

import "os"

// No persistent identity: use only the in-process cache on this platform.
func searchFileIdentity(*os.File, os.FileInfo) string { return "" }
