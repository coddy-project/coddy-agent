//go:build http && linux

package httpserver

import (
	"errors"
	"golang.org/x/sys/unix"
	"os"
)

func workspaceRenameExclusive(parent *os.Root, old, new string) error {
	f, err := parent.Open(".")
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	err = unix.Renameat2(int(f.Fd()), old, int(f.Fd()), new, unix.RENAME_NOREPLACE)
	if errors.Is(err, unix.ENOSYS) || errors.Is(err, unix.EINVAL) || errors.Is(err, unix.EOPNOTSUPP) {
		return errWorkspaceRenameUnsupported
	}
	return err
}
