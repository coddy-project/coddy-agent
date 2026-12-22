//go:build desktop && http && ui && unix

package main

import (
	"path/filepath"
	"testing"
)

func TestDesktopUpdateProbeDoesNotOpenWindow(t *testing.T) {
	runUpdateProbeSubprocess(t, "TEST_DESKTOP_UPDATE_PROBE", "httpserver:\n  enable: false\n", func(home string) error {
		return runDesktopWindow([]string{"--home", home, "--cwd", home, "--window", "browser", "--browser", filepath.Join(home, "browser-must-not-run")})
	})
}
