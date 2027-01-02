//go:build http && swarm && unix

package agent

import (
	"golang.org/x/sys/unix"
	"os"
	"syscall"
)

const remoteEvalOpenFlags = unix.O_RDONLY | unix.O_NONBLOCK | unix.O_NOFOLLOW

func remoteEvalSingleLink(_ *os.File, info os.FileInfo) bool {
	stat, ok := info.Sys().(*syscall.Stat_t)
	return ok && stat.Nlink == 1
}
