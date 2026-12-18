//go:build darwin || freebsd

package session

import (
	"os"
	"syscall"
)

// An in-place edit may restore mtime, but not the inode change stamp.
func searchChangeTime(info os.FileInfo) int64 { return info.Sys().(*syscall.Stat_t).Ctimespec.Nano() }
