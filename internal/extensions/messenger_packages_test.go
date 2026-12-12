package extensions

import (
	"os"
	"path/filepath"
	"testing"
)

func TestBundledMessengerManifestsAreValidAPI3(t *testing.T) {
	for _, name := range []string{"max", "yandex", "vkteams", "viber", "express", "express-botx", "bitrix24"} {
		t.Run(name, func(t *testing.T) {
			manifest, err := os.ReadFile(filepath.Join("..", "..", "examples", "messenger-extensions", name, "manifest.json"))
			if err != nil {
				t.Fatal(err)
			}
			if err := installManifest(t, string(manifest), map[string]string{"backend.wasm": wasmFixture(t)}); err != nil {
				t.Fatalf("invalid manifest: %v", err)
			}
		})
	}
}
