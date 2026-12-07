package extensions

import (
	"os"
	"path/filepath"
	"testing"
)

func TestToolCallPermissionRequiresExplicitAllowlist(t *testing.T) {
	wasm, err := os.ReadFile(filepath.Join("testdata", "echo.wasm"))
	if err != nil {
		t.Fatal(err)
	}
	manifest := `{"api":2,"id":"caller","name":"Caller","version":"1","permissions":["tools.call"],"backend":{"type":"wazero","entry":"backend.wasm","abi":1}}`
	if _, err := NewStore(t.TempDir()).Install(archive(t, map[string]string{"manifest.json": manifest, "backend.wasm": string(wasm)})); err == nil {
		t.Fatal("tools.call without grants.tools.allow was accepted")
	}
}
