//go:build http

package httpserver

import "errors"

var errWorkspaceRenameUnsupported = errors.New("atomic no-replace rename unsupported")
