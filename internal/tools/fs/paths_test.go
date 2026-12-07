package fs

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func setTestHome(t *testing.T, home string) {
	t.Helper()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
}

func TestResolvePathExpandsCurrentUserHome(t *testing.T) {
	home := t.TempDir()
	cwd := t.TempDir()
	setTestHome(t, home)

	tests := []struct {
		name string
		in   string
		want string
	}{
		{"home itself", "~", filepath.Clean(home)},
		{"file under home", "~/notes.md", filepath.Join(home, "notes.md")},
		{"nested file under home", "~/docs/notes.md", filepath.Join(home, "docs", "notes.md")},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := ResolvePath(tc.in, cwd); got != tc.want {
				t.Fatalf("ResolvePath(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

func TestResolvePathExpandsBackslashHomeForm(t *testing.T) {
	home := t.TempDir()
	cwd := t.TempDir()
	setTestHome(t, home)

	want := filepath.Join(home, `\notes.md`)
	if runtime.GOOS == "windows" {
		want = filepath.Join(home, "notes.md")
	}
	if got := ResolvePath(`~\notes.md`, cwd); got != want {
		t.Fatalf("ResolvePath with a backslash home path = %q, want %q", got, want)
	}
}

func TestResolvePathWithoutHomeKeepsTildeLiteral(t *testing.T) {
	if runtime.GOOS == "android" || runtime.GOOS == "ios" {
		t.Skip("os.UserHomeDir has a platform fallback without HOME")
	}
	cwd := t.TempDir()
	t.Setenv("HOME", "")
	t.Setenv("USERPROFILE", "")
	if _, err := os.UserHomeDir(); err == nil {
		t.Skip("os.UserHomeDir still resolves a home on this platform")
	}

	want := filepath.Join(cwd, "~", "notes.md")
	if got := ResolvePath("~/notes.md", cwd); got != want {
		t.Fatalf("ResolvePath without a home = %q, want %q", got, want)
	}
}

func TestResolvePathLeavesUserHomeAndInteriorTildeLiteral(t *testing.T) {
	home := t.TempDir()
	cwd := t.TempDir()
	setTestHome(t, home)

	tests := []struct {
		in   string
		want string
	}{
		{"~other/notes.md", filepath.Join(cwd, "~other", "notes.md")},
		{"notes~/x", filepath.Join(cwd, "notes~", "x")},
	}
	for _, tc := range tests {
		if got := ResolvePath(tc.in, cwd); got != tc.want {
			t.Fatalf("ResolvePath(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}
