//go:build unix

package extensionviews

import (
	"os"
	"syscall"
)

const workspaceReadFlags = os.O_RDONLY | syscall.O_NONBLOCK | syscall.O_NOFOLLOW
