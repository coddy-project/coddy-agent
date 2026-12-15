//go:build !linux && !darwin && !freebsd

package session

import "os"

// Use file identity, size and mtime where FileInfo has no Unix change stamp.
func searchChangeTime(os.FileInfo) int64 { return 0 }
