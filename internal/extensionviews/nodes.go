package extensionviews

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/EvilFreelancer/coddy-agent/internal/extensions"
)

type Draw struct {
	Op   string `json:"op"`
	X    int    `json:"x"`
	Y    int    `json:"y"`
	Text string `json:"text"`
	Role string `json:"role,omitempty"`
}
type Region struct {
	ID    string `json:"id"`
	Label string `json:"label"`
	Key   string `json:"key,omitempty"`
	Rect  [4]int `json:"rect"`
}
type Node struct {
	Draft    bool      `json:"draft,omitempty"`
	Surfaces []string  `json:"surfaces,omitempty"`
	Type     string    `json:"type"`
	ID       string    `json:"id,omitempty"`
	Key      string    `json:"key,omitempty"`
	Text     string    `json:"text,omitempty"`
	Label    string    `json:"label,omitempty"`
	Role     string    `json:"role,omitempty"`
	Action   string    `json:"action,omitempty"`
	Value    float64   `json:"value,omitempty"`
	Values   []float64 `json:"values,omitempty"`
	Children []Node    `json:"children,omitempty"`
	Renderer string    `json:"renderer,omitempty"`
	Count    int       `json:"count,omitempty"`
	Start    int       `json:"start,omitempty"`
	Height   int       `json:"height,omitempty"`
	Commands []Draw    `json:"commands,omitempty"`
	Regions  []Region  `json:"regions,omitempty"`
}
type Action struct {
	ID     string `json:"id"`
	RowKey string `json:"rowKey,omitempty"`
}
type Input struct {
	DraftPrefix string `json:"-"`
	Handled     bool   `json:"-"`
	Key         string `json:"key"`
	Revision    uint64 `json:"revision"`
	Action
	Value string `json:"value,omitempty"`
	X     int    `json:"x,omitempty"`
	Y     int    `json:"y,omitempty"`
	Start int    `json:"start,omitempty"`
}

func (in *Input) command(f *Frame, id string) bool {
	return in != nil && in.Key == f.Key && in.Revision == f.Revision && in.ID == id && in.RowKey == "" && in.Value == "" && in.X == 0 && in.Y == 0 && (in.Start == 0 || id == "$scroll" && in.Start >= 0 && in.Start <= 10000000)
}

type Frame struct {
	Warning   string                     `json:"warning,omitempty"`
	Key       string                     `json:"key"`
	Title     string                     `json:"title"`
	Placement string                     `json:"placement"`
	Command   string                     `json:"command,omitempty"`
	Digest    string                     `json:"digest,omitempty"`
	Revision  uint64                     `json:"revision"`
	View      *Node                      `json:"view,omitempty"`
	Error     string                     `json:"error,omitempty"`
	Offer     *extensions.Recommendation `json:"offer,omitempty"`
}

func clean(s string) bool {
	return len(s) <= 32768 && !strings.ContainsFunc(s, func(r rune) bool { return unicode.IsControl(r) && r != '\n' || unicode.In(r, unicode.Bidi_Control) })
}
func name(s string) bool { return s != "" && len(s) <= 256 && clean(s) && !strings.Contains(s, "\n") }

var errTree = errors.New("invalid or oversized view")

// Console limits include static header, controls and status rows around a list.
const (
	InlineLines  = 12
	SidebarLines = 20
)

func staticLines(n *Node) int {
	switch n.Type {
	case "list":
		return 0
	case "column", "box":
		count := 0
		for i := range n.Children {
			count += staticLines(&n.Children[i])
		}
		return count
	case "row":
		return 1
	case "draw":
		return min(64, max(1, n.Height))
	default:
		return 1 + strings.Count(n.Text, "\n")
	}
}

type control struct {
	target *guest
	input  bool
	rect   [4]int
}

func (c control) accepts(in *Input, surface string) bool {
	if c.target == nil || in.Start != 0 || len(in.Value) > 4096 || !clean(in.Value) || !c.input && in.Value != "" {
		return false
	}
	x, y, w, h := c.rect[0], c.rect[1], c.rect[2], c.rect[3]
	if surface == "cli" && in.X == 0 && in.Y == 0 {
		// Console shortcuts select a region by ID, without pointer coordinates.
		return true
	}
	if w == 0 {
		return in.X == 0 && in.Y == 0
	}
	return in.X >= x && in.X < x+w && in.Y >= y && in.Y < y+h
}

type builder struct {
	root                  *Node
	lineLimit, pageEnd    int
	ctx                   context.Context
	m                     *mount
	surface               string
	width, height, budget int
	actions               map[Action]control
	list                  bool
	nested                int
}

func (b *builder) add(id, row string, c control) error {
	a := Action{id, row}
	if strings.HasPrefix(id, "$") || !name(id) || b.actions[a].target != nil || len(b.actions) >= 128 {
		return errTree
	}
	b.actions[a] = c
	return nil
}
func (b *builder) walk(n *Node, depth int, row string, g *guest) error {
	b.budget -= 1 + len(n.Commands) + len(n.Regions)
	if b.budget < 0 || depth > 24 || !clean(n.Text) || !clean(n.Label) || !clean(n.Role) || !clean(n.Key) || len(n.Values) > 256 {
		return errTree
	}
	if n.Key != "" && n.Key != row {
		return errTree
	}
	if n.Surfaces != nil && !slices.Contains(n.Surfaces, b.surface) {
		*n = Node{Type: "text"}
		return nil
	}
	if n.Renderer != "" {
		if (n.Type != "list" && n.Type != "wasm") || g != &b.m.g || b.nested >= 8 {
			return errTree
		}
		b.nested++
		child := b.m.nested[n.Renderer]
		if child == nil {
			for _, h := range g.entry.Views.Renderers {
				if h.Handler != n.Renderer || h.Surfaces != nil && !slices.Contains(h.Surfaces, b.surface) {
					continue
				}
				child = &guest{home: g.home, entry: g.entry, h: h}
				if _, err := child.invoke(b.ctx, "view.init", b.payload(child)); err != nil {
					return err
				}
				b.m.nested[n.Renderer] = child
				break
			}
		}
		if child == nil {
			return errTree
		}
		g = child
	}
	if n.Draft && (n.Type != "input" || !slices.Contains(g.h.Uses, "views.draft")) {
		return errTree
	}
	if n.Type != "draw" && (len(n.Regions) > 0 || len(n.Commands) > 0) {
		return errTree
	}
	switch n.Type {
	case "wasm":
		if n.Renderer == "" {
			return errTree
		}
		result, err := g.invoke(b.ctx, "view.render", b.payload(g))
		if err != nil {
			return err
		}
		if result.View == nil {
			return errTree
		}
		*n = *result.View
		return b.walk(n, depth+1, row, g)
	case "column", "row", "box":
		for i := range n.Children {
			if err := b.walk(&n.Children[i], depth+1, row, g); err != nil {
				return err
			}
		}
		return nil
	case "list":
		if b.list || !name(n.ID) || n.Count < 0 || n.Count > 10000000 {
			return errTree
		}
		b.list = true
		page := b.height
		if b.surface == "cli" && b.root != nil {
			page = min(page, max(1, b.lineLimit-staticLines(b.root)))
		}
		n.Start = min(max(0, b.m.start), max(0, n.Count-page))
		end := min(n.Count, n.Start+page)
		if b.pageEnd > 0 {
			end = min(b.pageEnd, n.Count)
			n.Start = max(0, end-page)
		}
		p := b.payload(g)
		p["range"] = map[string]int{"start": n.Start, "end": end}
		p["listId"] = n.ID
		result, err := g.invoke(b.ctx, "view.range", p)
		if err != nil {
			return err
		}
		if len(result.Rows) != end-n.Start {
			return errTree
		}
		keys := map[string]bool{}
		n.Children = result.Rows
		for i := range n.Children {
			c := &n.Children[i]
			if !name(c.Key) || keys[c.Key] {
				return errTree
			}
			keys[c.Key] = true
			if err = b.walk(c, depth+1, c.Key, g); err != nil {
				return err
			}
		}
		if b.surface == "cli" {
			b.fitRows(n, page)
		}
		return nil
	case "button", "input":
		if !name(n.Label) {
			return errTree
		}
		if err := b.add(n.Action, row, control{target: g, input: n.Type == "input"}); err != nil {
			return err
		}
	case "draw":
		if n.Height < 1 || n.Height > 64 || !name(n.Label) {
			return errTree
		}
		for _, c := range n.Commands {
			if c.Op != "text" || c.X < 0 || c.X >= b.width || c.Y < 0 || c.Y >= n.Height || !clean(c.Text) || strings.Contains(c.Text, "\n") || !clean(c.Role) {
				return errTree
			}
		}
		for _, r := range n.Regions {
			x, y, w, h := r.Rect[0], r.Rect[1], r.Rect[2], r.Rect[3]
			if x < 0 || y < 0 || w < 1 || h < 1 || x > b.width-w || y > n.Height-h || !name(r.Label) {
				return errTree
			}
			if r.Key != "" {
				key, size := utf8.DecodeRuneInString(r.Key)
				if size != len(r.Key) || key == utf8.RuneError || !unicode.IsPrint(key) {
					return errTree
				}
			}
			if err := b.add(r.ID, row, control{target: g, rect: r.Rect}); err != nil {
				return err
			}
		}
	case "text", "badge", "sparkline", "progress", "diff", "code":
	default:
		return errTree
	}
	if len(n.Children) > 0 {
		return errTree
	}
	return nil
}
func (b *builder) payload(g *guest) map[string]any {
	p := map[string]any{"surface": b.surface, "revision": b.m.frame.Revision, "viewport": map[string]any{"unit": "cell", "width": b.width, "height": b.height}}
	if slices.Contains(g.h.Uses, "workspace.read") && b.m.files != nil {
		p["files"] = b.m.files
		p["directory"] = b.m.dir
		p["preview"] = b.m.preview
	}
	if slices.Contains(g.h.Uses, "kv") && b.m.kv != "" {
		p["storage"] = json.RawMessage(b.m.kv)
	}
	return p
}

// A range counts items, but a console page counts terminal lines. Page Up
// packs from the old first item backwards so varying heights leave no gaps.
func (b *builder) fitRows(n *Node, limit int) {
	rows := n.Children
	start, end := 0, len(rows)
	if b.pageEnd > 0 {
		start = end
		for start > 0 {
			size := max(1, staticLines(&rows[start-1]))
			if size > limit && start < end {
				break
			}
			limit -= size
			start--
		}
	} else {
		// A range near the end may have been aligned to the last full page.
		// Keep the requested item reachable even if the earlier rows are tall.
		if len(rows) > 0 && b.m.start > n.Start {
			total := 0
			for i := range rows {
				total += max(1, staticLines(&rows[i]))
			}
			if total > limit {
				start = min(len(rows)-1, b.m.start-n.Start)
			}
		}
		end = start
		for end < len(rows) {
			size := max(1, staticLines(&rows[end]))
			if size > limit && end > start {
				break
			}
			limit -= size
			end++
		}
	}
	if start > 0 || end < len(rows) {
		visible := map[string]bool{}
		for _, row := range rows[start:end] {
			visible[row.Key] = true
		}
		for action := range b.actions {
			if action.RowKey != "" && !visible[action.RowKey] {
				delete(b.actions, action)
			}
		}
	}
	n.Children = rows[start:end]
	n.Start += start
	b.m.start = n.Start
}
