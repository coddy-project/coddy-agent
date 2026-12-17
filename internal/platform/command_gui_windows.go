//go:build windowsgui

package platform

import (
	"os/exec"

	"golang.org/x/sys/windows"
)

// adaptConsoleWindow keeps console helpers such as git from opening a window
// when the GUI build has no console for them to inherit.
func adaptConsoleWindow(cmd *exec.Cmd) {
	if _, err := windows.GetConsoleCP(); err != nil {
		HideCommandWindow(cmd)
	}
}
