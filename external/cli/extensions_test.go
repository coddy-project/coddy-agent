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

func TestPanelPagingUsesCurrentWindow(t *testing.T) {
	a := newTestApp(t)
	a.panels.jobs = make(chan panelJob, 2)
	a.sessionID = "sample"
	a.panels.active = "demo/main"
	a.panels.focus = true
	a.panels.frames = []views.Frame{{Key: "demo/main", Revision: 3, Placement: "abovePrompt", View: &views.Node{Type: "list", Start: 12, Count: 100, Children: make([]views.Node, 7)}}}
	for _, tc := range []struct {
		key  string
		want int
	}{{"pagedown", 19}, {"pageup", 5}} {
		if !a.panelKey(tc.key) {
			t.Fatal(tc.key)
		}
		select {
		case j := <-a.panels.jobs:
			if j.input.Start != tc.want {
				t.Fatal(j.input.Start)
			}
		default:
			t.Fatal("no page request")
		}
	}
}

func TestPanelChangedWhileTyping(t *testing.T) {
	a := newTestApp(t)
	a.sessionID = "sample"
	a.panels.jobs = make(chan panelJob, 2)
	a.panels.frames = []views.Frame{{Key: "demo/main", Title: "Tasks", Command: "demo", Revision: 9, View: &views.Node{Type: "input", Action: "reply", Label: "Reply"}}}
	if !a.dispatchSlash("/demo") || !a.panelKey("enter") {
		t.Fatal("missing input")
	}
	modal, ok := a.modal.(*valuePromptModal)
	if !ok {
		t.Fatalf("modal %T", a.modal)
	}
	a.panels.frames = nil
	modal.OnDone("retained text", true)
	recovery, ok := a.modal.(*valuePromptModal)
	if !ok || !strings.Contains(strings.Join(recovery.Render(90), "\n"), "retained text") {
		t.Fatal("reply lost")
	}
	if len(a.panels.jobs) != 0 {
		t.Fatal("stale action sent")
	}
}
