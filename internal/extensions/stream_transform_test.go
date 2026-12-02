package extensions

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestStreamTransformerReturnsPatches(t *testing.T) {
	home := t.TempDir()
	wasm, err := os.ReadFile(filepath.Join("testdata", "transform.wasm"))
	if err != nil {
		t.Fatal(err)
	}
	manifest := `{"api":2,"id":"redactor","name":"Redactor","version":"1","permissions":["messages.transform"],"backend":{"type":"wazero","entry":"backend.wasm","abi":1},"contributes":{"message_transform":true}}`
	store := NewStore(home)
	entry, err := store.Install(archive(t, map[string]string{"manifest.json": manifest, "backend.wasm": string(wasm)}))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.SetEnabled(entry.ID, entry.SHA256, true); err != nil {
		t.Fatal(err)
	}
	runtime, err := NewRuntime(home)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = runtime.Close(context.Background()) }()
	transformer, err := runtime.NewStreamTransformer(context.Background(), entry)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = transformer.Close(context.Background()) }()
	response, err := transformer.Call(context.Background(), "message.transform_delta", SessionContext{ID: "sess_stream"}, map[string]any{"message_id": "msg_1", "delta": "original", "text": ""})
	if err != nil {
		t.Fatal(err)
	}
	if string(response) != `{"patches":[{"op":"clear"},{"op":"append","text":"transformed"}]}` {
		t.Fatalf("response: %s", response)
	}
}
