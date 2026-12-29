//go:build cli

package cli

import (
	"strings"

	"github.com/EvilFreelancer/coddy-agent/external/cli/tui"
	views "github.com/EvilFreelancer/coddy-agent/internal/extensionviews"
)

// Keep the native components mounted. Replacing a surface must neither
// mutate the message history nor copy the prompt into an extension.
type panelDesktop struct {
	app  *App
	base tui.Container
	hits []panelHit
}

type panelSlot struct {
	app    *App
	name   string
	native tui.Component
	hits   []panelHit
}

func (a *App) buildPanelDesktop() {
	d := &panelDesktop{app: a}
	a.panels.desktop = d
	d.base.AddChild(a.header)
	d.base.AddChild(&panelSlot{app: a, name: "chat", native: &panelArea{p: &a.panels, chat: a.chat, position: "side"}})
	d.base.AddChild(a.status)
	d.base.AddChild(a.plan)
	d.base.AddChild(a.queue)
	d.base.AddChild(&panelArea{p: &a.panels, position: "above"})
	d.base.AddChild(&panelSlot{app: a, name: "editor", native: a.editorWrap})
	d.base.AddChild(&panelArea{p: &a.panels, position: "below"})
	d.base.AddChild(a.foot)
	a.screen.Root.Clear()
	a.screen.Root.AddChild(d)
}

func (s *panelSlot) Invalidate()           { s.native.Invalidate() }
func (s *panelSlot) panelHits() []panelHit { return s.hits }
func (s *panelSlot) Render(w int) []string {
	a := s.app
	p := &a.panels
	s.hits = nil
	if a.modal == nil && (p.mode == s.name || p.mode == "full") {
		if f := p.current(); f != nil {
			if p.mode == "full" && s.name == "editor" {
				return nil
			}
			limit := p.viewport(w, a.term.Rows()).Height
			body := p.present(*f, w, limit, &s.hits)
			hint := "Esc return · Ctrl+G restore"
			if p.mode == "chat" {
				hint = "F6 prompt · " + hint
				if !p.focus {
					hint = "F6 panel · Ctrl+G restore"
				}
			}
			title := tui.TruncateToWidth("▸ "+f.Key+" · "+p.mode+" · "+hint, w, "…")
			lines := append([]string{title}, body...)
			if field := a.panelField(); field != nil {
				lines = append(lines, field.Render(w)...)
			}
			return lines
		}
	}
	lines := s.native.Render(w)
	if area, ok := s.native.(*panelArea); ok {
		s.hits = area.panelHits()
	}
	return lines
}

func (p *consolePanels) present(f views.Frame, w, limit int, hits *[]panelHit) []string {
	f.Command = "" // The surrounding host chrome already identifies the owner.
	if !p.mouse {
		return p.renderPanel(f, w, limit, nil)
	}
	lines := p.renderPanel(f, w, limit, hits)
	for i := range *hits {
		(*hits)[i].y++
		(*hits)[i].originY++
	}
	return lines
}

func (d *panelDesktop) Invalidate() { d.base.Invalidate(); d.hits = nil }
func (d *panelDesktop) Render(width int) []string {
	a := d.app
	p := &a.panels
	lines := d.base.Render(width)
	d.hits = d.hits[:0]
	if a.modal != nil {
		return lines
	}
	if p.mode == "popup" {
		if f := p.current(); f != nil {
			return d.popup(lines, width, *f)
		}
	}
	if p.mouse {
		for _, child := range d.base.Children() {
			if area, ok := child.(interface{ panelHits() []panelHit }); ok {
				start, _, valid := d.base.ChildOffset(child)
				if !valid {
					continue
				}
				for _, h := range area.panelHits() {
					h.y += start
					h.originY += start
					d.hits = append(d.hits, h)
				}
			}
		}
	}
	return lines
}

func (p *consolePanels) popupRect(width, height int) (int, int, int, int) {
	x, y, w, h := p.rect[0], p.rect[1], p.rect[2], p.rect[3]
	if w == 0 {
		w = min(68, max(12, width-4))
		h = min(16, max(5, height-4))
		x = (width - w) / 2
		y = (height - h) / 2
	}
	w, h = min(w, width), min(h, height)
	x, y = min(x, width-w), min(y, height-h)
	return x, y, w, h
}

func (p *consolePanels) viewport(width, height int) views.Viewport {
	switch p.mode {
	case "popup":
		_, _, w, h := p.popupRect(width, height)
		width, height = max(1, w-2), max(1, h-2)
	case "chat", "editor", "full":
		height = max(3, height-8)
		if p.mode == "editor" {
			height = min(height, views.InlineLines)
		}
	default:
		return views.Viewport{}
	}
	return views.Viewport{Key: p.active, Width: width, Height: height}
}

func (d *panelDesktop) popup(lines []string, width int, f views.Frame) []string {
	a := d.app
	p := &a.panels
	height := max(1, a.term.Rows())
	if width < 12 || height < 5 {
		return []string{tui.TruncateToWidth("Esc close", width, "")}
	}
	x, y, w, h := p.popupRect(width, height)
	body := p.present(f, w-2, h-2, &d.hits)
	top := max(0, len(lines)-height)
	for i := range d.hits {
		hit := &d.hits[i]
		hit.x += x + 1
		hit.originX += x + 1
		hit.y += y
		hit.originY += y
	}
	// Only compose the visible viewport. Never edit cached transcript slices or
	// carry a hardware cursor from the covered editor into this modal.
	out := make([]string, max(len(lines)-top, y+h))
	copy(out, lines[top:])
	for i, line := range out {
		if before, after, ok := strings.Cut(line, tui.CursorMarker); ok {
			out[i] = before + strings.TrimPrefix(after, "\x1b[7m")
		}
	}
	for i := 0; i < h; i++ {
		var row string
		switch i {
		case 0:
			row = "╭" + tui.TruncateToWidthPad(" "+f.Key+" · Esc close", w-2, "…") + "╮"
		case h - 1:
			row = "╰" + strings.Repeat("─", w-2) + "╯"
		default:
			text := ""
			if i <= len(body) {
				text = body[i-1]
			}
			row = "│" + tui.TruncateToWidthPad(text, w-2, "") + "│"
		}
		old := out[y+i]
		left := tui.TruncateToWidthPad(old, x, "")
		right := tui.SliceByColumn(old, x+w, width-x-w)
		out[y+i] = left + "\x1b[0m\x1b]8;;\x07" + a.theme.Fg(roleAccent, row) + "\x1b[0m" + right
	}
	return out
}

func (a *App) panelMouse(data []byte) {
	x, y, wheel, ok := tui.ParsePanelMouse(data)
	if !ok {
		return
	}
	x, y, ok = a.screen.PanelPoint(x, y)
	if !ok {
		return
	}
	p := &a.panels
	hits := p.desktop.hits
	for i := len(hits) - 1; i >= 0; i-- {
		h := hits[i]
		if x < h.x || x >= h.x+h.w || y < h.y || y >= h.y+h.h {
			continue
		}
		if p.mode != "" && p.active != h.key {
			return
		}
		for _, f := range p.frames {
			if f.Key != h.key || f.Revision != h.revision || p.hidden[f.Key] || f.Offer != nil {
				continue
			}
			if p.field != nil && !p.field.IsEmpty() {
				return
			}
			if !p.focus || p.active != f.Key {
				p.focusPanel(f.Key, false)
			}
			if wheel != 0 {
				if wheel < 0 {
					a.panelKey("pageup")
				} else {
					a.panelKey("pagedown")
				}
				return
			}
			if h.index < 0 {
				return
			}
			p.selected = h.index
			p.field = nil
			if h.draw {
				var choices []viewControl
				controls(f.View, "", &choices)
				if h.index < len(choices) {
					a.pollPanels(&views.Input{Key: f.Key, Revision: f.Revision, Action: choices[h.index].action, X: x - h.originX, Y: y - h.originY}, false)
				}
			} else if a.panelField() == nil {
				a.panelKey("enter")
			}
			return
		}
		return
	}
	if wheel == 0 && p.mode == "" {
		p.focus = false
	}
}
