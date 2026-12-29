//go:build cli

package cli

import (
	"testing"

	"github.com/EvilFreelancer/coddy-agent/external/cli/tui"
	views "github.com/EvilFreelancer/coddy-agent/internal/extensionviews"
)

func TestPanelAreaGeometry(t *testing.T) {
	p := consolePanels{mouse: true, frames: []views.Frame{{Key: "a", Revision: 4, Placement: "abovePrompt", View: &views.Node{Type: "button", Label: "Go"}}, {Key: "b", Revision: 5, Placement: "abovePrompt", View: &views.Node{Type: "button", Label: "Next"}}}}
	area := panelArea{p: &p, position: "above"}
	area.Render(30)
	h := area.panelHits()
	if len(h) != 4 || h[0].index != -1 || h[1].index != -1 || h[2].index != 0 || h[3].index != 0 || h[3].y != 1 {
		t.Fatalf("hits: %+v", h)
	}
	p.mouse = false
	area.Render(30)
	if len(area.panelHits()) != 0 {
		t.Fatal(area.panelHits())
	}
}

func TestPanelAreaSidebarGeometry(t *testing.T) {
	p := consolePanels{mouse: true, frames: []views.Frame{{Key: "a", Placement: "right", View: &views.Node{Type: "button", Label: "Go"}}}}
	area := panelArea{p: &p, position: "side", chat: &tui.Container{}}
	area.Render(120)
	h := area.panelHits()
	if len(h) != 2 || h[0].x != 80 || h[1].x != 80 {
		t.Fatalf("hits: %+v", h)
	}
}

func TestPanelAreaCache(t *testing.T) {
	p := consolePanels{mouse: true, frames: []views.Frame{{Key: "desk/main", Revision: 1, Placement: "right", View: &views.Node{Type: "button", Label: "Open"}}}}
	chat := &tui.Container{}
	area := panelArea{p: &p, position: "side", chat: chat}
	first := area.Render(120)
	if &area.Render(120)[0] != &first[0] {
		t.Fatal("stable panel was rebuilt")
	}
	p.focusPanel("desk/main", false)
	if &area.Render(120)[0] == &first[0] {
		t.Fatal("focus change missed")
	}
	chat.AddChild(tui.NewText("chat\nline", 0, 0, nil))
	if len(area.Render(120)) != 2 {
		t.Fatal("missed chat change")
	}
	p.focusPanel("desk/main", true)
	area.Render(120)
	if len(area.panelHits()) != 0 {
		t.Fatal("hidden click targets")
	}
	p.focusPanel("desk/main", false)
	area.Render(120)
	if len(area.panelHits()) != 2 {
		t.Fatal("missing targets")
	}
	area.Invalidate()
	if len(area.panelHits()) != 0 {
		t.Fatal("invalidated targets retained")
	}
}
