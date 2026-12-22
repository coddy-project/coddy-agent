//go:build !darwin && !freebsd && !linux && !windows

package update

import "os"

// Windows uses its own installer and never creates an archive backup.
func ownsBackup(os.FileInfo) bool { return false }

func canReplaceExecutable(string, os.FileInfo) bool { return false }
