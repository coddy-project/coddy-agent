package docsgen

import (
	"strings"
	"testing"
)

func mergeDocs(t *testing.T, base, left, right string) string {
	t.Helper()
	root := t.TempDir()
	gitInit(t, root)
	write(t, root, "base", base)
	write(t, root, "left", left)
	write(t, root, "right", right)
	out, err := gitCmd(root, "merge-file", "-p", "left", "base", "right")
	if err != nil {
		t.Fatalf("independent changes conflict: %v\n%s", err, out)
	}
	return out
}

func TestIndependentTranslationEditsMerge(t *testing.T) {
	root := translatedTree(t)
	const en, ru = "docs/g/start.md", "docs/ru/g/start.md"
	source, translation := readFile(t, root, en), readFile(t, root, ru)
	stamp := func(english, russian string) string {
		write(t, root, en, english)
		write(t, root, ru, russian)
		if _, err := Stamp(root, []string{ru}, false); err != nil {
			t.Fatal(err)
		}
		return readFile(t, root, ru)
	}
	base := stamp(source, translation)
	left := stamp(strings.ReplaceAll(source, "Download.", "Download twice."), strings.ReplaceAll(base, "Скачайте.", "Скачайте дважды."))
	right := stamp(strings.ReplaceAll(source, "More.", "More details."), strings.ReplaceAll(base, "Ещё.", "Подробнее."))
	merged := mergeDocs(t, base, left, right)
	write(t, root, ru, merged)
	wantProblem(t, checkRussian(t, root), ru, staleMarker)
	write(t, root, en, strings.NewReplacer("Download.", "Download twice.", "More.", "More details.").Replace(source))
	if problems := checkRussian(t, root); len(problems) != 0 {
		t.Fatalf("merged translation: %v", problems)
	}
}

func TestIndependentScreenshotsMerge(t *testing.T) {
	index := func(a, b int64) string {
		return RenderAssetIndex([]Asset{{Path: "chat/a.png", Size: a}, {Path: "settings/b.png", Size: b}})
	}
	if got := mergeDocs(t, index(1, 2), index(10, 2), index(1, 20)); got != index(10, 20) {
		t.Fatalf("merged inventory differs from regenerated inventory:\n%s", got)
	}
}

func TestIndependentTableRowsMerge(t *testing.T) {
	const source = "# HTTP\n\n| Route | Result |\n|---|---|\n| /a | one |\n| /b | two |\n| /c | three |\n"
	stamp := func(text string) string { return SetStamp("# HTTP\n", sourceStamp(text)) }
	left := strings.ReplaceAll(source, "one", "first")
	right := strings.ReplaceAll(source, "three", "last")
	both := strings.ReplaceAll(left, "three", "last")
	got := mergeDocs(t, stamp(source), stamp(left), stamp(right))
	if got != stamp(both) || SetStamp(got, sourceStamp(both)) != got {
		t.Fatalf("merged table stamp differs from the regenerated one:\n%s", got)
	}
	if digest, ok := ReadStamp(strings.ReplaceAll(got, "\n", "\r\n")); !ok || !stampMatches(both, digest) {
		t.Fatal("CRLF checkout invalidated the merged stamp")
	}
	if digest, ok := ReadStamp(got[:strings.LastIndex(got, "<!--")]); !ok || stampMatches(both, digest) {
		t.Fatal("missing last row went unnoticed")
	}
}
