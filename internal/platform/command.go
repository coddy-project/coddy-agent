package platform

import (
	"os/exec"
	"runtime"
)

// AdaptCommand fits cmd to the way this host starts programs. Every place that
// builds an exec.Cmd calls it once Path, Args, Dir and Env are final and
// before Start. The Windows GUI build suppresses console windows for helpers
// that would otherwise open one when the parent has no console.
//
// On Android it does what termux-exec does for Termux's own programs:
//   - a program or a script interpreter named by its Linux path, /bin/... or
//     /usr/bin/..., is taken from the Termux prefix, so a script starting
//     with #!/usr/bin/env runs;
//   - when this process was started through the system linker, a program in
//     the app data directory is started that way too, and a script there
//     through its interpreter, because Android refuses to execute either
//     directly for this app. The child finds its own path in
//     TERMUX_EXEC__PROC_SELF_EXE.
func AdaptCommand(cmd *exec.Cmd) {
	if cmd == nil {
		return
	}
	if runtime.GOOS == "android" {
		currentAndroidHost().adapt(cmd)
	}
	adaptConsoleWindow(cmd)
}
