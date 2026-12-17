//go:build !windows || !windowsgui

package platform

import "os/exec"

func adaptConsoleWindow(*exec.Cmd) {}
