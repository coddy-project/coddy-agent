//go:build http && swarm && windows

package agent

import (
	"os"

	"golang.org/x/sys/windows"
)

const remoteEvalOpenFlags = os.O_RDONLY

func remoteEvalSingleLink(file *os.File, _ os.FileInfo) bool {
	var info windows.ByHandleFileInformation
	return windows.GetFileInformationByHandle(windows.Handle(file.Fd()), &info) == nil && info.NumberOfLinks == 1
}
