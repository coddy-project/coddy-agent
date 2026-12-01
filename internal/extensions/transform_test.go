package extensions

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestMessageTransformFailureKeepsOriginalText(t *testing.T) {
	home := t.TempDir()
	wasm, err := os.ReadFile(filepath.Join("testdata", "echo.wasm"))
	if err != nil {
		t.Fatal(err)
	}
	manifest := `{"api":2,"id":"broken","name":"Broken transformer","version":"1","permissions":["messages.transform"],"backend":{"type":"wazero","entry":"backend.wasm","abi":1},"contributes":{"message_transform":true}}`
	store := NewStore(home)
	entry, err := store.Install(archive(t, map[string]string{"manifest.json": manifest, "backend.wasm": string(wasm)}))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.SetEnabled(entry.ID, entry.SHA256, true); err != nil {
		t.Fatal(err)
	}
	if !HasMessageTransformers(home) {
		t.Fatal("enabled transformer is not visible")
	}
	text, err := TransformMessage(context.Background(), home, "sess_1", t.TempDir(), "agent", "original")
	if text != "original" || err == nil {
		t.Fatalf("text=%q err=%v", text, err)
	}
}
