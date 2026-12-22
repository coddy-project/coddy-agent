package update

import (
	"os"

	"golang.org/x/sys/windows"
)

// Windows uses its own installer and never creates an archive backup.
func ownsBackup(os.FileInfo) bool { return false }

func canReplaceExecutable(path string, _ os.FileInfo) bool {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return false
	}
	// FILE_ADD_FILE is FILE_WRITE_DATA on a directory handle.
	h, err := windows.CreateFile(p, windows.FILE_WRITE_DATA,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil, windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		return false
	}
	_ = windows.CloseHandle(h)
	return true
}
