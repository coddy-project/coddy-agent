package session

import (
	"fmt"
	"os"

	"golang.org/x/sys/windows"
)

func searchFileIdentity(file *os.File, _ os.FileInfo) string {
	var info windows.ByHandleFileInformation
	if windows.GetFileInformationByHandle(windows.Handle(file.Fd()), &info) != nil {
		return ""
	}
	return fmt.Sprintf("%x:%x:%x", info.VolumeSerialNumber, info.FileIndexHigh, info.FileIndexLow)
}
