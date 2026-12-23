package workspace

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestSaveGuardedPreservesIdentityAcrossRename(t *testing.T) {
	home, cwd, folder := t.TempDir(), t.TempDir(), t.TempDir()
	input := Group{ID: "forged", Revision: "forged", Name: "Original", Folders: []Folder{{Name: "extra", Path: folder}}}
	created, err := SaveGuarded(home, cwd, input, "", false)
	if err != nil || created.ID != Identity(cwd, input.Name) || created.Revision == "" || created.Revision == input.Revision {
		t.Fatalf("create = %+v, %v", created, err)
	}
	input.Name = "Renamed"
	updated, err := SaveGuarded(home, cwd, input, created.Revision, false)
	if err != nil || updated.ID != created.ID || updated.Revision == "" || updated.Revision == created.Revision {
		t.Fatalf("update = %+v, %v", updated, err)
	}
	if _, err := SaveGuarded(home, cwd, Group{Name: "Stale"}, created.Revision, true); err == nil {
		t.Fatal("stale replacement succeeded")
	} else {
		var conflict *RevisionConflict
		if !errors.As(err, &conflict) || conflict.Current == nil || conflict.Current.ID != updated.ID || conflict.Current.Name != updated.Name || conflict.Current.Revision != updated.Revision {
			t.Fatalf("conflict = %#v", err)
		}
	}
	loaded, err := Load(home, cwd)
	if err != nil || loaded.ID != updated.ID || loaded.Revision != updated.Revision || loaded.Name != input.Name || len(loaded.Folders) != 1 || loaded.Folders[0].Access != "instructions" {
		t.Fatalf("load = %+v, %v", loaded, err)
	}
	groups, err := ListGroups(home)
	if err != nil || len(groups) != 1 || groups[0] != (GroupIdentity{ID: updated.ID, Name: updated.Name}) {
		t.Fatalf("catalog = %+v, %v", groups, err)
	}
	input.Name = "Original"
	replaced, err := SaveGuarded(home, cwd, input, updated.Revision, true)
	if err != nil || replaced.ID == "" || replaced.ID == created.ID || replaced.ID == input.ID || replaced.Revision == updated.Revision {
		t.Fatalf("replace = %+v, %v", replaced, err)
	}
	if _, found, err := LoadShared(home, cwd, created.ID); err != nil || found {
		t.Fatalf("old project rebound after replacement: %v, %v", found, err)
	}
	if err := Delete(home, cwd); err != nil {
		t.Fatal(err)
	}
	groups, err = ListGroups(home)
	if err != nil || len(groups) != 0 {
		t.Fatalf("catalog after delete = %+v, %v", groups, err)
	}
}

func TestSharedWorkspaceLookupSkipsLegacyAndUnmatchedPaths(t *testing.T) {
	home := t.TempDir()
	cwd := filepath.Join(t.TempDir(), "primary")
	if err := os.Mkdir(cwd, 0o700); err != nil {
		t.Fatal(err)
	}
	folder := filepath.Join(t.TempDir(), "extra")
	if err := os.Mkdir(folder, 0o700); err != nil {
		t.Fatal(err)
	}
	input := Group{ID: "forged", Revision: "forged", Folders: []Folder{{Name: "extra", Path: folder}}}
	if err := Save(home, cwd, input); err != nil {
		t.Fatal(err)
	}
	id := Identity(cwd, "primary")
	legacy, err := LoadForEdit(home, cwd)
	if err != nil || legacy.ID != id || legacy.Revision == "" {
		t.Fatalf("legacy edit view = %+v, %v", legacy, err)
	}
	plain, err := Load(home, cwd)
	if err != nil || plain.ID != "" || plain.Revision != "" || ProjectID(cwd, plain) != id {
		t.Fatalf("legacy load = %+v, %v", plain, err)
	}
	if _, found, err := LoadShared(home, cwd, id); err != nil || found {
		t.Fatalf("legacy shared lookup = %v, %v", found, err)
	}
	upgraded, err := SaveGuarded(home, cwd, input, legacy.Revision, false)
	if err != nil || upgraded.ID != id || upgraded.Revision == legacy.Revision {
		t.Fatalf("upgrade = %+v, %v", upgraded, err)
	}
	if g, found, err := LoadShared(home, cwd, id); err != nil || !found || g.Revision != upgraded.Revision {
		t.Fatalf("matching shared lookup = %+v, %v, %v", g, found, err)
	}
	if err := os.Remove(folder); err != nil {
		t.Fatal(err)
	}
	if _, found, err := LoadShared(home, cwd, "unrelated"); err != nil || found {
		t.Fatalf("unmatched lookup validated unrelated folders: %v, %v", found, err)
	}
	if _, found, err := LoadShared(home, cwd, id); err == nil || found {
		t.Fatalf("matching lookup accepted missing folder: %v, %v", found, err)
	}
	if _, found, err := LoadShared(home, filepath.Join(t.TempDir(), "missing"), id); err != nil || found {
		t.Fatalf("missing project lookup = %v, %v", found, err)
	}
}

func TestSaveGuardedConcurrentCreate(t *testing.T) {
	home, cwd := t.TempDir(), t.TempDir()
	start := make(chan struct{})
	results := make(chan error, 2)
	for _, name := range []string{"first", "second"} {
		go func() {
			<-start
			_, err := SaveGuarded(home, cwd, Group{Name: name}, "", false)
			results <- err
		}()
	}
	close(start)
	var succeeded, conflicted int
	for range 2 {
		err := <-results
		var conflict *RevisionConflict
		switch {
		case err == nil:
			succeeded++
		case errors.As(err, &conflict) && conflict.Current != nil:
			conflicted++
		default:
			t.Fatalf("unexpected result: %v", err)
		}
	}
	if succeeded != 1 || conflicted != 1 {
		t.Fatalf("succeeded = %d, conflicted = %d", succeeded, conflicted)
	}
}
