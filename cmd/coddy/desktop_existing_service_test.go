//go:build !windows

package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestSameServiceHomeRecognizesAliases(t *testing.T) {
	home := t.TempDir()
	alias := filepath.Join(t.TempDir(), "agent-home")
	if err := os.Symlink(home, alias); err != nil {
		alias = home
	}
	if !sameServiceHome(alias, home) || sameServiceHome(t.TempDir(), home) {
		t.Fatal("only another spelling of the service home should match")
	}
}
