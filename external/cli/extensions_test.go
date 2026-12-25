//go:build cli

package cli

import (
	"strings"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/external/cli/tui"
	views "github.com/EvilFreelancer/coddy-agent/internal/extensionviews"
)

func TestPortableViewConsole(t *testing.T) {
	a := newTestApp(t)
	a.panels.jobs = make(chan panelJob, 2)
	a.sessionID = "sample"
	a.panels.frames = []views.Frame{{Key: "demo/main", Title: "Panel", Placement: "right", Command: "demo", Revision: 9, View: &views.Node{Type: "button", Action: "choose", Label: "Choose"}}}
	if !a.dispatchSlash("/demo") || !a.panels.focus {
		t.Fatal("command not handled")
	}
	for _, width := range []int{120, 60, 120} {
		lines := a.screen.Root.Render(width)
		if !strings.Contains(strings.Join(lines, "\n"), "> [Choose]") {
			t.Fatal(lines)
		}
		for _, l := range lines {
			if tui.VisibleWidth(l) > width {
				t.Fatal(l)
			}
		}
	}
	if !a.panelKey("enter") {
		t.Fatal("input")
	}
	select {
	case j := <-a.panels.jobs:
		if j.input.ID != "choose" || j.input.Revision != 9 {
			t.Fatal(j)
		}
	default:
		t.Fatal("missing input")
	}
	if !a.panelKey("escape") || a.panels.focus {
		t.Fatal("focus")
	}
}
