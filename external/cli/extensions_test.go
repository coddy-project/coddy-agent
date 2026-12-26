//go:build cli

package cli

import (
	"context"
	"strings"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/external/cli/tui"
	"github.com/EvilFreelancer/coddy-agent/internal/acp"
	"github.com/EvilFreelancer/coddy-agent/internal/bgtask"
	views "github.com/EvilFreelancer/coddy-agent/internal/extensionviews"
	"github.com/EvilFreelancer/coddy-agent/internal/session"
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

type resumePanelBackend struct{ backend }

func (resumePanelBackend) BackgroundTasks(context.Context, string) ([]bgtask.Snapshot, error) {
	return nil, nil
}
func (resumePanelBackend) SessionByID(string) *session.State { return nil }
func (resumePanelBackend) HandleSessionLoad(context.Context, acp.SessionLoadParams) (*acp.SessionLoadResult, error) {
	return nil, nil
}
func (resumePanelBackend) SessionSettings(string) (acp.SessionSettings, error) {
	return acp.SessionSettings{}, nil
}
func (resumePanelBackend) ForgetLiveSession(string)  {}
func (resumePanelBackend) HandleSessionReady(string) {}

func TestPanelResumeInvalidatesFrames(t *testing.T) {
	a := newTestApp(t)
	a.mgr = resumePanelBackend{}
	a.sessionID = "sampleA"
	a.panels.jobs = make(chan panelJob, 2)
	a.panels.frames = []views.Frame{{Key: "tasks/main", Title: "Task from A", Placement: "right", Command: "my-tasks", Revision: 1, View: &views.Node{Type: "input", Action: "reply", Label: "Reply to A"}}}
	a.startResumeWorker("sampleA", "sampleB")
	a.workers.Wait()
	a.adoptSession("sampleB", nil, nil)
	if len(a.panels.frames) != 0 || a.panels.focus || a.panelCommand([]string{"/my-tasks"}) {
		t.Fatal("previous session still has controls")
	}
}

func TestPanelFormCannotCrossMounts(t *testing.T) {
	a := newTestApp(t)
	a.sessionID = "sample"
	p := &a.panels
	p.jobs = make(chan panelJob, 2)
	frame := views.Frame{Key: "tasks/main", Title: "Tasks", Command: "demo", Revision: 1, View: &views.Node{Type: "input", Action: "reply", Label: "Reply"}}
	p.frames = []views.Frame{frame}
	if !a.dispatchSlash("/demo") || !a.panelKey("enter") {
		t.Fatal("missing input")
	}
	modal := a.modal.(*valuePromptModal)
	p.reset()
	p.frames = []views.Frame{frame}
	p.active = frame.Key
	modal.OnDone("retained text", true)
	if len(p.jobs) != 0 || a.modal == nil {
		t.Fatal("reply submitted to a replacement panel or lost")
	}
}

func TestPanelTallDrawingKeepsFocusVisible(t *testing.T) {
	p := consolePanels{active: "demo/main", focus: true}
	frame := views.Frame{Key: p.active, View: &views.Node{Type: "draw", Height: 24,
		Commands: []views.Draw{{Y: 18, Text: "Open"}},
		Regions:  []views.Region{{ID: "open", Rect: [4]int{0, 18, 4, 1}}}}}
	lines := p.lines(frame, 40, views.InlineLines)
	if len(lines) > views.InlineLines || !strings.Contains(strings.Join(lines, "\n"), "> Open") {
		t.Fatal(lines)
	}
}

func TestPanelUnicodeShortcut(t *testing.T) {
	a := newTestApp(t)
	a.sessionID = "sample"
	p := &a.panels
	p.jobs = make(chan panelJob, 1)
	p.active = "demo/main"
	p.focus = true
	p.frames = []views.Frame{{Key: p.active, Revision: 1, View: &views.Node{Type: "draw", Height: 1,
		Regions: []views.Region{{Key: "я", ID: "open", Rect: [4]int{0, 0, 1, 1}}}}}}
	if !a.handleGlobalKey([]byte("я")) || len(p.jobs) != 1 || (<-p.jobs).input.ID != "open" {
		t.Fatal("Cyrillic shortcut was not dispatched")
	}
}
