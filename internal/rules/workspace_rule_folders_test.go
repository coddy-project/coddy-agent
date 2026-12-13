package rules_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/rules"
	"github.com/EvilFreelancer/coddy-agent/internal/workspace"
)

func TestWorkspaceRuleFoldersRejectEscapes(t *testing.T) {
	base := t.TempDir()
	root, outside := filepath.Join(base, "extra"), filepath.Join(base, "outside")
	writeRuleTree(t, outside, "leak.mdc", "nested/.coddy/rules/leak.mdc")
	writeRuleTree(t, root, ".cursor/rules/contained.mdc", "vendor/.coddy/rules/ignored.mdc", ".hidden/.coddy/rules/ignored.mdc")
	if err := os.Mkdir(filepath.Join(root, ".coddy"), 0o755); err != nil {
		t.Fatal(err)
	}
	link := func(rel, destination string) {
		t.Helper()
		if err := os.Symlink(rel, filepath.Join(root, destination)); err != nil {
			t.Skipf("symlink not available: %v", err)
		}
	}
	link(filepath.Join("..", "..", "outside"), filepath.Join(".coddy", "rules"))
	link(filepath.Join("..", "..", "..", "outside", "leak.mdc"), filepath.Join(".cursor", "rules", "leak.mdc"))
	link(filepath.Join("..", "outside", "nested"), "escape")
	folder := workspace.Folder{Name: "extra", Path: root, Instructions: "startup"}
	if got := ruleNames(rules.WorkspaceStartupRules(folder, nil)); strings.Join(got, ",") != "extra/contained" {
		t.Fatalf("startup rules = %v; want the first contained provider only", got)
	}
	folder.Instructions = "on_demand"
	if got := rules.WorkspacePathRules(folder, []string{filepath.Join(root, "escape", "pending.go")}, true, nil, nil); len(got) != 0 {
		t.Fatalf("escaping target activated rules: %v", ruleNames(got))
	}
	paths := []string{filepath.Join(root, "vendor", "pending.go"), filepath.Join(root, ".hidden", "pending.go")}
	if got := ruleNames(rules.WorkspacePathRules(folder, paths, true, nil, nil)); strings.Join(got, ",") != "extra/contained" {
		t.Fatalf("rules for hidden and dependency paths = %v; want root rules only", got)
	}
	if got := rules.WorkspacePathRules(folder, []string{filepath.Join(outside, "leak.mdc")}, true, nil, nil); len(got) != 0 {
		t.Fatalf("unrelated project activated rules: %v", ruleNames(got))
	}
}

func TestWorkspaceRuleFoldersLimitDirectoryToolActivation(t *testing.T) {
	root := t.TempDir()
	writeRuleTree(t, root, ".coddy/rules/base.mdc", "src/.coddy/rules/nested.mdc")
	folder := workspace.Folder{Name: "extra", Path: root, Instructions: "on_demand"}
	paths := []string{filepath.Join(root, "src")}
	if got := ruleNames(rules.WorkspacePathRules(folder, paths, false, nil, nil)); strings.Join(got, ",") != "extra/base" {
		t.Fatalf("directory tool activated %v, want root rule only", got)
	}
	if got := ruleNames(rules.WorkspacePathRules(folder, paths, true, nil, nil)); strings.Join(got, ",") != "extra/base,extra/src/nested" {
		t.Fatalf("explicit directory mention activated %v, want root and nested rule", got)
	}
}

func TestWorkspaceRuleFoldersRecognizeCachedStartupProvider(t *testing.T) {
	root := t.TempDir()
	writeRuleTree(t, root, ".coddy/rules/base.mdc")
	if err := os.MkdirAll(filepath.Join(root, ".cursor", "rules"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, ".cursor", "rules", "mirror.mdc"), []byte("---\nglobs: '*.go'\n---\nMIRROR"), 0o644); err != nil {
		t.Fatal(err)
	}
	folder := workspace.Folder{Name: "extra", Path: root, Instructions: "startup"}
	standing := rules.WorkspaceStartupRules(folder, nil)
	if len(standing) != 1 {
		t.Fatalf("startup rules = %v, want one", ruleNames(standing))
	}
	file := standing[0].FilePath
	keys := map[string]bool{rules.DocKey(file): true}
	if err := os.WriteFile(file, []byte("---\nglobs: '*.go'\n---\nMUTATED"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := rules.WorkspacePathRules(folder, []string{filepath.Join(root, "pending.go")}, true, nil, keys); len(got) != 0 {
		t.Fatalf("standing startup rule was read again, or exposed a lower provider: %v", ruleNames(got))
	}
}
