package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cucumber/godog"
)

func TestWallpaperAgentFeature(t *testing.T) {
	var env *Env
	var result string
	suite := godog.TestSuite{Name: "wallpaper_agent", Options: &godog.Options{Format: "pretty", Paths: []string{"../../features/wallpaper_agent.feature"}, TestingT: t, Strict: true}, ScenarioInitializer: func(sc *godog.ScenarioContext) {
		sc.Step(`^a workspace containing a raster picture$`, func() error {
			root := t.TempDir()
			if err := os.WriteFile(filepath.Join(root, "wall.png"), []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR\x00\x00\x00\x01\x00\x00\x00\x01\x08\x02\x00\x00\x00"), 0600); err != nil {
				return err
			}
			env = &Env{CWD: root, SessionDir: t.TempDir(), SessionID: "sess_test"}
			return nil
		})
		sc.Step(`^the agent proposes the picture as wallpaper$`, func() error {
			var err error
			result, err = NewRegistry().Execute(context.Background(), "wallpaper_set", `{"path":"wall.png"}`, env)
			return err
		})
		sc.Step(`^the proposal references a session artifact and requires confirmation$`, func() error {
			var out struct {
				Wallpaper WallpaperProposal `json:"wallpaper"`
				Message   string            `json:"message"`
			}
			if err := json.Unmarshal([]byte(result), &out); err != nil {
				return err
			}
			if out.Wallpaper.Kind != "artifact" || out.Wallpaper.ID == "" || !strings.Contains(out.Wallpaper.URL, "/artifacts/") || !strings.Contains(out.Message, "confirm") {
				return fmt.Errorf("invalid proposal: %s", result)
			}
			return nil
		})
	}}
	if suite.Run() != 0 {
		t.Fatal("wallpaper feature failed")
	}
}
