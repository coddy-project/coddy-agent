package extensions

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/acp"
)

// newTestStreamTransformer installs the named testdata fixture as an enabled
// message transformer and returns a live StreamTransformer for it.
func newTestStreamTransformer(t *testing.T, fixture string) *StreamTransformer {
	t.Helper()
	home := t.TempDir()
	wasm, err := os.ReadFile(filepath.Join("testdata", fixture))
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
	t.Cleanup(func() { _ = runtime.Close(context.Background()) })
	transformer, err := runtime.NewStreamTransformer(context.Background(), entry)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = transformer.Close(context.Background()) })
	return transformer
}

func TestStreamTransformerReturnsPatches(t *testing.T) {
	transformer := newTestStreamTransformer(t, "transform.wasm")
	response, err := transformer.Call(context.Background(), "message.transform_delta", SessionContext{ID: "sess_stream"}, map[string]any{"message_id": "msg_1", "delta": "original", "text": ""})
	if err != nil {
		t.Fatal(err)
	}
	if string(response) != `{"patches":[{"op":"clear"},{"op":"append","text":"transformed"}]}` {
		t.Fatalf("response: %s", response)
	}
}

// TestStreamTransformerRecoversAfterSlowCall holds the budget-overrun path:
// transform_slow.wasm spins while its request is large, so the first call runs
// past streamTransformBudget and wazero closes the module underneath it. The
// overrun must surface as its own error, and the next call must get a fresh
// module instance instead of failing until the stream is rebuilt.
func TestStreamTransformerRecoversAfterSlowCall(t *testing.T) {
	transformer := newTestStreamTransformer(t, "transform_slow.wasm")
	_, err := transformer.Call(context.Background(), "message.transform_delta", SessionContext{ID: "sess_slow"}, map[string]any{
		"message_id": "msg_1", "delta": strings.Repeat("x", 8<<10),
	})
	if err == nil || !strings.Contains(err.Error(), "budget") {
		t.Fatalf("slow call error = %v, want the budget overrun to be reported", err)
	}
	for i := 0; i < 2; i++ {
		response, err := transformer.Call(context.Background(), "message.transform_delta", SessionContext{ID: "sess_slow"}, map[string]any{
			"message_id": "msg_1", "delta": "short",
		})
		if err != nil {
			t.Fatalf("call %d after the budget overrun: %v", i+1, err)
		}
		if string(response) != `{"patches":[]}` {
			t.Fatalf("response: %s", response)
		}
	}
}

// TestStreamTransformerNormalMultiDeltaStream walks a whole message through
// begin, two deltas and end and applies the returned patches as the stream
// does, so a healthy transform run is covered next to the recovery path.
func TestStreamTransformerNormalMultiDeltaStream(t *testing.T) {
	transformer := newTestStreamTransformer(t, "transform.wasm")
	session := SessionContext{ID: "sess_multi"}
	text := ""
	sequence := 0
	for _, step := range []struct {
		operation string
		delta     string
	}{
		{"message.transform_begin", ""},
		{"message.transform_delta", "first"},
		{"message.transform_delta", "second"},
		{"message.transform_end", ""},
	} {
		sequence++
		response, err := transformer.Call(context.Background(), step.operation, session, map[string]any{
			"message_id": "msg_1", "sequence": sequence, "delta": step.delta, "text": text, "final": step.operation == "message.transform_end",
		})
		if err != nil {
			t.Fatalf("%s: %v", step.operation, err)
		}
		if step.operation == "message.transform_begin" {
			continue
		}
		var result struct {
			Patches []acp.MessagePatch `json:"patches"`
		}
		if err := json.Unmarshal(response, &result); err != nil {
			t.Fatalf("%s: %v", step.operation, err)
		}
		text, err = ApplyMessagePatches(text, result.Patches)
		if err != nil {
			t.Fatalf("%s: %v", step.operation, err)
		}
	}
	if text != "transformed" {
		t.Fatalf("transformed text = %q, want %q", text, "transformed")
	}
}
