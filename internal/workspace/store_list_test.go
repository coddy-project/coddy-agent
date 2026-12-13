package workspace

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestListGroupsIdentitiesAndErrors(t *testing.T) {
	home := t.TempDir()
	first, second := filepath.Join(t.TempDir(), "first"), filepath.Join(t.TempDir(), "second")
	for _, p := range []string{first, second} {
		if err := os.Mkdir(p, 0755); err != nil {
			t.Fatal(err)
		}
	}
	for _, p := range []string{first, second} {
		if err := Save(home, p, Group{Name: "same"}); err != nil {
			t.Fatal(err)
		}
	}
	groups, err := ListGroups(home)
	if err != nil {
		t.Fatal(err)
	}
	if len(groups) != 2 || groups[0].ID == groups[1].ID || groups[0].Name != "same" || groups[1].Name != "same" {
		t.Fatalf("groups: %#v", groups)
	}
	ids := map[string]bool{groups[0].ID: true, groups[1].ID: true}
	if !ids[Identity(first, "same")] || !ids[Identity(second, "same")] {
		t.Fatalf("identity mismatch: %#v", groups)
	}
	if err := Save(home, first, Group{Name: "renamed"}); err != nil {
		t.Fatal(err)
	}
	groups, err = ListGroups(home)
	if err != nil {
		t.Fatal(err)
	}
	if len(groups) != 2 || groups[0].ID != Identity(first, "renamed") || ids[groups[0].ID] {
		t.Fatalf("renamed groups: %#v", groups)
	}
	firstPath, err := groupPath(home, first)
	if err != nil {
		t.Fatal(err)
	}
	secondPath, err := groupPath(home, second)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(firstPath, []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := ListGroups(home); err == nil {
		t.Fatal("corrupt definition accepted")
	}
	if err := os.Remove(firstPath); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(secondPath, firstPath); err == nil {
		if _, err := ListGroups(home); err == nil {
			t.Fatal("symlink accepted")
		}
	}
}

func TestListGroupsSkipsUnnamedAndBoundsFiles(t *testing.T) {
	home := t.TempDir()
	cwd := t.TempDir()
	if err := Save(home, cwd, Group{}); err != nil {
		t.Fatal(err)
	}
	groups, err := ListGroups(home)
	if err != nil || len(groups) != 0 {
		t.Fatalf("groups=%v err=%v", groups, err)
	}
	path, err := groupPath(home, cwd)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(strings.Repeat(" ", 1<<20+1)), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := ListGroups(home); err == nil {
		t.Fatal("oversized definition accepted")
	}
}

func TestSaveRejectsOversizeBeforeReplacingProject(t *testing.T) {
	home, cwd := t.TempDir(), t.TempDir()
	if err := Save(home, cwd, Group{Name: "existing"}); err != nil {
		t.Fatal(err)
	}
	large := Group{Name: "large"}
	for i := 0; i < 24; i++ {
		large.Folders = append(large.Folders, Folder{Name: string(rune('a' + i)), Path: t.TempDir(), Description: strings.Repeat("<", 8192)})
	}
	if err := Save(home, cwd, large); err == nil {
		t.Fatal("saved definition too large for History")
	}
	groups, err := ListGroups(home)
	if err != nil || len(groups) != 1 || groups[0].Name != "existing" {
		t.Fatalf("groups=%v err=%v", groups, err)
	}
}
