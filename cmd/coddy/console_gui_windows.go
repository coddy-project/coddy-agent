//go:build windowsgui

package main

import (
	"os"
	"strings"

	"github.com/EvilFreelancer/coddy-agent/internal/serve"
	"golang.org/x/sys/windows"
)

// The GUI build starts without a console. Reuse an existing one for shell
// output, leaving redirected handles and the dispatcher's log alone. Only an
// interactive console launch from Explorer needs to allocate a new window.
func init() {
	if serve.Role() != "" {
		return
	}
	var startup windows.StartupInfo
	if windows.GetStartupInfo(&startup) != nil || startup.Flags&windows.STARTF_USESTDHANDLES != 0 {
		return
	}
	kernel := windows.NewLazySystemDLL("kernel32.dll")
	const parent = 0xffffffff // ATTACH_PARENT_PROCESS
	if attached, _, _ := kernel.NewProc("AttachConsole").Call(parent); attached == 0 {
		if len(os.Args) > 1 && os.Args[1] != "cli" && !strings.HasPrefix(os.Args[1], "-") {
			return
		}
		if allocated, _, _ := kernel.NewProc("AllocConsole").Call(); allocated == 0 {
			return
		}
	}
	// Go cached the standard handles before AttachConsole populated them.
	for _, stream := range []struct {
		id   uint32
		file **os.File
		name string
	}{
		{windows.STD_INPUT_HANDLE, &os.Stdin, "/dev/stdin"},
		{windows.STD_OUTPUT_HANDLE, &os.Stdout, "/dev/stdout"},
		{windows.STD_ERROR_HANDLE, &os.Stderr, "/dev/stderr"},
	} {
		if h, err := windows.GetStdHandle(stream.id); err == nil && h != 0 && uintptr(h) != (*stream.file).Fd() {
			*stream.file = os.NewFile(uintptr(h), stream.name)
		}
	}
}
