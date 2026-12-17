//go:build unix

package session

import (
	"fmt"
	"os"
	"syscall"
)

// Size and mtime alone can survive an atomic replacement.
func searchFileIdentity(_ *os.File, info os.FileInfo) string {
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return ""
	}
	return fmt.Sprintf("%x:%x", st.Dev, st.Ino)
}
