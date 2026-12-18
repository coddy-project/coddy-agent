package rules_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/rules"
	"github.com/EvilFreelancer/coddy-agent/internal/workspace"
)

func TestWorkspaceDocumentsOnlyReadTouchedChains(t *testing.T) {
	root := t.TempDir()
	for _, path := range []string{"AGENTS.md", "DESIGN.md", "src/AGENTS.md", "unrelated/DESIGN.md", "src/vendor/AGENTS.md", "src/.hidden/AGENTS.md"} {
		writeRuleTree(t, root, path)
	}
	paths := []string{filepath.Join(root, "src", "vendor", "future.go"), filepath.Join(root, "src", ".hidden", "future.go")}
	got := rules.WorkspaceDocuments(workspace.Folder{Name: "extras", Path: root, Instructions: "on_demand"}, paths)
	if want := "extras/AGENTS.md,extras/DESIGN.md,extras/src/AGENTS.md"; strings.Join(ruleNames(got), ",") != want {
		t.Fatalf("documents = %v, want %s", ruleNames(got), want)
	}
}

func TestWorkspaceDocumentsStayUnderTheirRoot(t *testing.T) {
	main, extra, outside := t.TempDir(), t.TempDir(), t.TempDir()
	writeRuleTree(t, extra, "AGENTS.md")
	writeRuleTree(t, outside, "DESIGN.md")
	for _, link := range []struct{ target, path string }{
		{filepath.Join("..", filepath.Base(outside), "DESIGN.md"), filepath.Join(extra, "DESIGN.md")},
		{filepath.Join("..", filepath.Base(outside)), filepath.Join(extra, "escape")},
	} {
		if err := os.Symlink(link.target, link.path); err != nil {
			t.Skipf("symlink not available: %v", err)
		}
	}
	folder := workspace.Folder{Name: "extras", Path: extra, Instructions: "startup"}
	standing := rules.LoadWorkspaceStanding("", main, nil, workspace.Group{Folders: []workspace.Folder{folder}})
	if len(standing.Docs) != 1 || standing.Docs[0].Label != filepath.Base(extra)+"/AGENTS.md" {
		t.Fatalf("startup docs = %v, want the contained regular file", standing.Docs)
	}
	folder.Instructions = "on_demand"
	if got := rules.WorkspaceDocuments(folder, []string{filepath.Join(extra, "escape", "future.go")}); len(got) != 0 {
		t.Fatalf("escaping target activated %v", ruleNames(got))
	}
}

func TestWorkspaceDocumentsBoundRegularReads(t *testing.T) {
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "DESIGN.md"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "AGENTS.md"), []byte(strings.Repeat("x", 300*1024)), 0o644); err != nil {
		t.Fatal(err)
	}
	folder := workspace.Folder{Name: "extras", Path: root, Instructions: "on_demand"}
	got := rules.WorkspaceDocuments(folder, []string{filepath.Join(root, "future.go")})
	if len(got) != 1 || !strings.HasSuffix(got[0].Content, "...(truncated)") || len(got[0].Content) > 257*1024 {
		t.Fatalf("expected only the bounded regular document, got %v", ruleNames(got))
	}
	folder.Instructions = "off"
	if got := rules.WorkspaceDocuments(folder, []string{filepath.Join(root, "future.go")}); len(got) != 0 {
		t.Fatalf("disabled root activated %v", ruleNames(got))
	}
}

func TestWorkspaceDocumentsDedupeContainedLinksWithOperatorFiles(t *testing.T) {
	main, extra := t.TempDir(), t.TempDir()
	writeRuleTree(t, extra, "AGENTS.md")
	link := filepath.Join(extra, "DESIGN.md")
	if err := os.Symlink("AGENTS.md", link); err != nil {
		t.Skipf("symlink not available: %v", err)
	}
	folder := workspace.Folder{Name: "extras", Path: extra, Instructions: "startup"}
	group := workspace.Group{Folders: []workspace.Folder{folder}}
	standing := rules.LoadWorkspaceStanding("", main, []string{link}, group)
	if len(standing.Docs) != 1 || standing.Docs[0].Label != filepath.Base(extra)+"/AGENTS.md" || len(standing.User) != 0 || len(standing.Keys) != 1 {
		t.Fatalf("standing documents did not dedupe the link: %#v", standing)
	}
	standing = rules.LoadWorkspaceStanding(extra, main, []string{link}, group)
	if len(standing.Docs) != 1 || standing.Docs[0].Label == "extras/AGENTS.md" || len(standing.User) != 0 || len(standing.Keys) != 1 {
		t.Fatalf("operator's home document should win: %#v", standing)
	}
}
