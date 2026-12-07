//go:build http && !linux && !darwin

package httpserver

import "os"

func workspaceRenameExclusive(_ *os.Root, _, _ string) error { return errWorkspaceRenameUnsupported }
