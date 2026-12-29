//go:build cli

package cli

import (
	"strings"
	"testing"
	"time"

	views "github.com/EvilFreelancer/coddy-agent/internal/extensionviews"
)

func TestPanelLayoutRestoreField(t *testing.T) {
	a := layoutTestApp(t)
	a.dispatchSlash("/extensions editor desk/main")
	a.handlePaste([]byte("recover this"))
	layoutKey(a, "\x07")
	if a.panels.mode != "" || a.modal == nil || !strings.Contains(layoutText(a), "recover this") || a.editor.Text() != "private draft" {
		t.Fatal("reply lost or copied into prompt")
	}
}
func TestPanelLayoutRetiredJob(t *testing.T) {
	a := newTestApp(t)
	s := reconnectingPanelService{sent: make(chan string, 2)}
	s.sent <- "current"
	a.mgr = s
	a.sessionID = "test"
	a.attachedLocal = true
	a.startPanels(t.Context())
	defer a.panelCancel()
	pump := func() {
		select {
		case m := <-a.updatesCh:
			m.update.(uiCall)()
		case <-time.After(5 * time.Second):
			t.Fatal("missing update")
		}
	}
	pump()
	a.panels.reset()
	a.panels.jobs <- panelJob{session: "test", lease: "current", input: &views.Input{Key: "tasks/main", Revision: 1, Value: "do not send"}}
	pump()
	if len(s.sent) != 0 || a.modal == nil {
		t.Fatal("old action executed or text lost")
	}
}
func TestPanelLayoutEncodedShortcut(t *testing.T) {
	a := layoutTestApp(t)
	a.panels.frames[0].View = &views.Node{Type: "draw", Height: 1, Regions: []views.Region{{Key: "A", ID: "choose", Rect: [4]int{0, 0, 1, 1}}}}
	a.dispatchSlash("/desk")
	layoutKey(a, "\x1b[97:65;2u")
	if len(a.panels.jobs) != 1 {
		t.Fatal("Kitty Shift+A missed the region")
	}
}

func TestPanelLayoutPasteOrder(t *testing.T) {
	a := layoutTestApp(t)
	a.dispatchSlash("/extensions full desk/main")
	a.OnTerminalPaste([]byte("do not send"))
	a.OnTerminalInput([]byte("\x07"))
	for range 2 {
		event := <-a.inputCh
		if event.paste {
			a.handlePaste(event.data)
		} else {
			layoutKey(a, string(event.data))
		}
	}
	if a.editor.Text() != "private draft" || a.modal == nil || !strings.Contains(layoutText(a), "do not send") {
		t.Fatal("paste crossed layout boundary")
	}
}

func TestPanelLayoutViewport(t *testing.T) {
	a := layoutTestApp(t)
	a.dispatchSlash("/extensions popup desk/main 2 3 48 10")
	a.pollPanels(nil, false)
	if got := (<-a.panels.jobs).viewport; got != (views.Viewport{Key: "desk/main", Width: 46, Height: 8}) {
		t.Fatal(got)
	}
	a.term.(*bddTerminal).Resize(30, 8)
	a.pollPanels(nil, false)
	if got := (<-a.panels.jobs).viewport; got.Width != 28 || got.Height != 6 {
		t.Fatal(got)
	}
	layoutKey(a, "\x1b")
	a.pollPanels(nil, false)
	if (<-a.panels.jobs).viewport.Key != "" {
		t.Fatal("dimensions retained after close")
	}
}
