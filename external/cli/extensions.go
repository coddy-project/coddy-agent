//go:build cli

package cli

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/EvilFreelancer/coddy-agent/external/cli/tui"
	"github.com/EvilFreelancer/coddy-agent/internal/extensions"
	views "github.com/EvilFreelancer/coddy-agent/internal/extensionviews"
)

type panelJob struct {
	session, cwd  string
	width, height int
	input         *views.Input
	reload        bool
}

type consolePanels struct {
	frames   []views.Frame
	active   string
	selected int
	focus    bool
	jobs     chan panelJob
	hidden   map[string]bool
}

func (a *App) startPanels(ctx context.Context) {
	home := a.config().Paths.Home
	if home == "" {
		return
	}
	ctx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	a.panelCancel = func() { cancel(); <-done }
	jobs := make(chan panelJob, 16)
	a.panels.jobs = jobs
	go func() {
		defer close(done)
		var h *views.Host
		defer func() {
			if h != nil {
				h.Close()
			}
		}()
		var prev panelJob
		var previous []views.Frame
		var lastErr string
		for {
			select {
			case <-ctx.Done():
				return
			case <-a.closed:
				return
			case j := <-jobs:
				if h == nil || j.session != prev.session || j.cwd != prev.cwd || j.reload {
					if h != nil {
						h.Close()
					}
					h = views.New(home, j.session, j.cwd, "cli")
					previous = nil
				}
				prev = j
				frames, err := h.Step(ctx, j.width, j.height, j.input)
				problem := ""
				if err != nil {
					problem = tui.StripTerminalSequences(err.Error())
				}
				if lastErr == problem && slices.EqualFunc(frames, previous, func(l, r views.Frame) bool { return l.Key == r.Key && l.Revision == r.Revision }) {
					continue
				}
				previous = frames
				lastErr = problem
				select {
				case <-ctx.Done():
					return
				case <-a.closed:
					return
				case a.updatesCh <- updateMsg{update: uiCall(func() {
					if j.session != a.sessionID {
						return
					}
					a.panels.frames = frames
					if current := a.panels.current(); current != nil {
						var available []viewControl
						controls(current.View, "", &available)
						if a.panels.selected >= len(available) {
							a.panels.selected = 0
						}
					} else {
						a.panels.focus = false
					}
					if problem != "" {
						a.appendStatus(roleError, problem)
					}
					a.editor.RefreshAutocomplete()
				})}:
				}
			}
		}
	}()
	a.pollPanels(nil, false)
}

// Only forward remote telemetry already delivered to this console.
func (a *App) remoteViewEvent(kind string, data map[string]any) {
	if a.panels.jobs != nil && a.serviceBacked() {
		views.Publish(a.config().Paths.Home, a.sessionID, kind, data)
	}
}

func (a *App) pollPanels(input *views.Input, reload bool) {
	if a.panels.jobs == nil || a.sessionID == "" {
		return
	}
	cwd := a.headerCWD
	if a.remoteURL != "" {
		cwd = ""
	}
	height := min(16, max(2, a.term.Rows()-12))
	if a.term.Columns() < 100 {
		height = min(8, height)
	}
	job := panelJob{a.sessionID, cwd, a.term.Columns(), height, input, reload}
	select {
	case a.panels.jobs <- job:
	default:
		if input != nil {
			a.appendStatus(roleWarning, "Extension busy")
		}
	}
}

func (a *App) panelCommand(fields []string) bool {
	cmd := strings.TrimPrefix(fields[0], "/")
	if cmd == "extensions" {
		if len(fields) == 2 && fields[1] == "dismiss" {
			for _, frame := range a.panels.frames {
				if frame.Offer != nil {
					a.pollPanels(&views.Input{Key: frame.Key, Revision: frame.Revision, Action: views.Action{ID: "dismiss"}}, false)
				}
			}
			return true
		}
		if len(fields) == 2 && fields[1] == "reload" {
			a.panels.frames = nil
			a.pollPanels(nil, true)
			return true
		}
		home := a.config().Paths.Home
		if home == "" {
			return true
		}
		a.workers.Add(1)
		go func() {
			defer a.workers.Done()
			s := extensions.NewStore(home)
			rows, err := s.List()
			var lines []string
			prefs, e := s.ViewPreferences()
			if err == nil {
				err = e
			}
			for _, entry := range rows {
				if entry.Views == nil || !entry.Enabled {
					continue
				}
				target := func(t extensions.ViewTarget) {
					key := entry.ID + "/" + t.ID
					if len(fields) == 4 && fields[1] == key {
						var set *bool
						switch fields[3] {
						case "on", "off":
							v := fields[3] == "on"
							set = &v
						case "reset":
						default:
							return
						}
						err = s.SetViewPreference(entry.ID, entry.SHA256, t.ID, fields[2], set)
						prefs, _ = s.ViewPreferences()
					}
					lines = append(lines, fmt.Sprintf("%s  cli=%t  web=%t", key, prefs.Visible(entry.ID, t, "cli"), prefs.Visible(entry.ID, t, "web")))
				}
				for _, p := range entry.Views.Panels {
					target(p.ViewTarget)
				}
				for _, r := range entry.Views.Recommendations {
					target(r.ViewTarget)
				}
			}
			a.postUI(func() {
				if err != nil {
					a.appendStatus(roleError, tui.StripTerminalSequences(err.Error()))
					return
				}
				a.appendStatus(roleDim, "/extensions <id/panel> cli|web on|off|reset · /extensions reload")
				for _, line := range lines {
					a.appendStatus(roleDim, line)
				}
				a.pollPanels(nil, false)
			})
		}()
		return true
	}
	for _, f := range a.panels.frames {
		if f.Command == "" || cmd != f.Command && cmd != strings.Split(f.Key, "/")[0]+":"+f.Command {
			continue
		}
		if cmd == f.Command && slices.ContainsFunc(a.slashServer, func(s tui.AutocompleteItem) bool { return s.Value == cmd }) {
			return false
		}
		p := &a.panels
		p.active = f.Key
		p.selected = 0
		p.focus = true
		if p.hidden == nil {
			p.hidden = map[string]bool{}
		}
		p.hidden[f.Key] = len(fields) > 1 && fields[1] == "close"
		if p.hidden[f.Key] {
			p.focus = false
		}
		return true
	}
	return false
}
func (p *consolePanels) current() *views.Frame {
	for i, f := range p.frames {
		if f.Key == p.active && !p.hidden[f.Key] {
			return &p.frames[i]
		}
	}
	return nil
}

type viewControl struct {
	action           views.Action
	prompt, shortcut string
	draft            bool
}

func controls(n *views.Node, row string, out *[]viewControl) {
	if n == nil {
		return
	}
	if row == "" && n.Key != "" {
		row = n.Key
	}
	if n.Type == "button" || n.Type == "input" {
		c := viewControl{action: views.Action{ID: n.Action, RowKey: row}}
		if n.Type == "input" {
			c.prompt = n.Label
			c.draft = n.Draft
		}
		*out = append(*out, c)
	}
	for _, r := range n.Regions {
		*out = append(*out, viewControl{shortcut: r.Key, action: views.Action{ID: r.ID, RowKey: row}})
	}
	for i := range n.Children {
		controls(&n.Children[i], row, out)
	}
}
func listStart(n *views.Node) int {
	if n != nil {
		if n.Type == "list" {
			return n.Start
		}
		for i := range n.Children {
			if s := listStart(&n.Children[i]); s >= 0 {
				return s
			}
		}
	}
	return -1
}
func (a *App) panelKey(key string) bool {
	p := &a.panels
	f := p.current()
	if !p.focus || f == nil {
		return false
	}
	var choices []viewControl
	controls(f.View, "", &choices)
	in := &views.Input{Key: f.Key, Revision: f.Revision}
	switch key {
	case "escape":
		p.focus = false
	case "tab", "down", "right":
		p.selected = (p.selected + 1) % max(1, len(choices))
	case "shift+tab", "up", "left":
		p.selected = (p.selected + max(1, len(choices)) - 1) % max(1, len(choices))
	case "pgdown", "pagedown", "pgup", "pageup":
		start := listStart(f.View)
		if start < 0 {
			return true
		}
		delta := min(16, max(2, a.term.Rows()-12))
		if a.term.Columns() < 100 {
			delta = min(delta, 8)
		}
		if strings.HasSuffix(key, "up") {
			delta = -delta
		}
		in.ID = "$scroll"
		in.Start = max(0, start+delta)
		a.pollPanels(in, false)
	case "enter":
		if p.selected >= len(choices) {
			return true
		}
		c := choices[p.selected]
		if c.prompt != "" {
			p.focus = false
			session := a.sessionID
			modal := newValuePromptModal(a.theme, f.Title, c.prompt, "", a.screen.RequestRender)
			modal.OnDone = func(text string, ok bool) {
				a.closeModal()
				if !ok || session != a.sessionID || strings.TrimSpace(text) == "" {
					return
				}
				if frame := p.current(); frame == nil || frame.Revision != f.Revision || frame.Key != f.Key {
					return
				}
				in.Action = c.action
				in.Value = text
				a.pollPanels(in, false)
				if c.draft {
					a.editor.InsertPaste("Reply (" + f.Title + ") " + c.prompt + ": " + text)
				}
			}
			a.openModal(modal)
			return true
		}
		in.Action = c.action
		a.pollPanels(in, false)
	case "ctrl+c":
		p.focus = false
		return false
	default:
		for i, c := range choices {
			if c.shortcut != "" && c.shortcut == key {
				p.selected = i
				in.Action = c.action
				a.pollPanels(in, false)
				break
			}
		}
	}
	return true
}

func nodeLines(n views.Node, width int, selected int, index *int) []string {
	mark := func() string {
		yes := *index == selected
		*index++
		if yes {
			return "> "
		}
		return ""
	}
	switch n.Type {
	case "button", "input":
		return []string{mark() + "[" + n.Label + "]"}
	case "progress":
		count := min(12, max(0, int(n.Value*12/100)))
		return []string{fmt.Sprintf("%s%s %.0f%%", strings.Repeat("█", count), strings.Repeat("░", 12-count), n.Value)}
	case "sparkline":
		var s strings.Builder
		for _, v := range n.Values {
			s.WriteRune([]rune("▁▂▃▄▅▆▇█")[min(7, max(0, int(v*7/100)))])
		}
		return []string{s.String()}
	case "draw":
		lines := make([]string, n.Height)
		for _, c := range n.Commands {
			line := lines[c.Y]
			lines[c.Y] = tui.TruncateToWidthPad(line, c.X, "") + c.Text
		}
		for _, r := range n.Regions {
			if m := mark(); m != "" {
				lines[r.Rect[1]] = m + lines[r.Rect[1]]
			}
		}
		return lines
	case "row", "column", "box", "list":
		var out []string
		for _, c := range n.Children {
			out = append(out, nodeLines(c, width, selected, index)...)
		}
		if n.Type == "row" {
			return []string{strings.Join(out, "  ")}
		}
		return out
	}
	return strings.Split(n.Text, "\n")
}
func (p *consolePanels) lines(f views.Frame, width int) []string {
	if f.Error != "" {
		return []string{tui.TruncateToWidth(f.Title+" · "+f.Error, width, "…")}
	}
	if f.Offer != nil {
		action := f.Offer.Action
		hint := "Install " + action.Target + " in Extensions"
		for _, target := range p.frames {
			if strings.HasPrefix(target.Key, action.Target+"/") && target.Command == action.Command {
				hint = "/" + action.Target + ":" + action.Command
			}
		}
		return []string{tui.TruncateToWidth(f.Title+" · "+f.Offer.Description, width, "…"), tui.TruncateToWidth(hint+" · /extensions dismiss", width, "…")}
	}
	if f.View == nil {
		return nil
	}
	selected, index := -1, 0
	if p.focus && p.active == f.Key {
		selected = p.selected
	}
	lines := nodeLines(*f.View, width, selected, &index)
	if f.Command != "" && f.Placement != "abovePrompt" {
		title := "/" + f.Command + " · " + f.Title
		if selected >= 0 {
			title = "▸ " + title + "  Esc"
		}
		lines = append([]string{title}, lines...)
	}
	for i, line := range lines {
		lines[i] = tui.TruncateToWidth(line, width, "…")
	}
	return lines
}

// Keep the last control row accessible below long previews.
func fitPanel(body []string, limit int) []string {
	if len(body) <= limit {
		return body
	}
	return append(body[:limit-2], "…", body[len(body)-1])
}

// panelArea leaves the transcript's own cache untouched. Rendered panels are
// composed on the UI goroutine from immutable snapshots.
type panelArea struct {
	p        *consolePanels
	chat     *tui.Container
	position string
}

func (c *panelArea) Invalidate() {
	if c.chat != nil {
		c.chat.Invalidate()
	}
}
func (c *panelArea) Render(width int) []string {
	var lines []string
	var side *views.Frame
	p := c.p
	// Keep room for the editor on narrow terminals with several extensions.
	var activeSide string
	for _, f := range p.frames {
		if !p.hidden[f.Key] && (f.Placement == "left" || f.Placement == "right") && (activeSide == "" || p.active == f.Key) {
			activeSide = f.Key
		}
	}
	for i, f := range p.frames {
		if p.hidden[f.Key] {
			continue
		}
		pos := "above"
		switch f.Placement {
		case "left", "right":
			if activeSide != f.Key {
				continue
			}
			if width >= 100 {
				pos = "side"
			}
		case "footer", "belowPrompt":
			pos = "below"
		}
		if pos != c.position {
			continue
		}
		if pos == "side" {
			side = &p.frames[i]
			continue
		}
		lines = append(lines, fitPanel(p.lines(f, width), 12)...)
	}
	if c.chat == nil {
		return lines
	}
	if side == nil {
		return c.chat.Render(width)
	}
	sw := min(width/3, 48)
	cw := width - sw - 3
	chat := c.chat.Render(cw)
	sidebar := p.lines(*side, sw)
	sidebar = fitPanel(sidebar, 20)
	count := max(len(chat), len(sidebar))
	out := make([]string, count)
	for i := range count {
		l, r := "", ""
		if i < len(chat) {
			l = chat[i]
		}
		if j := i - count + len(sidebar); j >= 0 {
			r = sidebar[j]
		}
		if side.Placement == "left" {
			out[i] = tui.TruncateToWidthPad(r, sw, "") + " │ " + l
		} else {
			out[i] = tui.TruncateToWidthPad(l, cw, "") + " │ " + r
		}
	}
	return out
}
