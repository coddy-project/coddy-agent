package extensions

import (
	"crypto/rand"
	"strings"
	"testing"
)

func TestArchiveAllows32MiBAndRejectsLargerPackages(t *testing.T) {
	manifest := `{"api":3,"id":"large","name":"Large","version":"1","backend":{"type":"wazero","entry":"backend.wasm","abi":1}}`
	padding := make([]byte, 9<<20)
	if _, err := rand.Read(padding); err != nil {
		t.Fatal(err)
	}
	packageBytes := archive(t, map[string]string{"manifest.json": manifest, "backend.wasm": wasmFixture(t), "padding.bin": string(padding)})
	if len(packageBytes) <= 8<<20 {
		t.Fatalf("acceptance ZIP is only %d bytes", len(packageBytes))
	}
	if _, err := NewStore(t.TempDir()).Install(packageBytes); err != nil {
		t.Fatalf("a package larger than the old 8 MiB limit was refused: %v", err)
	}
	random := make([]byte, 33<<20)
	if _, err := rand.Read(random); err != nil {
		t.Fatal(err)
	}
	if err := installManifest(t, manifest, map[string]string{"backend.wasm": wasmFixture(t), "padding.bin": string(random)}); err == nil || !strings.Contains(err.Error(), "ZIP exceeds 32 MiB") {
		t.Fatalf("a 33 MiB package was accepted: %v", err)
	}
	if err := installManifest(t, manifest, map[string]string{"backend.wasm": wasmFixture(t), "padding.bin": strings.Repeat("x", 64<<20)}); err == nil || !strings.Contains(err.Error(), "expanded ZIP exceeds 64 MiB") {
		t.Fatalf("an expanded package over 64 MiB was accepted: %v", err)
	}
}
