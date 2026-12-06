//go:build http && darwin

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
	err = unix.RenameatxNp(int(f.Fd()), old, int(f.Fd()), new, unix.RENAME_EXCL)
	if errors.Is(err, unix.ENOTSUP) || errors.Is(err, unix.ENOSYS) {
		return errWorkspaceRenameUnsupported
	}
	return err
}
