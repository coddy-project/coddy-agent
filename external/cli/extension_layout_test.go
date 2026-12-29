//go:build cli

package cli

import (
	"strings"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/external/cli/tui"
	views "github.com/EvilFreelancer/coddy-agent/internal/extensionviews"
)

func TestConsoleLayoutSlots(t *testing.T) {
	for _, mode := range []string{"chat", "editor", "popup"} {
		t.Run(mode, func(t *testing.T) {
			a := layoutTestApp(t)
			a.dispatchSlash("/extensions " + mode + " desk/main")
			frame := layoutText(a)
			if mode != "popup" && (strings.Contains(frame, "private draft") != (mode != "editor") || strings.Contains(frame, "original conversation") != (mode != "chat")) {
				t.Fatal(frame)
			}
			if a.editor.Text() != "private draft" || strings.Count(frame, "Search") != 1 || !strings.Contains(frame, "desk/main") {
				t.Fatal(frame)
			}
			a.openModal(tui.NewText("trusted permission", 0, 0, nil))
			if frame = layoutText(a); !strings.Contains(frame, "trusted permission") {
				t.Fatal(frame)
			}
			a.closeModal()
			layoutKey(a, "\x1b")
			if frame = layoutText(a); !strings.Contains(frame, "private draft") || !strings.Contains(frame, "original conversation") {
				t.Fatal(frame)
			}
		})
	}
}
func TestConsoleLayoutPopupBounds(t *testing.T) {
	a := layoutTestApp(t)
	a.dispatchSlash("/extensions popup desk/main 2 1 36 7")
	for _, w := range []int{80, 24, 4, 80} {
		lines := a.screen.Root.Render(w)
		for _, line := range lines {
			if tui.VisibleWidth(line) > w {
				t.Fatalf("width %d: %q", w, line)
			}
		}
		if w == 80 && (len(lines) < 8 || !strings.Contains(tui.StripTerminalSequences(lines[1]), "desk/main")) {
			t.Fatal(lines)
		}
	}
}
func TestConsoleLayoutMouse(t *testing.T) {
	a := layoutTestApp(t)
	a.dispatchSlash("/extensions mouse on")
	a.dispatchSlash("/extensions popup desk/main 2 1 36 7")
	layoutText(a)
	layoutKey(a, "\x1b[<0;5;4M")
	select {
	case j := <-a.panels.jobs:
		if j.input == nil || j.input.ID != "open" {
			t.Fatal(j)
		}
	default:
		t.Fatal("mouse click missed the button")
	}
	layoutKey(a, "\x07")
	layoutKey(a, "\x1b[<0;5;4M")
	if len(a.panels.jobs) != 0 || a.editor.Text() != "private draft" {
		t.Fatal("mouse remained active")
	}
}

func TestConsoleLayoutChatFocus(t *testing.T) {
	a := layoutTestApp(t)
	a.dispatchSlash("/extensions chat desk/main")
	layoutKey(a, "\x1b[17~")
	layoutKey(a, "z")
	if a.editor.Text() != "private draftz" || strings.Contains(layoutText(a), "original conversation") {
		t.Fatal("F6 did not return to native prompt")
	}
	layoutKey(a, "\x1b[17~")
	layoutKey(a, "x")
	if !a.panels.focus || a.editor.Text() != "private draftz" {
		t.Fatal("F6 failed to return focus to panel")
	}
}

func TestConsoleLayoutOverlayModal(t *testing.T) {
	a := layoutTestApp(t)
	a.panels.frames[0].Placement = "overlay"
	a.dispatchSlash("/desk")
	layoutKey(a, "\r")
	modal, ok := a.modal.(*valuePromptModal)
	if !ok {
		t.Fatal("missing field")
	}
	modal.OnDone("", false)
	layoutKey(a, "x")
	if a.editor.Text() != "private draft" || !a.panels.focus {
		t.Fatal("input leaked through overlay")
	}
}

func TestConsoleLayoutPackageChange(t *testing.T) {
	a := layoutTestApp(t)
	a.panels.frames[0].Digest = "old"
	a.dispatchSlash("/extensions mouse on")
	a.dispatchSlash("/extensions editor desk/main")
	a.handlePaste([]byte("do not send"))
	replacement := a.panels.frames[0]
	replacement.Digest = "new"
	a.updatePanelLayout([]views.Frame{replacement}, "")
	if a.panels.mouse || a.panels.mode != "" || len(a.panels.jobs) != 0 || a.modal == nil || !strings.Contains(layoutText(a), "do not send") {
		t.Fatal("did not revoke layout and recover field")
	}
}

func TestConsoleLayoutPointerSafety(t *testing.T) {
	a := layoutTestApp(t)
	f := &a.panels.frames[0]
	f.View = &views.Node{Type: "draw", Height: 3, Regions: []views.Region{{ID: "plot", Rect: [4]int{1, 1, 3, 1}}}}
	a.dispatchSlash("/extensions mouse on")
	a.dispatchSlash("/extensions popup desk/main 2 1 36 7")
	layoutText(a)
	layoutKey(a, "\x1b[<0;8;4M")
	select {
	case j := <-a.panels.jobs:
		if j.input.ID != "plot" || j.input.X != 2 || j.input.Y != 1 {
			t.Fatal(j.input)
		}
	default:
		t.Fatal("missed region")
	}
	f.Revision++
	layoutKey(a, "\x1b[<0;8;4M")
	if len(a.panels.jobs) != 0 {
		t.Fatal("stale click accepted")
	}
	f.View = &views.Node{Type: "list", Count: 10, Children: []views.Node{{Type: "text", Text: "first"}, {Type: "text", Text: "second"}}}
	layoutText(a)
	layoutKey(a, "\x1b[<65;6;4M")
	select {
	case j := <-a.panels.jobs:
		if j.input.ID != "$scroll" || j.input.Start != 2 {
			t.Fatal(j.input)
		}
	default:
		t.Fatal("wheel did not page list")
	}
	a.openModal(tui.NewText("Approve?", 0, 0, nil))
	layoutKey(a, "\x1b[<65;6;4M")
	if len(a.panels.jobs) != 0 {
		t.Fatal("click passed through trusted modal")
	}
}

func TestConsoleLayoutOverlayVisibility(t *testing.T) {
	a := layoutTestApp(t)
	a.panels.frames[0].Placement = "overlay"
	if strings.Contains(layoutText(a), "Search") {
		t.Fatal("window opened without explicit focus")
	}
	a.dispatchSlash("/desk")
	if !strings.Contains(layoutText(a), "Search") {
		t.Fatal("missing window")
	}
	layoutKey(a, "\x1b")
	if strings.Contains(layoutText(a), "Search") {
		t.Fatal("closed window remained visible")
	}
}

func TestConsoleLayoutTheme(t *testing.T) {
	a := layoutTestApp(t)
	a.mgr = resumePanelBackend{}
	a.headerCWD = a.config().Paths.CWD
	a.switchTheme("light")
	if frame := layoutText(a); !strings.Contains(frame, "Search") || !strings.Contains(frame, "private draft") {
		t.Fatal(frame)
	}
}
