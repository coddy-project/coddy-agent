package gitws

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestBuiltinHistoryParity(t *testing.T) {
	dir := initRepo(t)
	mustGit(t, dir, "checkout", "feature/login")
	mustGit(t, dir, "-c", "user.email=a@b", "-c", "user.name=Author", "commit", "--allow-empty", "-m", "Feature  subject")
	mustGit(t, dir, "checkout", "main")
	mustGit(t, dir, "-c", "user.email=a@b", "-c", "user.name=Author", "merge", "--no-ff", "feature/login", "-m", "Merge feature")
	mustGit(t, dir, "-c", "user.email=a@b", "-c", "user.name=Author", "tag", "-a", "release", "-m", "tag")
	want := make([]HistoryPage, 3)
	for i := range want {
		var err error
		want[i], err = History(context.Background(), dir, i, 1)
		if err != nil {
			t.Fatal(err)
		}
	}
	hideGitBinary(t)
	for i := range want {
		got, err := History(context.Background(), dir, i, 1)
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(got, want[i]) {
			t.Fatalf("page %d: got %+v want %+v", i, got, want[i])
		}
	}
}

func TestBuiltinHistoryDetachedUnbornAndCancellation(t *testing.T) {
	empty := t.TempDir()
	mustGit(t, empty, "init", "-b", "main")
	dir := initRepo(t)
	mustGit(t, dir, "checkout", "--detach")
	want, err := History(context.Background(), dir, 0, 100)
	if err != nil {
		t.Fatal(err)
	}
	hideGitBinary(t)
	page, err := History(context.Background(), empty, 0, 100)
	if err != nil || len(page.Commits) != 0 {
		t.Fatalf("unborn: %+v %v", page, err)
	}
	page, err = History(context.Background(), dir, 0, 100)
	if err != nil || !reflect.DeepEqual(page, want) {
		t.Fatalf("detached: %+v %v, want %+v", page, err, want)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := History(ctx, dir, 0, 100); err != context.Canceled {
		t.Fatalf("cancelled: %v", err)
	}
}

func TestBuiltinComparisonOldCommitNested(t *testing.T) {
	dir := commitRepo(t, map[string]string{"app/migrations/a.sql": "first\n", "app/migrations/deleted.sql": "old\n", "other/migrations/outside.sql": "outside\n"})
	base, err := Baseline(context.Background(), filepath.Join(dir, "app"), []string{"migrations"})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "app/migrations/a.sql"), []byte("second\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(dir, "app/migrations/deleted.sql")); err != nil {
		t.Fatal(err)
	}
	writeFile(t, dir, "app/migrations/new.sql", "new\n")
	writeFile(t, dir, "other/migrations/outside.sql", "changed\n")
	mustGit(t, dir, "add", ".")
	mustGit(t, dir, "-c", "user.name=A", "-c", "user.email=a@b", "commit", "-m", "second")
	want, err := ChangedSince(context.Background(), filepath.Join(dir, "app"), base, []string{"migrations"})
	if err != nil {
		t.Fatal(err)
	}
	expected := map[string]string{"migrations/a.sql": leveled("second\n"), "migrations/deleted.sql": ""}
	if !reflect.DeepEqual(want, expected) {
		t.Fatalf("CLI got %v, want %v", want, expected)
	}
	hideGitBinary(t)
	got, err := ChangedSince(context.Background(), filepath.Join(dir, "app"), base, []string{"migrations"})
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v %v, want %v", got, err, want)
	}
}

func TestBuiltinHistoryManyBranchesPages(t *testing.T) {
	dir := initRepo(t)
	for i := 0; i < 12; i++ {
		name := fmt.Sprintf("branch-%02d", i)
		mustGit(t, dir, "checkout", "-b", name, "main")
		mustGit(t, dir, "-c", "user.name=A", "-c", "user.email=a@b", "commit", "--allow-empty", "-m", name)
	}
	var want []HistoryPage
	for offset := 0; offset < 15; offset += 3 {
		page, err := History(context.Background(), dir, offset, 3)
		if err != nil {
			t.Fatal(err)
		}
		want = append(want, page)
	}
	hideGitBinary(t)
	for i, expected := range want {
		got, err := History(context.Background(), dir, i*3, 3)
		if err != nil || !reflect.DeepEqual(got, expected) {
			t.Fatalf("page %d: got %+v %v, want %+v", i, got, err, expected)
		}
	}
}

func TestBuiltinBaselineParity(t *testing.T) {
	dir := commitRepo(t, map[string]string{"db/migrate/a.sql": "before\n"})
	if err := os.WriteFile(filepath.Join(dir, "db/migrate/a.sql"), []byte("after\n"), 0600); err != nil {
		t.Fatal(err)
	}
	want, err := Baseline(context.Background(), dir, []string{"db/migrate"})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "db/migrate/a.sql"), []byte("later\n"), 0600); err != nil {
		t.Fatal(err)
	}
	wantChanged, err := ChangedSince(context.Background(), dir, want, []string{"db/migrate"})
	if err != nil {
		t.Fatal(err)
	}
	hideGitBinary(t)
	gotChanged, err := ChangedSince(context.Background(), dir, want, []string{"db/migrate"})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(gotChanged, wantChanged) {
		t.Fatalf("changed got %+v want %+v", gotChanged, wantChanged)
	}
	got, err := Baseline(context.Background(), dir, []string{"db/migrate"})
	if err != nil {
		t.Fatal(err)
	}
	if reflect.DeepEqual(got, want) {
		t.Fatal("baseline did not observe later edit")
	}
}

func TestBuiltinHistoryShallow(t *testing.T) {
	source := initRepo(t)
	mustGit(t, source, "-c", "user.name=A", "-c", "user.email=a@b", "commit", "--allow-empty", "-m", "tip")
	clone := filepath.Join(t.TempDir(), "clone")
	mustGit(t, t.TempDir(), "clone", "--depth=1", "file://"+filepath.ToSlash(source), clone)
	want, err := History(context.Background(), clone, 0, 100)
	if err != nil {
		t.Fatal(err)
	}
	hideGitBinary(t)
	got, err := History(context.Background(), clone, 0, 100)
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v %v want %+v", got, err, want)
	}
}

func TestBuiltinHistoryNestedTags(t *testing.T) {
	dir := initRepo(t)
	mustGit(t, dir, "-c", "user.name=A", "-c", "user.email=a@b", "tag", "-a", "inner", "-m", "inner")
	mustGit(t, dir, "-c", "user.name=A", "-c", "user.email=a@b", "tag", "-a", "outer", "inner", "-m", "outer")
	mustGit(t, dir, "tag", "-d", "inner")
	mustGit(t, dir, "checkout", "feature/login")
	mustGit(t, dir, "-c", "user.name=A", "-c", "user.email=a@b", "commit", "--allow-empty", "-m", "new tip")
	mustGit(t, dir, "branch", "-D", "main")
	want, err := History(context.Background(), dir, 0, 100)
	if err != nil {
		t.Fatal(err)
	}
	hideGitBinary(t)
	got, err := History(context.Background(), dir, 0, 100)
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v %v want %+v", got, err, want)
	}
}

func TestBuiltinBaselineUnchangedLarge(t *testing.T) {
	dir := commitRepo(t, map[string]string{"migrations/a.sql": strings.Repeat("x", maxCompareBytes+1)})
	want, err := Baseline(context.Background(), dir, []string{"migrations"})
	if err != nil {
		t.Fatal(err)
	}
	hideGitBinary(t)
	got, err := Baseline(context.Background(), dir, []string{"migrations"})
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v %v want %+v", got, err, want)
	}
	if err := os.WriteFile(filepath.Join(dir, "migrations/a.sql"), []byte("changed"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := Baseline(context.Background(), dir, []string{"migrations"}); err == nil {
		t.Fatal("changed oversized committed file was accepted")
	}
}

func BenchmarkBuiltinHistory2000(b *testing.B) {
	dir := os.Getenv("GITWS_BENCH_REPO")
	if dir == "" {
		b.Skip("set GITWS_BENCH_REPO to the 2000-commit fixture")
	}
	b.Setenv("PATH", "")
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		if _, err := History(context.Background(), dir, 0, 100); err != nil {
			b.Fatal(err)
		}
	}
}

func TestBuiltinHistoryReferenceObjects(t *testing.T) {
	for _, tc := range []struct {
		name, ref, object string
		corrupt           bool
	}{
		{"missing branch", "refs/heads/broken", "", false},
		{"missing tag target", "refs/tags/broken", "tag", false},
		{"corrupt branch", "refs/heads/broken", "commit", true},
		{"corrupt tag target", "refs/tags/broken", "tag", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := commitRepo(t, map[string]string{"a": "content"})
			missing := strings.Repeat("1", 40)
			if tc.corrupt {
				missing = mustGit(t, dir, "hash-object", "-w", "a")
				path := filepath.Join(dir, ".git", "objects", missing[:2], missing[2:])
				if err := os.Chmod(path, 0600); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte("corrupt"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			target := missing
			if tc.object == "tag" {
				body := fmt.Sprintf("object %s\ntype commit\ntag broken\ntagger A <a@b> 1600000000 +0000\n\nmessage\n", missing)
				cmd := exec.Command("git", "hash-object", "-t", "tag", "-w", "--stdin")
				cmd.Dir = dir
				cmd.Stdin = strings.NewReader(body)
				out, err := cmd.Output()
				if err != nil {
					t.Fatal(err)
				}
				target = strings.TrimSpace(string(out))
			}
			path := filepath.Join(dir, ".git", filepath.FromSlash(tc.ref))
			if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte(target+"\n"), 0600); err != nil {
				t.Fatal(err)
			}
			if _, err := builtinHistory(context.Background(), dir, 0, 100); err == nil {
				t.Fatal("corrupt or missing reference object was ignored")
			}
		})
	}
}

func TestBuiltinHistoryNonCommitTags(t *testing.T) {
	dir := commitRepo(t, map[string]string{"a": "content"})
	for _, rev := range []string{"HEAD^{tree}", "HEAD:a"} {
		h := mustGit(t, dir, "rev-parse", rev)
		mustGit(t, dir, "tag", fmt.Sprintf("object-%d", len(rev)), h)
	}
	page, err := builtinHistory(context.Background(), dir, 0, 100)
	if err != nil || len(page.Commits) != 1 {
		t.Fatalf("history: %+v %v", page, err)
	}
	for _, ref := range page.Commits[0].Refs {
		if strings.HasPrefix(ref, "tag: object-") {
			t.Fatalf("non-commit tag shown: %s", ref)
		}
	}
}

func TestBuiltinComparisonNestedDeletionAndEmptyFolders(t *testing.T) {
	dir := commitRepo(t, map[string]string{"app/migrations/sub/a.sql": "old"})
	cwd := filepath.Join(dir, "app")
	head := mustGit(t, dir, "rev-parse", "HEAD")
	if err := os.RemoveAll(filepath.Join(cwd, "migrations", "sub")); err != nil {
		t.Fatal(err)
	}
	for _, folders := range [][]string{{"migrations"}, nil} {
		_, cli, err := changedFromCommit(context.Background(), cwd, head, folders)
		if err != nil {
			t.Fatal(err)
		}
		_, builtin, err := builtinChangedFromCommit(context.Background(), cwd, head, folders)
		if err != nil {
			t.Fatal(err)
		}
		want := map[string]string{}
		if len(folders) > 0 {
			want["migrations/sub/a.sql"] = ""
		}
		if !reflect.DeepEqual(cli, want) || !reflect.DeepEqual(builtin, want) {
			t.Fatalf("folders %v: cli=%v builtin=%v want=%v", folders, cli, builtin, want)
		}
	}
}

func TestBuiltinBaselineUnchangedBeyondScanLimit(t *testing.T) {
	dir := commitRepo(t, map[string]string{"migrations/a.sql": strings.Repeat("x", (64<<20)+1)})
	_, cli, err := changedFromCommit(context.Background(), dir, "HEAD", []string{"migrations"})
	if err != nil || len(cli) != 0 {
		t.Fatalf("CLI: %v %v", cli, err)
	}
	_, _, err = builtinChangedFromCommit(context.Background(), dir, "HEAD", []string{"migrations"})
	if err == nil || !strings.Contains(err.Error(), "larger than") {
		t.Fatalf("builtin must report scan limit: %v", err)
	}
}

func TestBuiltinHistoryTagBounds(t *testing.T) {
	for _, tc := range []struct {
		name      string
		depth     int
		oversized bool
	}{{"depth", 33, false}, {"oversized commit", 0, true}} {
		t.Run(tc.name, func(t *testing.T) {
			dir := commitRepo(t, map[string]string{"a": "content"})
			target := mustGit(t, dir, "rev-parse", "HEAD")
			if tc.oversized {
				tree := mustGit(t, dir, "rev-parse", "HEAD^{tree}")
				body := fmt.Sprintf("tree %s\nauthor A <a@b> 1600000000 +0000\ncommitter A <a@b> 1600000000 +0000\n\n%s", tree, strings.Repeat("x", maxHistoryCommitBytes))
				cmd := exec.Command("git", "hash-object", "-t", "commit", "-w", "--stdin")
				cmd.Dir = dir
				cmd.Stdin = strings.NewReader(body)
				out, err := cmd.Output()
				if err != nil {
					t.Fatal(err)
				}
				target = strings.TrimSpace(string(out))
			}
			for i := 0; i < tc.depth; i++ {
				typ := "tag"
				if i == 0 {
					typ = "commit"
				}
				body := fmt.Sprintf("object %s\ntype %s\ntag t\ntagger A <a@b> 1600000000 +0000\n\nmessage\n", target, typ)
				cmd := exec.Command("git", "hash-object", "-t", "tag", "-w", "--stdin")
				cmd.Dir = dir
				cmd.Stdin = strings.NewReader(body)
				out, err := cmd.Output()
				if err != nil {
					t.Fatal(err)
				}
				target = strings.TrimSpace(string(out))
			}
			path := filepath.Join(dir, ".git", "refs", "tags", "bounded")
			if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte(target+"\n"), 0600); err != nil {
				t.Fatal(err)
			}
			if _, err := builtinHistory(context.Background(), dir, 0, 100); err == nil {
				t.Fatal("expected bounded history error")
			}
		})
	}
}
