package extensions_test

import (
	"archive/zip"
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/extensions"
	"github.com/EvilFreelancer/coddy-agent/internal/tooling"
	"github.com/cucumber/godog"
)

func TestWASMExtensionsV2Feature(t *testing.T) {
	var home string
	var result string
	var modes []extensions.ModeInfo
	suite := godog.TestSuite{Name: "extensions_v2", Options: &godog.Options{Format: "progress", Paths: []string{"../../features/extensions_v2.feature"}, TestingT: t}, ScenarioInitializer: func(sc *godog.ScenarioContext) {
		sc.Before(func(ctx context.Context, _ *godog.Scenario) (context.Context, error) {
			home = t.TempDir()
			return ctx, nil
		})
		sc.Step(`^an enabled v2 extension with a WASM backend$`, func() error {
			wasm, err := os.ReadFile(filepath.Join("testdata", "echo.wasm"))
			if err != nil {
				return err
			}
			manifest := `{"api":2,"id":"demo","name":"Demo","version":"1","backend":{"type":"wazero","entry":"backend.wasm","abi":1},"contributes":{"tools":[{"name":"demo_echo","description":"Echo through WASM","input_schema":{"type":"object"},"modes":["demo/review"],"effect":"read","requires_permission":false}],"modes":[{"id":"demo/review","base":"ask","tools":["demo_echo"]}]}}`
			var archive bytes.Buffer
			writer := zip.NewWriter(&archive)
			for name, body := range map[string]string{"manifest.json": manifest, "backend.wasm": string(wasm)} {
				file, err := writer.Create(name)
				if err != nil {
					return err
				}
				if _, err := file.Write([]byte(body)); err != nil {
					return err
				}
			}
			if err := writer.Close(); err != nil {
				return err
			}
			store := extensions.NewStore(home)
			row, err := store.Install(archive.Bytes())
			if err != nil {
				return err
			}
			_, err = store.SetEnabled(row.ID, row.SHA256, true)
			return err
		})
		sc.Step(`^its contributed tool is called through the tool registry$`, func() error {
			registry := tooling.NewRegistry()
			if _, err := extensions.RegisterTools(registry, home, nil); err != nil {
				return err
			}
			var err error
			result, err = registry.Execute(context.Background(), "demo_echo", `{}`, &tooling.Env{})
			return err
		})
		sc.Step(`^the WASM response reaches the tool result$`, func() error {
			if result != "hello from wasm" {
				return fmt.Errorf("result = %q", result)
			}
			return nil
		})
		sc.Step(`^its custom mode is advertised alongside the built-in modes$`, func() error {
			modes = extensions.ListModes(home)
			seen := map[string]bool{}
			for _, mode := range modes {
				seen[mode.ID] = true
			}
			for _, id := range []string{"agent", "plan", "ask", "demo/review"} {
				if !seen[id] {
					return fmt.Errorf("mode %s is missing", id)
				}
			}
			return nil
		})
	}}
	if suite.Run() != 0 {
		t.Fatal("WASM extensions v2 feature failed")
	}
}
