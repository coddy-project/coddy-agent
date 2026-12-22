package agent

import (
	"errors"

	"image/color"
	"path/filepath"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/acp"
	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/llm"
	"github.com/EvilFreelancer/coddy-agent/internal/session"
	"github.com/EvilFreelancer/coddy-agent/internal/tools"
)

func TestWallpaperGeneratedSessionOwnership(t *testing.T) {
	st := &session.State{ID: "sess_test", SessionDir: t.TempDir()}
	a := &Agent{state: st}
	parts, err := a.saveGeneratedImages([]llm.GeneratedImage{{MIMEType: "image/png", Data: testPNG(2, 2, color.Black)}})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := a.generatedWallpaper(parts[0].Name); err == nil {
		t.Fatal("unreferenced asset accepted")
	}
	st.AddMessage(llm.Message{Role: llm.RoleAssistant, ImageParts: parts})
	name, data, err := a.generatedWallpaper(parts[0].Name)
	if err != nil || name != filepath.Base(parts[0].FilePath) || len(data) == 0 {
		t.Fatalf("resolve: %s %v", name, err)
	}
	other := &Agent{state: &session.State{ID: "sess_other", SessionDir: t.TempDir()}}
	if _, _, err := other.generatedWallpaper(name); err == nil {
		t.Fatal("other session's image accepted")
	}
}

type wallpaperRecordingSender struct {
	resumePermissionSender
	updates []acp.ToolCallStatusUpdate
}

func (s *wallpaperRecordingSender) SendSessionUpdate(_ string, value interface{}) error {
	if u, ok := value.(acp.ToolCallStatusUpdate); ok {
		s.updates = append(s.updates, u)
	}
	return nil
}

func TestWallpaperLiveUpdateRequiresRealSuccessfulCall(t *testing.T) {
	sender := &wallpaperRecordingSender{}
	st := &session.State{ID: "sess_test"}
	a := NewAgent(&config.Config{}, st, sender, nil)
	tc := llm.ToolCall{ID: "call", Name: "wallpaper_set"}
	result := `{"wallpaper":{"kind":"artifact","name":"wall.png","id":"abc","url":"/coddy/sessions/sess_test/artifacts/abc/preview"}}`
	check := func(want bool) {
		t.Helper()
		u := sender.updates[len(sender.updates)-1]
		coddy, _ := u.Meta["coddy"].(map[string]interface{})
		_, found := coddy["wallpaper"]
		if found != want {
			t.Fatalf("metadata = %#v, want proposal %t", u.Meta, want)
		}
	}
	a.finishToolCall("", st.ID, tc, result, nil, "completed")
	check(false)
	a.callWallpaper = &tools.WallpaperProposal{Kind: "artifact", Name: "wall.png", ID: "abc", URL: "/coddy/sessions/sess_test/artifacts/abc/preview"}
	a.finishToolCall("", st.ID, tc, result, errors.New("failed"), "failed")
	check(false)
	a.callWallpaper = &tools.WallpaperProposal{Kind: "artifact", Name: "wall.png", ID: "abc", URL: "/coddy/sessions/sess_test/artifacts/abc/preview"}
	a.finishToolCall("", st.ID, tc, result, nil, "completed")
	check(true)
	a.finishToolCall("", st.ID, tc, result, nil, "completed")
	check(false)
}
