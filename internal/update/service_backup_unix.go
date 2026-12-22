//go:build darwin || freebsd || linux

package update

import (
	"os"
	"syscall"
)

func ownsBackup(info os.FileInfo) bool {
	stat, ok := info.Sys().(*syscall.Stat_t)
	return ok && int64(stat.Uid) == int64(os.Geteuid())
}

// Require both write and search access; reading the directory is not enough
// to create a staged file and atomically replace an executable inside it.
func canReplaceExecutable(path string, info os.FileInfo) bool {
	return info.Mode().Perm()&0o222 != 0 && syscall.Access(path, 3) == nil
}
