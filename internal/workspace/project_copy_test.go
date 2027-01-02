package workspace

import (
	"context"
	"errors"
	"testing"
)

func TestProjectCopyReferenceProjectionRejectsUnboundPrimary(t *testing.T) {
	home, cwd, unbound := t.TempDir(), t.TempDir(), t.TempDir()
	g, err := SaveGuarded(home, cwd, Group{Name: "saved"}, "", false)
	if err != nil {
		t.Fatal(err)
	}
	path, err := groupPath(home, cwd)
	if err != nil {
		t.Fatal(err)
	}
	if err := writeGroup(path, unbound, g); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	calls := 0
	err = VisitProjectReferences(ctx, home, func(id, path string, got Group) {
		calls++
		if id != g.ID || path != "" {
			t.Fatalf("unexpected projection: %q %q", id, path)
		}
		cancel()
	})
	if calls != 1 || !errors.Is(err, context.Canceled) {
		t.Fatalf("projection: %d calls, %v", calls, err)
	}
}
