//go:build cli

package cli

import (
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/EvilFreelancer/coddy-agent/external/cli/tui"
	views "github.com/EvilFreelancer/coddy-agent/internal/extensionviews"
)

const layoutUsage = "/extensions chat|editor|full|popup <id/panel> [x y width height] · /extensions mouse on|off · Ctrl+G restore"

// A layout is a local choice, never an instruction from a guest. The digest
// and lease prevent a replacement package or service inheriting that choice.
type panelLayout struct {
	mode, digest  string
	rect          [4]int
	field         *tui.Editor
	fieldRevision uint64
	fieldAction   views.Action
}

func (p *consolePanels) detached(key string) bool {
	return p.mode != "" && (p.active == key || p.mode != "popup")
}

func (p *consolePanels) restore() {
	p.mouse = false
	p.leaveLayout()
}

func (p *consolePanels) syncScreen() {
	if p.desktop != nil {
		p.desktop.app.screen.SetPanelScreen(p.mouse || p.mode != "", p.mouse)
	}
}

func (p *consolePanels) leaveLayout() {
	p.panelLayout = panelLayout{}
	p.focus = false
	p.syncScreen()
}

func (a *App) updatePanelLayout(frames []views.Frame, lease string) {
	p := &a.panels
	oldLease := p.lease
	p.lease, p.frames = lease, frames
	f := p.current()
	if len(frames) == 0 || oldLease != lease || p.mode != "" && (f == nil || f.Digest != p.digest || f.Error != "" || f.View == nil) {
		a.recoverField()
		p.restore()
	} else if p.field != nil && (f == nil || f.Revision != p.fieldRevision) {
		a.recoverField()
	}
}

func (a *App) recoverField() {
	p := &a.panels
	if p.field != nil {
		text := p.field.PendingText()
		p.field = nil
		if text != "" {
			a.recoverPanelInput(a.sessionID, text)
		}
	}
}

func (a *App) layoutCommand(args []string) bool {
	if len(args) < 2 {
		return false
	}
	p := &a.panels
	mode := args[1]
	switch mode {
	case "restore":
		p.restore()
		a.refreshPanelSize()
		return true
	case "mouse":
		if len(args) != 3 || (args[2] != "on" && args[2] != "off") {
			a.appendStatus(roleWarning, layoutUsage)
			return true
		}
		if args[2] == "on" && len(p.frames) == 0 {
			a.appendStatus(roleWarning, "No extension panels available")
			return true
		}
		p.mouse = args[2] == "on"
		p.syncScreen()
		return true
	case "chat", "editor", "full", "popup":
	default:
		return false
	}
	var rect [4]int
	if mode == "popup" && len(args) == 7 {
		for i, s := range args[3:] {
			n, err := strconv.ParseUint(s, 10, 16)
			if err != nil {
				a.appendStatus(roleWarning, layoutUsage)
				return true
			}
			rect[i] = int(n)
		}
		if rect[2] < 12 || rect[3] < 5 {
			a.appendStatus(roleWarning, "Minimum window size: 12 x 5")
			return true
		}
	} else if len(args) != 3 {
		a.appendStatus(roleWarning, layoutUsage)
		return true
	}
	for _, f := range p.frames {
		if f.Key == args[2] && f.Offer == nil && f.View != nil && f.Error == "" {
			p.focusPanel(f.Key, false)
			p.panelLayout = panelLayout{mode: mode, digest: f.Digest, rect: rect}
			p.syncScreen()
			a.refreshPanelSize()
			return true
		}
	}
	a.appendStatus(roleWarning, "Extension panel unavailable")
	return true
}

func (a *App) focusView(f views.Frame, hide bool) {
	p := &a.panels
	p.leaveLayout()
	p.focusPanel(f.Key, hide)
	if !hide && f.Placement == "overlay" && f.View != nil && f.Error == "" {
		p.panelLayout = panelLayout{mode: "popup", digest: f.Digest}
		p.syncScreen()
		a.refreshPanelSize()
	}
}

func (a *App) panelField() *tui.Editor {
	p := &a.panels
	if !p.focus || (p.mode != "editor" && p.mode != "full") {
		return nil
	}
	f := p.current()
	if f == nil {
		return nil
	}
	var choices []viewControl
	controls(f.View, "", &choices)
	if p.selected >= len(choices) || choices[p.selected].prompt == "" {
		return nil
	}
	choice := choices[p.selected]
	if p.field != nil {
		return p.field
	}
	field := tui.NewEditor(a.term, tui.EditorTheme{BorderColor: a.theme.FgFn(roleAccent)}, 0)
	field.SetFocused(true)
	p.field, p.fieldRevision, p.fieldAction = field, f.Revision, choice.action
	field.OnSubmit = func(text string) {
		if text == "" {
			return
		}
		current := p.current()
		if p.field != field || current == nil || current.Revision != p.fieldRevision || p.fieldAction != choice.action || a.switching {
			a.recoverPanelInput(a.sessionID, text)
			return
		}
		in := &views.Input{Key: current.Key, Revision: current.Revision, Action: choice.action, Value: text}
		if choice.draft {
			in.DraftPrefix = "Reply (" + current.Title + ") " + choice.prompt + ": "
		}
		a.pollPanels(in, false)
	}
	return field
}

func (a *App) refreshPanelSize() {
	if a.panelCancel != nil {
		a.pollPanels(nil, false)
	}
}

func (a *App) layoutKey(data []byte) bool {
	p := &a.panels
	if strings.HasPrefix(string(data), "\x1b[<") {
		if p.mouse && a.modal == nil {
			a.panelMouse(data)
		}
		return true
	}
	if !p.mouse && !p.focus && p.mode == "" {
		return false
	}
	k, ok := tui.ParseKey(data)
	key := ""
	if ok {
		key = k.String()
	}
	if key == "ctrl+g" {
		a.recoverField()
		p.restore()
		a.refreshPanelSize()
		return true
	}
	if a.modal != nil {
		return false
	}
	if p.mode == "" {
		return false
	}
	if key == "f6" && p.mode == "chat" {
		p.focus = !p.focus
		return true
	}
	if !p.focus {
		return false
	}
	if key == "escape" || key == "ctrl+c" {
		a.recoverField()
		p.leaveLayout()
		a.refreshPanelSize()
		return true
	}
	if field := a.panelField(); field != nil {
		if key != "tab" && key != "shift+tab" {
			field.HandleInput(data)
			return true
		}
		if !field.IsEmpty() {
			return true
		}
		p.field = nil
	}
	// An unrecognized escape sequence or multi-codepoint IME commit must
	// never fall through into the hidden native editor.
	return !ok && (!utf8.Valid(data) || utf8.RuneCount(data) != 1)
}
