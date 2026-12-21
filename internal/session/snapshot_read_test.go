package session

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestReadSnapshotOptionalTranscript(t *testing.T) {
	store := &FileStore{Root: t.TempDir()}
	const id = "sess_snapshot"
	dir, err := store.EnsureLayout(id)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, messagesFile)
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	if snap, err := store.ReadSnapshot(id); err != nil || len(snap.Messages) != 0 {
		t.Fatalf("optional transcript: snapshot = %v, error = %v", snap, err)
	}
	for _, valid := range []string{`{"messages":null}`, `{"messages":[]}`} {
		if err := os.WriteFile(path, []byte(valid), 0o600); err != nil {
			t.Fatal(err)
		}
		if snap, err := store.ReadSnapshot(id); err != nil || len(snap.Messages) != 0 {
			t.Fatalf("%s: snapshot = %v, error = %v", valid, snap, err)
		}
	}
	if err := os.WriteFile(path, []byte(`{"messages":[`), 0o600); err != nil {
		t.Fatal(err)
	}
	if snap, err := store.ReadSnapshot(id); snap != nil || err == nil || !strings.Contains(err.Error(), "messages.json") {
		t.Errorf("damaged transcript: snapshot = %v, error = %v; want no snapshot and a messages.json error", snap, err)
	}
}
