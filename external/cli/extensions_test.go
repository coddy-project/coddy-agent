//go:build cli

package cli

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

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
	a.startResumeWorker("sampleA", "sampleB", false)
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

func TestPanelDrawComposition(t *testing.T) {
	for _, tc := range []struct {
		name     string
		commands []views.Draw
		want     string
	}{
		{"ascending", []views.Draw{{X: 0, Text: "abc"}, {X: 5, Text: "XY"}}, "abc  XY"},
		{"descending", []views.Draw{{X: 5, Text: "XY"}, {X: 0, Text: "abc"}}, "abc  XY"},
		{"overlap", []views.Draw{{Text: "abcdef"}, {X: 2, Text: "XY"}}, "abXYef"},
		{"wide suffix", []views.Draw{{Text: "a界z"}, {Text: "b"}}, "b界z"},
		{"wide left half", []views.Draw{{Text: "a界z"}, {X: 1, Text: "b"}}, "ab z"},
		{"wide right half", []views.Draw{{Text: "a界z"}, {X: 2, Text: "b"}}, "a bz"},
		{"wide replacement", []views.Draw{{Text: "abcdef"}, {X: 1, Text: "界"}}, "a界def"},
		{"empty", []views.Draw{{Text: "abc"}, {X: 1, Text: ""}}, "abc"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			index, focus := 0, -1
			got := nodeLines(views.Node{Type: "draw", Height: 1, Commands: tc.commands}, -1, &index, 0, &focus)
			if len(got) != 1 || strings.ReplaceAll(got[0], "\x1b[0m", "") != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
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

type reconnectingPanelService struct {
	resumePanelBackend
	sent chan string
}

func (s reconnectingPanelService) PortableViews(_ context.Context, session, token string, _, _ int, in *views.Input, closing bool) ([]views.Frame, string, error) {
	if closing {
		return nil, "", nil
	}
	if in != nil {
		s.sent <- token + " " + in.Value
		in.Handled = true
	}
	if token == "lease1" {
		return nil, "", errors.New("view expired")
	}
	if token == "" {
		token = <-s.sent
	}
	return []views.Frame{{Key: "tasks/main", Command: "demo", Title: "Tasks", Revision: 1, View: &views.Node{Type: "input", Action: "reply", Label: token}}}, token, nil
}

func TestPanelRejectsPreviousLease(t *testing.T) {
	a := newTestApp(t)
	s := reconnectingPanelService{sent: make(chan string, 4)}
	s.sent <- "lease1"
	s.sent <- "lease2"
	a.mgr = s
	a.sessionID = "sample"
	a.attachedLocal = true
	a.startPanels(t.Context())
	defer a.panelCancel()
	pump := func() {
		select {
		case msg := <-a.updatesCh:
			msg.update.(uiCall)()
		case <-time.After(5 * time.Second):
			t.Fatal("missing update")
		}
	}
	pump()
	if !a.dispatchSlash("/demo") || !a.panelKey("enter") {
		t.Fatal("modal")
	}
	modal := a.modal.(*valuePromptModal)
	if a.panels.current().View.Label != "lease1" {
		t.Fatal("missing initial frame")
	}
	a.pollPanels(nil, false)
	pump()
	a.pollPanels(nil, false)
	pump()
	if a.panels.current().View.Label != "lease2" {
		t.Fatal("missing replacement frame")
	}
	modal.OnDone("original reply", true)
	if len(a.panels.jobs) != 0 || a.modal == nil {
		t.Fatal("old input not recovered")
	}
	// Also simulate an action already in the queue when the service restarted.
	a.closeModal()
	a.panels.jobs <- panelJob{session: "sample", lease: "lease1", input: &views.Input{Value: "queued reply", Key: "tasks/main", Revision: 1}}
	pump()
	if len(s.sent) != 0 || a.modal == nil {
		t.Fatal("queued stale input was sent or lost")
	}
}

type offlinePanelService struct{ resumePanelBackend }

func (s offlinePanelService) PortableViews(_ context.Context, session, token string, _, _ int, in *views.Input, closing bool) ([]views.Frame, string, error) {
	if session == "ok" {
		return []views.Frame{{Key: "good/main", Revision: 1}}, "ok", nil
	}
	return nil, "", errors.New("refresh views")
}

func TestPanelReportsIdenticalErrorsOnSeparateMounts(t *testing.T) {
	a := newTestApp(t)
	a.mgr = offlinePanelService{}
	a.sessionID = "sampleA"
	a.attachedLocal = true
	a.startPanels(t.Context())
	defer a.panelCancel()
	a.sessionID = "sampleB"
	a.pollPanels(nil, true)
	a.sessionID = "ok"
	a.pollPanels(nil, true)
	for n := 1; n <= 3; n++ {
		select {
		case msg := <-a.updatesCh:
			msg.update.(uiCall)()
			if len(a.panels.frames) > 0 {
				if n != 3 {
					t.Errorf("expected 2 error updates then OK, got %d error updates", n-1)
				}
				return
			}
		case <-time.After(5 * time.Second):
			t.Fatal("missing update")
		}
	}
}

func TestPanelFocusWithoutCommands(t *testing.T) {
	a := newTestApp(t)
	a.sessionID = "sample"
	p := &a.panels
	p.jobs = make(chan panelJob, 2)
	for _, key := range []string{"demo/one", "demo/two"} {
		p.frames = append(p.frames, views.Frame{Key: key, Placement: "right", Revision: 1, View: &views.Node{Type: "button", Action: "go", Label: key}})
	}
	for _, key := range []string{"demo/two", "demo/one"} {
		if !a.dispatchSlash("/extensions focus "+key) || !p.focus || p.current() == nil || p.current().Key != key {
			t.Fatal("cannot focus", key)
		}
		if !a.panelKey("enter") || len(p.jobs) != 1 || (<-p.jobs).input.Key != key {
			t.Fatal("wrong action", key)
		}
	}
}

func TestPanelDraftRequiresConfirmation(t *testing.T) {
	for _, accept := range []bool{false, true} {
		a := newTestApp(t)
		a.mgr = draftPanelService{accept: accept}
		a.sessionID = "sample"
		a.attachedLocal = true
		a.startPanels(t.Context())
		pump := func() {
			select {
			case msg := <-a.updatesCh:
				msg.update.(uiCall)()
			case <-time.After(5 * time.Second):
				t.Fatal("no panel update")
			}
		}
		pump()
		if !a.dispatchSlash("/demo") || !a.panelKey("enter") {
			t.Fatal("missing form")
		}
		a.modal.(*valuePromptModal).OnDone("yes", true)
		if a.editor.Text() != "" {
			t.Fatal("draft inserted before confirmation")
		}
		pump()
		a.panelCancel()
		if accept != strings.Contains(a.editor.Text(), "yes") || (a.modal != nil) == accept {
			t.Fatal("wrong confirmation handling", accept, a.editor.Text())
		}
	}
}

type draftPanelService struct {
	resumePanelBackend
	accept bool
}

func (s draftPanelService) PortableViews(_ context.Context, _, _ string, _, _ int, in *views.Input, _ bool) ([]views.Frame, string, error) {
	if in != nil {
		in.Handled = s.accept
	}
	return []views.Frame{{Key: "tasks/main", Command: "demo", Title: "Tasks", Revision: 1, View: &views.Node{Type: "input", Action: "reply", Label: "Task", Draft: true}}}, "lease", nil
}
