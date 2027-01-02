//go:build http && swarm

package agent

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func remoteEvalTestWorkspace(t *testing.T) remoteEvalWorkspace {
	t.Helper()
	cwd := t.TempDir()
	root, err := os.OpenRoot(cwd)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = root.Close() })
	return remoteEvalWorkspace{root: root, cwd: cwd}
}

func remoteEvalTestFile(t *testing.T, w remoteEvalWorkspace, name, data string) {
	t.Helper()
	p := filepath.Join(w.cwd, name)
	if err := os.MkdirAll(filepath.Dir(p), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
}

func TestSwarmRemoteEvalProtectedAlias(t *testing.T) {
	w := remoteEvalTestWorkspace(t)
	remoteEvalTestFile(t, w, "private.yaml", "secret")
	w.denied = []string{filepath.Join(w.cwd, "private.yaml")}
	if err := os.Link(w.denied[0], filepath.Join(w.cwd, "visible.yaml")); err != nil {
		t.Skip(err)
	}
	got, err := w.call(t.Context(), "glob", remoteEvalArgs{Path: ".", Pattern: "*.yaml"})
	if err != nil || strings.Contains(got, "visible.yaml") {
		t.Fatalf("protected alias visible in glob: %q, %v", got, err)
	}
}

func TestSwarmRemoteEvalNativeAliases(t *testing.T) {
	for _, tc := range []struct {
		name, alias string
		dir         bool
	}{
		{"LongPrivateConfig.yaml", "longprivateconfig.yaml", false},
		{"r\u00e9sum\u00e9.yaml", "re\u0301sume\u0301.yaml", false},
		{"LongPrivateConfig.yaml", "LONGPR~1.YAM", false},
		{"LongPrivateState", "longprivatestate", true},
		{"LongPrivateState", "LONGPR~1", true},
	} {
		t.Run(tc.alias, func(t *testing.T) {
			w := remoteEvalTestWorkspace(t)
			file, alias := tc.name, tc.alias
			if tc.dir {
				file = filepath.Join(file, "private.txt")
				alias = filepath.Join(alias, "private.txt")
			}
			remoteEvalTestFile(t, w, file, "secret")
			w.denied = []string{filepath.Join(w.cwd, tc.name)}
			actual, err := w.root.Stat(file)
			if err != nil {
				t.Fatal(err)
			}
			alternative, err := w.root.Stat(alias)
			if err != nil || !os.SameFile(actual, alternative) {
				t.Skip("filesystem does not expose this alias")
			}
			if got, err := w.call(t.Context(), "read", remoteEvalArgs{Path: alias}); err == nil {
				t.Fatalf("protected alias readable: %q", got)
			}
		})
	}
}

func TestSwarmRemoteEvalTruncation(t *testing.T) {
	w := remoteEvalTestWorkspace(t)
	remoteEvalTestFile(t, w, "lines.txt", "one\ntwo\n")
	remoteEvalTestFile(t, w, "long.txt", strings.Repeat("a", 70<<10)+" needle\n")
	remoteEvalTestFile(t, w, "nested/hidden.txt", "hidden")
	remoteEvalTestFile(t, w, "huge.txt", strings.Repeat("x\n", (1<<19)+1))
	for _, tc := range []struct {
		name string
		args remoteEvalArgs
	}{
		{"read", remoteEvalArgs{Path: "lines.txt", Limit: 1}},
		{"read", remoteEvalArgs{Path: "long.txt"}},
		{"read", remoteEvalArgs{Path: "huge.txt", Offset: 1 << 19}},
		{"grep", remoteEvalArgs{Path: ".", Pattern: "one|two", Glob: "lines.txt", MaxResults: 1}},
		{"grep", remoteEvalArgs{Path: ".", Pattern: "needle", Glob: "long.txt"}},
		{"print_tree", remoteEvalArgs{Path: ".", Depth: 1}},
	} {
		t.Run(fmt.Sprintf("%s/%s/%s", tc.name, tc.args.Path, tc.args.Pattern), func(t *testing.T) {
			got, err := w.call(t.Context(), tc.name, tc.args)
			if err != nil || !strings.Contains(got, "[truncated]") {
				t.Fatalf("expected marked partial result, got %q, %v", got, err)
			}
		})
	}
	t.Run("long-line-scanning", func(t *testing.T) {
		line := strings.Repeat("x", 1<<20)
		err := remoteEvalLines(context.Background(), strings.NewReader(line), func(_ int, got string) bool {
			if got != line {
				t.Errorf("got %d bytes; want %d", len(got), len(line))
			}
			return true
		})
		if err != nil {
			t.Fatal(err)
		}
	})
}

func TestSwarmRemoteEvalProtectedDirectoryIdentity(t *testing.T) {
	w := remoteEvalTestWorkspace(t)
	remoteEvalTestFile(t, w, "alias/private.txt", "secret")
	remoteEvalTestFile(t, w, "public.txt", "public")
	protected, err := w.root.Stat("alias")
	if err != nil {
		t.Fatal(err)
	}
	// Model an alternate directory spelling without relying on the host filesystem.
	w.protected = []os.FileInfo{protected}
	if got, err := w.call(t.Context(), "read", remoteEvalArgs{Path: filepath.Join("alias", "private.txt")}); err == nil {
		t.Fatalf("read through protected directory: %q", got)
	}
	for _, name := range []string{"glob", "grep", "print_tree"} {
		args := remoteEvalArgs{Path: ".", Pattern: "*.txt"}
		if name == "grep" {
			args.Pattern = "secret|public"
		}
		got, err := w.call(t.Context(), name, args)
		if err != nil || strings.Contains(got, "alias") || !strings.Contains(got, "public.txt") {
			t.Errorf("%s: %q, %v", name, got, err)
		}
	}
}

func TestSwarmRemoteEvalUntruncatedAtExactLimit(t *testing.T) {
	w := remoteEvalTestWorkspace(t)
	remoteEvalTestFile(t, w, "single.txt", "one\n")
	for _, name := range []string{"read", "grep"} {
		args := remoteEvalArgs{Path: "single.txt", Limit: 1}
		if name == "grep" {
			args = remoteEvalArgs{Path: ".", Pattern: "one", MaxResults: 1}
		}
		got, err := w.call(t.Context(), name, args)
		if err != nil || strings.Contains(got, "[truncated]") || !strings.Contains(got, "one") {
			t.Errorf("%s: %q, %v", name, got, err)
		}
	}
}
