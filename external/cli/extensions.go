//go:build cli

package cli

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/EvilFreelancer/coddy-agent/external/cli/tui"
	"github.com/EvilFreelancer/coddy-agent/internal/extensions"
	views "github.com/EvilFreelancer/coddy-agent/internal/extensionviews"
)

type panelJob struct {
	session, cwd  string
	width, height int
	input         *views.Input
	generation    uint64
	lease         string
	viewport      views.Viewport
}

type panelHost interface {
	Step(context.Context, int, int, *views.Input) ([]views.Frame, error)
	Close()
}

type panelService interface {
	PortableViews(context.Context, string, string, int, int, *views.Input, bool) ([]views.Frame, string, error)
}

type attachedPanels struct {
	service        panelService
	session, token string
}

func (p *attachedPanels) Step(ctx context.Context, w, height int, in *views.Input) ([]views.Frame, error) {
	frames, token, err := p.service.PortableViews(ctx, p.session, p.token, w, height, in, false)
	if err != nil {
		p.Close()
	} else {
		p.token = token
	}
	return frames, err
}

func (p *attachedPanels) Close() {
	if p.token == "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_, _, _ = p.service.PortableViews(ctx, p.session, p.token, 0, 0, nil, true)
	p.token = ""
}

type consolePanels struct {
	panelLayout
	desktop    *panelDesktop
	mouse      bool
	generation atomic.Uint64
	lease      string
	unsent     map[string][]string
	frames     []views.Frame
	active     string
	selected   int
	focus      bool
	jobs       chan panelJob
	hidden     map[string]bool
	visibility uint64
}

// Revisions are local to a host. Never reuse frames or input across mounts,
// even when a session is reopened before the previous poll reaches the UI.
func (p *consolePanels) reset() {
	p.generation.Add(1)
	if p.field != nil && p.desktop != nil {
		p.queueRecovery(p.desktop.app.sessionID, p.field.PendingText())
	}
	p.restore()
	p.lease = ""
	p.frames = nil
	p.active = ""
	p.focus = false
	p.selected = 0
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
	service, _ := a.mgr.(panelService)
	attached := a.attachedLocal && service != nil
	go func() {
		defer close(done)
		var h panelHost
		var remote *attachedPanels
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
				if j.input != nil && j.generation != a.panels.generation.Load() {
					if j.input.Value != "" {
						select {
						case <-ctx.Done():
							return
						case <-a.closed:
							return
						case a.updatesCh <- updateMsg{update: uiCall(func() { a.recoverPanelInput(j.session, j.input.Value) })}:
						}
					}
					continue
				}
				if h == nil || j.session != prev.session || j.cwd != prev.cwd || j.generation != prev.generation {
					if h != nil {
						h.Close()
					}
					if attached {
						remote = &attachedPanels{service: service, session: j.session}
						h = remote
					} else {
						h = views.New(home, j.session, j.cwd, "cli")
					}
					previous = nil
					lastErr = ""
				}
				prev = j
				// A service restart can reuse the same panel key and revision.
				// Never replay an action queued for the lost connection.
				input := j.input
				if remote != nil && input != nil && (j.lease == "" || j.lease != remote.token) {
					input = nil
				}
				stepCtx := ctx
				if j.viewport.Key != "" {
					stepCtx = views.WithViewport(ctx, j.viewport)
				}
				frames, err := h.Step(stepCtx, j.width, j.height, input)
				lease := ""
				if remote != nil {
					lease = remote.token
				}
				problem := ""
				if err != nil {
					problem = tui.StripTerminalSequences(err.Error())
				}
				hasText := j.input != nil && j.input.Value != ""
				if !hasText && j.lease == lease && lastErr == problem && slices.EqualFunc(frames, previous, func(l, r views.Frame) bool { return l.Key == r.Key && l.Revision == r.Revision }) {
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
					currentMount := j.session == a.sessionID && j.generation == a.panels.generation.Load()
					if hasText {
						if !currentMount || a.switching || input == nil || !input.Handled || err != nil || j.lease != lease {
							a.recoverPanelInput(j.session, j.input.Value)
						} else if input.DraftPrefix != "" {
							a.editor.InsertPaste(input.DraftPrefix + input.Value)
						}
					}
					if !currentMount {
						return
					}
					a.updatePanelLayout(frames, lease)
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
	if a.panels.jobs != nil && a.remoteURL != "" {
		views.Publish(a.config().Paths.Home, a.sessionID, kind, data)
	}
}

// Keep failed replies separate from the conversation. A form may have no
// permission to put text in the composer, and its action may now mean something else.
func (a *App) recoverPanelInput(session, text string) {
	a.panels.queueRecovery(session, text)
	a.showPanelRecovery()
}

func (p *consolePanels) queueRecovery(session, text string) {
	if text == "" {
		return
	}
	if p.unsent == nil {
		p.unsent = make(map[string][]string)
	}
	p.unsent[session] = append(p.unsent[session], text)
}

func (a *App) showPanelRecovery() {
	queue := a.panels.unsent[a.sessionID]
	if len(queue) == 0 || a.modal != nil {
		return
	}
	text := queue[0]
	if len(queue) == 1 {
		delete(a.panels.unsent, a.sessionID)
	} else {
		a.panels.unsent[a.sessionID] = queue[1:]
	}
	modal := newValuePromptModal(a.theme, "Unconfirmed panel reply", "The panel changed or did not confirm the action. Copy your text before closing.", text, a.screen.RequestRender)
	modal.OnDone = func(string, bool) { a.closeModal() }
	a.openModal(modal)
}

func (a *App) pollPanels(input *views.Input, reload bool) {
	if reload {
		a.panels.reset()
	}
	if a.panels.jobs == nil || a.sessionID == "" || (a.switching && input == nil) {
		return
	}
	a.showPanelRecovery()
	cwd := a.headerCWD
	if a.remoteURL != "" {
		cwd = ""
	}
	height := min(16, max(2, a.term.Rows()-12))
	if a.term.Columns() < 100 {
		height = min(8, height)
	}
	job := panelJob{session: a.sessionID, cwd: cwd, width: a.term.Columns(), height: height, input: input, generation: a.panels.generation.Load(), lease: a.panels.lease}
	if a.panels.mode != "" {
		job.viewport = a.panels.viewport(job.width, a.term.Rows())
	}
	select {
	case a.panels.jobs <- job:
	default:
		if input != nil {
			if input.Value != "" {
				a.recoverPanelInput(a.sessionID, input.Value)
			} else {
				a.appendStatus(roleWarning, "Extension busy")
			}
		}
	}
}

func (a *App) panelCommand(fields []string) bool {
	cmd := strings.TrimPrefix(fields[0], "/")
	if cmd == "extensions" {
		if a.layoutCommand(fields) {
			return true
		}
		if len(fields) == 3 && fields[1] == "focus" {
			for _, frame := range a.panels.frames {
				if frame.Key == fields[2] && frame.Offer == nil {
					a.focusView(frame, false)
					return true
				}
			}
			a.appendStatus(roleWarning, "Extension panel unavailable")
			return true
		}
		if len(fields) == 2 && fields[1] == "dismiss" {
			for _, frame := range a.panels.frames {
				if frame.Offer != nil {
					a.pollPanels(&views.Input{Key: frame.Key, Revision: frame.Revision, Action: views.Action{ID: "dismiss"}}, false)
				}
			}
			return true
		}
		if len(fields) == 2 && fields[1] == "reload" {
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
				a.appendStatus(roleDim, "/extensions <id/panel> cli|web on|off|reset · /extensions focus <id/panel> · /extensions reload")
				a.appendStatus(roleDim, layoutUsage)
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
		a.focusView(f, len(fields) > 1 && fields[1] == "close")
		return true
	}
	return false
}

func (p *consolePanels) focusPanel(key string, hide bool) {
	p.active = key
	p.selected = 0
	p.focus = !hide
	if p.hidden == nil {
		p.hidden = map[string]bool{}
	}
	if p.hidden[key] != hide {
		p.visibility++
	}
	p.hidden[key] = hide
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
func listWindow(n *views.Node) *views.Node {
	if n != nil {
		if n.Type == "list" {
			return n
		}
		for i := range n.Children {
			if list := listWindow(&n.Children[i]); list != nil {
				return list
			}
		}
	}
	return nil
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
		list := listWindow(f.View)
		if list == nil || len(list.Children) == 0 {
			return true
		}
		start, delta := list.Start, len(list.Children)
		if strings.HasSuffix(key, "up") {
			delta = -delta
		} else if start+delta >= list.Count {
			return true
		}
		in.ID = "$scroll"
		in.Start = max(0, start+delta)
		a.pollPanels(in, false)
	case "enter":
		if f.Error != "" {
			in.ID = "$retry"
			a.pollPanels(in, false)
			return true
		}
		if p.selected >= len(choices) {
			return true
		}
		c := choices[p.selected]
		if c.prompt != "" {
			p.focus = p.mode != ""
			session, generation, lease := a.sessionID, p.generation.Load(), p.lease
			modal := newValuePromptModal(a.theme, f.Title, c.prompt, "", a.screen.RequestRender)
			modal.OnDone = func(text string, ok bool) {
				a.closeModal()
				if !ok || strings.TrimSpace(text) == "" {
					return
				}
				if frame := p.current(); a.switching || session != a.sessionID || generation != p.generation.Load() || lease != p.lease || frame == nil || frame.Revision != f.Revision || frame.Key != f.Key {
					a.recoverPanelInput(session, text)
					return
				}
				in.Action = c.action
				in.Value = text
				if c.draft {
					in.DraftPrefix = "Reply (" + f.Title + ") " + c.prompt + ": "
				}
				a.pollPanels(in, false)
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

func nodeLines(n views.Node, selected int, index *int, line int, focus *int) []string {
	return nodeLinesHits(n, selected, index, line, focus, nil)
}
func nodeLinesHits(n views.Node, selected int, index *int, line int, focus *int, hits *[]panelHit) []string {
	mark := func() string {
		yes := *index == selected
		*index++
		if yes {
			*focus = line
			return "> "
		}
		return ""
	}
	switch n.Type {
	case "button", "input":
		i := *index
		text := mark() + "[" + n.Label + "]"
		if hits != nil {
			*hits = append(*hits, panelHit{x: 0, y: line, w: tui.VisibleWidth(text), h: 1, index: i})
		}
		return []string{text}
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
			if c.Text == "" {
				continue
			}
			line := lines[c.Y]
			end := c.X + tui.VisibleWidth(c.Text)
			width := tui.VisibleWidth(line)
			suffix := tui.SliceByColumn(line, end, max(0, width-end))
			gap := max(0, width-end-tui.VisibleWidth(suffix))
			lines[c.Y] = tui.TruncateToWidthPad(line, c.X, "") + c.Text + strings.Repeat(" ", gap) + suffix
		}
		firstRegion := *index
		for _, r := range n.Regions {
			i := *index
			if hits != nil {
				for y := r.Rect[1]; y < r.Rect[1]+r.Rect[3]; y++ {
					shift := 0
					selectedRegion := selected - firstRegion
					if selectedRegion >= 0 && selectedRegion < len(n.Regions) && n.Regions[selectedRegion].Rect[1] == y {
						shift = 2
					}
					*hits = append(*hits, panelHit{x: r.Rect[0] + shift, y: line + y, w: r.Rect[2], h: 1, index: i, draw: true, originX: shift, originY: line})
				}
			}
			if m := mark(); m != "" {
				*focus += r.Rect[1]
				lines[r.Rect[1]] = m + lines[r.Rect[1]]
			}
		}
		return lines
	case "row", "column", "box", "list":
		var out []string
		offset := 0
		for _, c := range n.Children {
			before := 0
			if hits != nil {
				before = len(*hits)
			}
			start := len(out)
			part := nodeLinesHits(c, selected, index, line+start, focus, hits)
			if n.Type == "row" && hits != nil {
				positions := make([]int, len(part))
				x := offset
				for j, text := range part {
					positions[j] = x
					x += tui.VisibleWidth(text) + 2
				}
				for k := before; k < len(*hits); k++ {
					h := &(*hits)[k]
					j := h.y - line - start
					if j < 0 || j >= len(positions) {
						continue
					}
					h.x += positions[j]
					h.originX += positions[j]
					h.originY -= start + j
					h.y = line
				}
				for _, text := range part {
					offset += tui.VisibleWidth(text) + 2
				}
			}
			out = append(out, part...)
		}
		if n.Type == "row" {
			if *focus >= line {
				*focus = line
			}
			return []string{strings.Join(out, "  ")}
		}
		return out
	}
	return strings.Split(n.Text, "\n")
}
func (p *consolePanels) lines(f views.Frame, width, limit int) []string {
	return p.renderPanel(f, width, limit, nil)
}
func (p *consolePanels) renderPanel(f views.Frame, width, limit int, hits *[]panelHit) []string {
	if f.Error != "" {
		if hits != nil && width > 0 {
			*hits = append(*hits, panelHit{key: f.Key, revision: f.Revision, w: width, h: 1, index: -1})
		}
		return []string{tui.TruncateToWidth("Enter: retry · "+f.Title+" · "+f.Error, width, "…")}
	}
	if f.Offer != nil {
		if hits != nil && width > 0 {
			*hits = append(*hits, panelHit{key: f.Key, revision: f.Revision, w: width, h: 2, index: -1})
		}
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
	focus := -1
	lines := nodeLinesHits(*f.View, selected, &index, 0, &focus, hits)
	body := len(lines)
	if f.Warning != "" {
		lines = append([]string{f.Warning}, lines...)
	}
	if f.Command != "" && f.Placement != "abovePrompt" {
		title := "/" + f.Command + " · " + f.Title
		if selected >= 0 {
			title = "▸ " + title + "  Esc"
		}
		lines = append([]string{title}, lines...)
	}
	if focus >= 0 {
		focus += len(lines) - body
	}
	if hits != nil {
		*hits = panelClipHits(*hits, f, lines, len(lines)-body, width, limit, focus)
	}
	lines = fitPanel(lines, limit, focus)
	for i, line := range lines {
		lines[i] = tui.TruncateToWidth(line, width, "…")
	}
	return lines
}

// Keep the last control row accessible below long previews.
func fitPanel(body []string, limit, focus int) []string {
	if len(body) <= limit {
		return body
	}
	if focus >= limit-2 && focus < len(body)-1 {
		start := min(focus-limit+3, len(body)-limit+1)
		return append([]string{"…"}, body[start:start+limit-1]...)
	}
	return append(body[:limit-2], "…", body[len(body)-1])
}

// panelArea leaves the transcript's own cache untouched. Rendered panels are
// composed on the UI goroutine from immutable snapshots.
type panelArea struct {
	p        *consolePanels
	chat     *tui.Container
	position string
	hits     []panelHit
	cache    areaCache
}

// Snapshots are immutable. Reuse the text and its hit map together; never
// reuse geometry across a focus, visibility or terminal width change.
type areaKey struct {
	first                  *views.Frame
	count, width, selected int
	active, mode           string
	focus, mouse           bool
	visibility             uint64
}

type areaCache struct {
	key         areaKey
	lines, chat []string
}

func (c *panelArea) panelHits() []panelHit { return c.hits }

func (c *panelArea) Invalidate() {
	c.cache = areaCache{}
	c.hits = nil
	if c.chat != nil {
		c.chat.Invalidate()
	}
}
func (c *panelArea) Render(width int) []string {
	p := c.p
	if len(p.frames) == 0 {
		c.cache = areaCache{}
		c.hits = nil
		if c.chat != nil {
			return c.chat.Render(width)
		}
		return nil
	}
	key := areaKey{&p.frames[0], len(p.frames), width, p.selected, p.active, p.mode, p.focus, p.mouse, p.visibility}
	if key == c.cache.key && c.chat == nil {
		return c.cache.lines
	}
	if c.chat == nil {
		c.cache.key = key
		c.hits = c.hits[:0]
	}
	var lines []string
	var controls []panelHit
	var side *views.Frame
	// Keep room for the editor on narrow terminals with several extensions.
	var activeSide string
	for _, f := range p.frames {
		if !p.hidden[f.Key] && !p.detached(f.Key) && (f.Placement == "left" || f.Placement == "right") && (activeSide == "" || p.active == f.Key) {
			activeSide = f.Key
		}
	}
	for i, f := range p.frames {
		if p.hidden[f.Key] || p.detached(f.Key) || f.Placement == "overlay" && f.Command != "" {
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
		if !p.mouse {
			lines = append(lines, p.lines(f, width, views.InlineLines)...)
		} else {
			var hits []panelHit
			part := p.renderPanel(f, width, views.InlineLines, &hits)
			for _, h := range hits {
				h.y += len(lines)
				h.originY += len(lines)
				if h.index < 0 {
					c.hits = append(c.hits, h)
				} else {
					controls = append(controls, h)
				}
			}
			lines = append(lines, part...)
		}
	}
	if c.chat == nil {
		c.hits = append(c.hits, controls...)
		c.cache.lines = lines
		return lines
	}
	if side == nil {
		c.cache = areaCache{}
		c.hits = nil
		return c.chat.Render(width)
	}
	sw := min(width/3, 48)
	cw := width - sw - 3
	chat := c.chat.Render(cw)
	if key == c.cache.key && len(chat) == len(c.cache.chat) && (len(chat) == 0 || &chat[0] == &c.cache.chat[0]) {
		return c.cache.lines
	}
	c.hits = c.hits[:0]
	var sidebar []string
	var hits []panelHit
	if p.mouse {
		sidebar = p.renderPanel(*side, sw, views.SidebarLines, &hits)
	} else {
		sidebar = p.lines(*side, sw, views.SidebarLines)
	}
	count := max(len(chat), len(sidebar))
	if p.mouse && len(sidebar) > 0 && sw > 0 {
		x, y := 0, count-len(sidebar)
		if side.Placement == "right" {
			x = cw + 3
		}
		for _, h := range hits {
			h.x += x
			h.y += y
			h.originX += x
			h.originY += y
			c.hits = append(c.hits, h)
		}
	}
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
	c.cache = areaCache{key: key, lines: out, chat: chat}
	return out
}
