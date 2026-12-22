package tools

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/session"
)

func TestWallpaperSetProposal(t *testing.T) {
	root := t.TempDir()
	sd := t.TempDir()
	// A recognizable PNG header is sufficient for the existing preview endpoint.
	picture := []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR\x00\x00\x00\x01\x00\x00\x00\x01\x08\x02\x00\x00\x00")
	if err := os.WriteFile(filepath.Join(root, "wall.png"), picture, 0600); err != nil {
		t.Fatal(err)
	}
	tool, ok := NewRegistry().Get("wallpaper_set")
	if !ok {
		t.Fatal("wallpaper_set is not registered")
	}
	env := &Env{CWD: root, SessionDir: sd, SessionID: "sess_test"}
	result, err := tool.Execute(context.Background(), `{"path":"wall.png"}`, env)
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		Wallpaper WallpaperProposal `json:"wallpaper"`
		Message   string            `json:"message"`
	}
	if err := json.Unmarshal([]byte(result), &got); err != nil {
		t.Fatal(err)
	}
	if got.Wallpaper.ID == "" || got.Message == "" {
		t.Fatalf("invalid proposal: %s", result)
	}
	if strings.Contains(result, root) {
		t.Error("absolute workspace path in tool result")
	}
	for _, bad := range []string{`{}`, `{"path":"wall.png","name":""}`, `{"path":"../escape.png"}`, `{"path":"wall.png","extra":1}`, `{"path":"wall.png","name":"x"}`, `{"path":"wall.png","path":"wall.png"}`} {
		if _, err := tool.Execute(context.Background(), bad, env); err == nil {
			t.Errorf("accepted %s", bad)
		}
	}
	if err := os.WriteFile(filepath.Join(root, "text.png"), []byte("not a picture"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := tool.Execute(context.Background(), `{"path":"text.png"}`, env); err == nil {
		t.Error("accepted non-raster")
	}
	entries, err := os.ReadDir(session.ArtifactsPath(sd))
	if err != nil || len(entries) != 2 {
		t.Errorf("expected one approved image and its manifest, got %v: %v", entries, err)
	}
	env.GeneratedWallpaper = func(name string) (string, []byte, error) { return "generated-abc.png", picture, nil }
	generated, err := tool.Execute(context.Background(), `{"name":"generated-1.png"}`, env)
	if err != nil {
		t.Fatal(err)
	}
	var proposal struct {
		Wallpaper WallpaperProposal `json:"wallpaper"`
	}
	if err := json.Unmarshal([]byte(generated), &proposal); err != nil || proposal.Wallpaper.Kind != "generated" || proposal.Wallpaper.URL != "/coddy/sessions/sess_test/assets/generated-abc.png" {
		t.Fatalf("generated proposal %s: %v", generated, err)
	}
	env.EvalScript = true
	if _, err := tool.Execute(context.Background(), `{"path":"wall.png"}`, env); err == nil {
		t.Error("accepted eval call")
	}
	env.EvalScript = false
	env.SubagentDepth = 1
	if _, err := tool.Execute(context.Background(), `{"path":"wall.png"}`, env); err == nil {
		t.Error("accepted child call")
	}
}
