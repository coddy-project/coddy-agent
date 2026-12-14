package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWorkspaceCommandErrors(t *testing.T) {
	home, cwd := t.TempDir(), t.TempDir()
	file := filepath.Join(t.TempDir(), "invalid.json")
	if err := os.WriteFile(file, []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"set", "--cwd", cwd, "--home", home}, "requires --file"},
		{[]string{"set", "--cwd", cwd, "--home", home, "--file", file}, "parse workspace group"},
		{[]string{"show", "--file", file}, "only valid"},
		{[]string{"unknown"}, "unknown workspace subcommand"},
	} {
		err := runWorkspace(tc.args)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%v: got %v, want %q", tc.args, err, tc.want)
		}
	}
}
