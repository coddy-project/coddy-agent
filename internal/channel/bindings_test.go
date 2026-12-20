package channel

import (
	"os"
	"path/filepath"
	"testing"
)

func TestBindingStoreCommitsBeforePublishing(t *testing.T) {
	path := filepath.Join(t.TempDir(), "missing", "bindings.json")
	store, err := OpenBindingStore(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Bind("user:1", "session-1"); err != nil {
		t.Fatal(err)
	}
	current, err := store.Current("user:1")
	if err != nil || current != "session-1" {
		t.Fatalf("current %q, %v", current, err)
	}
	reopened, err := OpenBindingStore(path)
	if err != nil {
		t.Fatal(err)
	}
	current, _ = reopened.Current("user:1")
	if current != "session-1" {
		t.Fatalf("persisted binding %q", current)
	}
}

func TestBindingStoreQuarantinesCorruptState(t *testing.T) {
	path := filepath.Join(t.TempDir(), "bindings.json")
	if err := os.WriteFile(path, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	store, err := OpenBindingStore(path)
	if err != nil {
		t.Fatal(err)
	}
	if current, _ := store.Current("user:1"); current != "" {
		t.Fatalf("corrupt binding %q", current)
	}
	if _, err := os.Stat(path + ".corrupt"); err != nil {
		t.Fatal(err)
	}
}

func TestBindingStoreQuarantinesNullAndCanBind(t *testing.T) {
	path := filepath.Join(t.TempDir(), "bindings.json")
	if err := os.WriteFile(path, []byte("null\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	store, err := OpenBindingStore(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Bind("user:1", "session-1"); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path + ".corrupt")
	if err != nil || string(data) != "null\n" {
		t.Fatalf("quarantined state %q, err %v", data, err)
	}
	reopened, err := OpenBindingStore(path)
	if err != nil {
		t.Fatal(err)
	}
	if current, err := reopened.Current("user:1"); current != "session-1" || err != nil {
		t.Fatalf("persisted binding %q, err %v", current, err)
	}
}
