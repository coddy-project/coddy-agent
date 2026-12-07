package fs

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/tooling"
)

func TestWorkspaceIgnoreDirsPruneListingsAndSearch(t *testing.T) {
	root := t.TempDir()
	for _, rel := range []string{"src/main.go", "vendor/generated.go"} {
		name := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(name), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(name, []byte("needle"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	ignored := map[string]bool{"vendor": true}
	paths, err := nativeGlob(context.Background(), root, "**/*.go", "", nil, ignored)
	if err != nil || len(paths) != 1 || !strings.HasSuffix(filepath.ToSlash(paths[0]), "src/main.go") {
		t.Fatalf("glob paths=%v err=%v", paths, err)
	}
	matches, err := nativeGrepSearch(context.Background(), root, "", "", compileGrepMatcherForTest(t, "needle"), 10, nil, ignored)
	if err != nil || strings.Contains(matches, "vendor") || !strings.Contains(matches, "src") {
		t.Fatalf("grep=%q err=%v", matches, err)
	}
	result, err := PrintTreeTool().Execute(context.Background(), `{}`, &tooling.Env{CWD: root, WorkspaceIgnoreDirs: ignored})
	if err != nil || strings.Contains(result, "vendor") || !strings.Contains(result, "src/") {
		t.Fatalf("tree=%q err=%v", result, err)
	}
}

func compileGrepMatcherForTest(t *testing.T, pattern string) *regexp.Regexp {
	t.Helper()
	matcher, err := compileGrepMatcher(pattern, true)
	if err != nil {
		t.Fatal(err)
	}
	return matcher
}

func TestRGIgnoreDirGlobEscapesLiteralNames(t *testing.T) {
	got := rgIgnoreDirGlob(`weird[x]bang!`)
	want := `!**/weird\[x\]bang\!/`
	if got != want {
		t.Fatalf("rgIgnoreDirGlob = %q, want %q", got, want)
	}
}
