package canvas

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

func TestLinkMarkdownRelativeAndEscapedNames(t *testing.T) {
	files := []string{"notes/source.md", "root.md", "elsewhere/only.md", "notes/hash#name.md", "notes/pipe|name.md"}
	for _, tc := range []struct{ target, want string }{
		{"root.md", ""}, {"only.md", ""}, {"hash%23name.md#section", "notes/hash#name.md"}, {"pipe%7Cname.md", "notes/pipe|name.md"},
	} {
		if got := resolveNoteLink(files, "notes/source.md", tc.target, false); got != tc.want {
			t.Errorf("%q got %q want %q", tc.target, got, tc.want)
		}
	}
}

func TestLinkParserDelimitersAndLongLabels(t *testing.T) {
	text := "`` [[hidden]] ` still code [[hidden2]] `` [[visible]]\n````\n```\n[[hidden3]]\n````\n" + strings.Repeat("a", 32760) + "[" + strings.Repeat("label", 20000) + "](target.md)"
	links := noteLinks(text)
	if len(links) != 2 || links[0].target != "visible" || links[1].target != "target.md" {
		t.Fatalf("links %+v", links)
	}
}

func TestLinkSkippedUTF8(t *testing.T) {
	ref := boardOn(t)
	if err := os.WriteFile(filepath.Join(ref.Workspace, "source.md"), []byte("[["+strings.Repeat("a", 239)+"я]]"), 0644); err != nil {
		t.Fatal(err)
	}
	board := `{"nodes":[{"id":"src","type":"file","file":"source.md","x":0,"y":0,"width":400,"height":300}],"edges":[]}`
	if err := os.WriteFile(filepath.Join(ref.Workspace, filepath.FromSlash(ref.File)), []byte(board), 0644); err != nil {
		t.Fatal(err)
	}
	result, err := PullLinks(ref, "src", "out")
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Skipped) != 1 || !utf8.ValidString(result.Skipped[0]) {
		t.Fatalf("skipped %q", result.Skipped)
	}
}

func TestLinkCommitRejectsStaleBoardAndSource(t *testing.T) {
	for _, currentStamp := range []bool{false, true} {
		t.Run(fmt.Sprint(currentStamp), func(t *testing.T) {
			ref := boardOn(t)
			for name, text := range map[string]string{"source.md": "[[other]]", "other.md": "", "new.md": ""} {
				if err := os.WriteFile(filepath.Join(ref.Workspace, name), []byte(text), 0644); err != nil {
					t.Fatal(err)
				}
			}
			board := `{"nodes":[{"id":"src","type":"file","file":"source.md","x":0,"y":0,"width":400,"height":300}],"edges":[]}`
			name := filepath.Join(ref.Workspace, filepath.FromSlash(ref.File))
			if err := os.WriteFile(name, []byte(board), 0644); err != nil {
				t.Fatal(err)
			}
			before, err := Load(ref)
			if err != nil {
				t.Fatal(err)
			}
			plan, err := prepareLinkPull(ref.Workspace, "source.md", "out")
			if err != nil {
				t.Fatal(err)
			}
			changed := strings.Replace(board, "source.md", "new.md", 1)
			if err := os.WriteFile(name, []byte(changed), 0644); err != nil {
				t.Fatal(err)
			}
			stamp := before.stamp
			if currentStamp {
				after, err := Load(ref)
				if err != nil {
					t.Fatal(err)
				}
				stamp = after.stamp
			}
			_, err = commitLinkPull(ref, "src", "out", "source.md", stamp, plan)
			if !errors.Is(err, ErrEditConflict) {
				t.Fatalf("expected conflict, got %v", err)
			}
			got, err := os.ReadFile(name)
			if err != nil || string(got) != changed {
				t.Fatalf("board changed, err=%v", err)
			}
		})
	}
}

func TestLinkResolve(t *testing.T) {
	files := []string{"notes/source.md", "notes/local.md", "other/shared.md", "notes/shared.md", "root.md"}
	cases := []struct {
		target string
		wiki   bool
		want   string
	}{
		{"local.md", false, "notes/local.md"}, {"root", true, "root.md"}, {"shared", true, "notes/shared.md"},
		{"../root.md#part", false, "root.md"}, {"%2e%2e/%2e%2e/root.md", false, ""}, {"https://example.com/root.md", false, ""},
	}
	for _, c := range cases {
		if got := resolveNoteLink(files, "notes/source.md", c.target, c.wiki); got != c.want {
			t.Errorf("%q: got %q want %q", c.target, got, c.want)
		}
	}
	if got := resolveNoteLink(files, "elsewhere/source.md", "shared", true); got != "" {
		t.Fatalf("ambiguous: %q", got)
	}
}

func TestPullLinksBacklinksAndLimit(t *testing.T) {
	ref := boardOn(t)
	write := func(name, text string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(ref.Workspace, name), []byte(text), 0644); err != nil {
			t.Fatal(err)
		}
	}
	write("source.md", "")
	for i := 0; i < 32; i++ {
		write(fmt.Sprintf("note%02d.md", i), "[[source]]")
	}
	board := `{"nodes":[{"id":"src","type":"file","file":"source.md","x":0,"y":0,"width":400,"height":300}],"edges":[]}`
	if err := os.WriteFile(filepath.Join(ref.Workspace, filepath.FromSlash(ref.File)), []byte(board), 0644); err != nil {
		t.Fatal(err)
	}
	result, err := PullLinks(ref, "src", "in")
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Added) != 30 || len(result.Skipped) != 2 {
		t.Fatalf("result: %+v", result)
	}
	d := readDoc(t, filepath.Join(ref.Workspace, filepath.FromSlash(ref.File)))
	if len(d.edges) != 30 {
		t.Fatalf("edges: %d", len(d.edges))
	}
	for _, e := range d.edges {
		if e.str("toNode") != "src" {
			t.Fatalf("edge points the wrong way: %v", e)
		}
	}
}

func TestLinkScanIgnoresUnsafeAndIgnoredPaths(t *testing.T) {
	ws := t.TempDir()
	put := func(p, s string) {
		t.Helper()
		name := filepath.Join(ws, filepath.FromSlash(p))
		if err := os.MkdirAll(filepath.Dir(name), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(name, []byte(s), 0644); err != nil {
			t.Fatal(err)
		}
	}
	put(".gitignore", "ignored/\n*.secret.md\n")
	put("ok.md", "hello")
	put("ignored/a.md", "secret")
	put("x.secret.md", "secret")
	put(".hidden/a.md", "secret")
	put("nested/.gitignore", "blocked.md\n")
	put("nested/blocked.md", "secret")
	put("nested/good.md", "ok")
	if err := os.Symlink(filepath.Join(ws, "ok.md"), filepath.Join(ws, "link.md")); err != nil {
		t.Log(err)
	}
	scan, err := scanNotes(ws)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(scan.files, ",") != "nested/good.md,ok.md" {
		t.Fatalf("files: %v", scan.files)
	}
}

func TestPullLinksAddsOnceAndUndo(t *testing.T) {
	ref := boardOn(t)
	put := func(name, text string) {
		t.Helper()
		p := filepath.Join(ref.Workspace, name)
		if err := os.WriteFile(p, []byte(text), 0644); err != nil {
			t.Fatal(err)
		}
	}
	put("source.md", "[[other|alias]] [page](index.html) [[root#heading]]")
	put("other.md", "[[source]]")
	put("root.md", "")
	put("index.html", "")
	board := `{"nodes":[{"id":"src","type":"file","file":"source.md","x":0,"y":0,"width":400,"height":300}],"edges":[]}`
	if err := os.WriteFile(filepath.Join(ref.Workspace, filepath.FromSlash(ref.File)), []byte(board), 0644); err != nil {
		t.Fatal(err)
	}
	result, err := PullLinks(ref, "src", "out")
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Added) != 2 || len(result.Skipped) != 1 || result.Undo == "" {
		t.Fatalf("result: %+v", result)
	}
	d := readDoc(t, filepath.Join(ref.Workspace, filepath.FromSlash(ref.File)))
	if len(d.nodes) != 3 || len(d.edges) != 2 {
		t.Fatalf("nodes %d edges %d", len(d.nodes), len(d.edges))
	}
	if _, err = Restore(ref, result.Undo); err != nil {
		t.Fatal(err)
	}
	d = readDoc(t, filepath.Join(ref.Workspace, filepath.FromSlash(ref.File)))
	if len(d.nodes) != 1 || len(d.edges) != 0 {
		t.Fatalf("undo: nodes %d edges %d", len(d.nodes), len(d.edges))
	}
	if _, err = PullLinks(ref, "src", "out"); err != nil {
		t.Fatal(err)
	}
	_, err = PullLinks(ref, "src", "out")
	if err != nil {
		t.Fatal(err)
	}
	d = readDoc(t, filepath.Join(ref.Workspace, filepath.FromSlash(ref.File)))
	if len(d.edges) != 2 {
		t.Fatalf("duplicate edges: %d", len(d.edges))
	}
}

func TestLinkScanBudget(t *testing.T) {
	ws := t.TempDir()
	f, err := os.Create(filepath.Join(ws, "large.md"))
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Truncate(linkByteLimit + 1); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	scan, err := scanNotes(ws)
	if err != nil || !scan.limited {
		t.Fatalf("scan=%+v err=%v", scan, err)
	}
}

func TestNoteLinksSkipsCode(t *testing.T) {
	links := noteLinks("[[a]] `[[bad]]`\n```\n[[bad2]]\n```\n[ok](folder/a%20b.md)")
	if len(links) != 2 || links[0].target != "a" || links[1].target != "folder/a%20b.md" {
		t.Fatalf("links: %+v", links)
	}
}

func TestNoteLinksBoundedDelimiterInput(t *testing.T) {
	for _, text := range []string{strings.Repeat("\n", 1<<20), strings.Repeat("`", 1<<20)} {
		if _, limited := noteLinksUntil(text, time.Now().Add(-time.Second)); !limited {
			t.Fatal("expired deadline not reported")
		}
		if links, limited := noteLinksUntil(text, time.Now().Add(5*time.Second)); limited || len(links) != 0 {
			t.Fatalf("links=%d limited=%v", len(links), limited)
		}
	}
}

func TestLinkUnsafePathsDoNotFallback(t *testing.T) {
	files := []string{"notes/source.md", "safe/secret.md"}
	for _, target := range []string{"../secret", ".hidden/secret", "ignored/secret", "link/secret", "%2e%2e/%2e%2e/secret.md", "%5csecret.md"} {
		for _, wiki := range []bool{false, true} {
			if got := resolveNoteLink(files, "notes/source.md", target, wiki); got != "" {
				t.Errorf("%q wiki=%v resolved to %q", target, wiki, got)
			}
		}
	}
}

func TestLinkScanGitExcludeAndPrecedence(t *testing.T) {
	ws := t.TempDir()
	put := func(name, text string) {
		t.Helper()
		p := filepath.Join(ws, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(text), 0644); err != nil {
			t.Fatal(err)
		}
	}
	put(".git/info/exclude", "excluded.md\n*.tmp.md\n")
	put(".gitignore", "*.tmp.md\nnested/*.md\n")
	put("nested/.gitignore", "!keep.md\n")
	put("nested/keep.md", "")
	put("excluded.md", "")
	scan, err := scanNotes(ws)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(scan.files, ",") != "nested/keep.md" {
		t.Fatalf("files %v", scan.files)
	}
}

func TestPullLinksSkippedTargetBounded(t *testing.T) {
	ref := boardOn(t)
	if err := os.WriteFile(filepath.Join(ref.Workspace, "source.md"), []byte("[["+strings.Repeat("x", 100000)+"]]"), 0644); err != nil {
		t.Fatal(err)
	}
	board := `{"nodes":[{"id":"src","type":"file","file":"source.md","x":0,"y":0,"width":400,"height":300}],"edges":[]}`
	if err := os.WriteFile(filepath.Join(ref.Workspace, filepath.FromSlash(ref.File)), []byte(board), 0644); err != nil {
		t.Fatal(err)
	}
	result, err := PullLinks(ref, "src", "out")
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range result.Skipped {
		if len(s) > 500 {
			t.Fatalf("unbounded skipped target: %d bytes", len(s))
		}
	}
}

func TestLinkScanLinkedWorktreeExclude(t *testing.T) {
	base := t.TempDir()
	main, work := filepath.Join(base, "main"), filepath.Join(base, "work")
	put := func(name, text string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(name), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(name, []byte(text), 0644); err != nil {
			t.Fatal(err)
		}
	}
	storage := filepath.Join(main, ".git", "worktrees", "test")
	put(filepath.Join(work, ".git"), "gitdir: "+storage+"\n")
	put(filepath.Join(storage, "gitdir"), filepath.Join(work, ".git")+"\n")
	put(filepath.Join(storage, "commondir"), "../..\n")
	put(filepath.Join(main, ".git", "config"), "[core]\n bare = false\n")
	put(filepath.Join(main, ".git", "info", "exclude"), "excluded.md\n")
	put(filepath.Join(work, "excluded.md"), "")
	put(filepath.Join(work, "ok.md"), "")
	scan, err := scanNotes(work)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(scan.files, ",") != "ok.md" {
		t.Fatalf("files %v", scan.files)
	}
}

func TestLinkScanRejectsUnverifiedGitPointer(t *testing.T) {
	ws := t.TempDir()
	if err := os.WriteFile(filepath.Join(ws, ".git"), []byte("gitdir: /untrusted/path\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := scanNotes(ws); err == nil {
		t.Fatal("unverified pointer accepted")
	}
}

func TestLinkScanIgnoredAncestorCannotBeReincluded(t *testing.T) {
	ws := t.TempDir()
	put := func(name, text string) {
		t.Helper()
		p := filepath.Join(ws, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(text), 0644); err != nil {
			t.Fatal(err)
		}
	}
	put(".gitignore", "blocked/\n!blocked/inside.md\n")
	put("blocked/.gitignore", "!inside.md\n")
	put("blocked/inside.md", "")
	put("ok.md", "")
	scan, err := scanNotes(ws)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(scan.files, ",") != "ok.md" {
		t.Fatalf("files %v", scan.files)
	}
}

func TestPullLinksIncompleteScanFailsClosed(t *testing.T) {
	for _, missingSource := range []bool{false, true} {
		t.Run(fmt.Sprint(missingSource), func(t *testing.T) {
			ref := boardOn(t)
			put := func(name, text string) {
				t.Helper()
				p := filepath.Join(ref.Workspace, filepath.FromSlash(name))
				if err := os.MkdirAll(filepath.Dir(p), 0755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(p, []byte(text), 0644); err != nil {
					t.Fatal(err)
				}
			}
			large := func() {
				f, err := os.Create(filepath.Join(ref.Workspace, "large.md"))
				if err != nil {
					t.Fatal(err)
				}
				if err = f.Truncate(linkByteLimit + 1); err != nil {
					t.Fatal(err)
				}
				if err = f.Close(); err != nil {
					t.Fatal(err)
				}
			}
			if missingSource {
				large()
			}
			put("source.md", "[[shared]]")
			put("first/shared.md", "")
			if !missingSource {
				large()
			}
			put("second/shared.md", "")
			board := `{"nodes":[{"id":"src","type":"file","file":"source.md","x":0,"y":0,"width":400,"height":300}],"edges":[]}`
			name := filepath.Join(ref.Workspace, filepath.FromSlash(ref.File))
			if err := os.WriteFile(name, []byte(board), 0644); err != nil {
				t.Fatal(err)
			}
			_, err := PullLinks(ref, "src", "out")
			if err == nil || !strings.Contains(err.Error(), "limit") {
				t.Fatalf("expected scan limit error, got %v", err)
			}
			after, err := os.ReadFile(name)
			if err != nil || string(after) != board {
				t.Fatalf("board changed, err=%v", err)
			}
		})
	}
}
