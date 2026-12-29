//go:build cli

package cli

import (
	"testing"

	views "github.com/EvilFreelancer/coddy-agent/internal/extensionviews"
)

func TestPanelGeometryRowsAndClipping(t *testing.T) {
	p := consolePanels{}
	f := views.Frame{Key: "demo", Revision: 7, View: &views.Node{Type: "row", Children: []views.Node{{Type: "button", Label: "界", Action: "a"}, {Type: "button", Label: "second", Action: "b"}}}}
	var hits []panelHit
	p.renderPanel(f, 9, 12, &hits)
	if len(hits) != 3 || hits[0].index != -1 || hits[1].index != 0 || hits[1].x != 0 || hits[1].w != 4 || hits[2].index != 1 || hits[2].x != 6 || hits[2].w != 2 {
		t.Fatalf("hits: %+v", hits)
	}
}

func TestPanelGeometryCropDraw(t *testing.T) {
	p := consolePanels{active: "demo", focus: true}
	f := views.Frame{Key: "demo", Revision: 3, View: &views.Node{Type: "draw", Height: 24, Regions: []views.Region{{ID: "open", Rect: [4]int{1, 18, 4, 2}}}}}
	var hits []panelHit
	p.renderPanel(f, 20, 12, &hits)
	if len(hits) != 3 || !hits[1].draw || hits[1].index != 0 || hits[1].originY >= 0 || hits[1].y < 0 || hits[2].y+hits[2].h > 12 || hits[1].x-hits[1].originX != 1 || hits[2].x-hits[2].originX != 1 {
		t.Fatalf("hits: %+v", hits)
	}
}
