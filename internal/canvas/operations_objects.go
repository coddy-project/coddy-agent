package canvas

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"path"
	"slices"
	"sort"
	"strings"
)

func (e editOps) patchGeometry(n *object, op EditOp) error {
	numbers := make(map[string]int, len(geometryKeys))
	for _, key := range geometryKeys {
		if v, ok := op[key]; ok {
			x, err := editInt(v, key)
			if err != nil {
				return err
			}
			numbers[key] = x
		}
	}
	device, setDevice := op["device"]
	if len(numbers) == 0 && !setDevice {
		return nil
	}
	id := n.str("id")
	if i := indexOf(e.b.Frames, id); i >= 0 {
		c := NodeChange{ID: id}
		for key, dst := range map[string]**int{"x": &c.X, "y": &c.Y, "width": &c.Width, "height": &c.Height} {
			if value, ok := numbers[key]; ok {
				*dst = &value
			}
		}
		if setDevice {
			var s string
			var err error
			if s, err = editString(device, "device", 40); err != nil {
				return err
			}
			c.Device = &s
		}
		if err := applyNodeChange(e.b, c); err != nil {
			return err
		}
		f := e.b.Frames[i]
		if c.X != nil {
			n.set("x", f.X)
		}
		if c.Y != nil {
			n.set("y", f.Y)
		}
		if c.Device != nil || c.Width != nil || c.Height != nil {
			n.set("width", f.Width)
			n.set("height", f.Height)
			if ext := editChild(*n, coddyExt); ext != nil {
				ext.del("device")
				if len(ext) == 0 {
					n.del(coddyExt)
				} else {
					n.set(coddyExt, ext)
				}
			}
		}
		return nil
	}
	if setDevice {
		return errors.New("device is only for a live frame")
	}
	for _, key := range []string{"x", "y"} {
		if v, ok := numbers[key]; ok {
			n.set(key, clamp(v, -editPosition, editPosition))
		}
	}
	return patchEditNodeSize(n, numbers)
}

func patchEditNodeSize(n *object, numbers map[string]int) error {
	w, setW := numbers["width"]
	h, setH := numbers["height"]
	if !setW && !setH {
		return nil
	}
	oldW, oldH := n.num("width"), n.num("height")
	if isEditPicture(*n) && oldW > 0 && oldH > 0 {
		// Use the axis that changed more, then scale both axes together at
		// the bounds. Rounding is unavoidable in JSON Canvas coordinates.
		widthScale, heightScale := float64(w)/float64(oldW), float64(h)/float64(oldH)
		scale := widthScale
		if !setW || (setH && math.Abs(heightScale-1) > math.Abs(widthScale-1)) {
			scale = heightScale
		}
		lo := max(60/float64(oldW), 40/float64(oldH))
		hi := editNodeSize / float64(max(oldW, oldH))
		if lo > hi {
			return errors.New("picture proportions cannot fit within the canvas size limits")
		}
		scale = min(max(scale, lo), hi)
		n.set("width", int(math.Round(float64(oldW)*scale)))
		n.set("height", int(math.Round(float64(oldH)*scale)))
		return nil
	}
	if setW {
		n.set("width", clamp(w, 60, editNodeSize))
	}
	if setH {
		n.set("height", clamp(h, 40, editNodeSize))
	}
	return nil
}

func isEditPicture(n object) bool {
	if n.str("type") != NodeFile {
		return false
	}
	switch strings.ToLower(path.Ext(n.str("file"))) {
	case ".avif", ".bmp", ".gif", ".ico", ".jpeg", ".jpg", ".png", ".svg", ".webp":
		return true
	}
	return false
}

// Read external coordinates defensively: adding a width to an overflowing
// value can hide obstacles or turn a node into an accidental group member.
func editStoredNumber(o object, key string) int64 {
	raw, _ := o.get(key)
	var n float64
	if err := json.Unmarshal(raw, &n); err != nil {
		return 0
	}
	return int64(min(max(n, math.MinInt32), math.MaxInt32))
}

type editBox struct{ x, y, w, h int64 }

func editBounds(n object) editBox {
	return editBox{editStoredNumber(n, "x"), editStoredNumber(n, "y"), editStoredNumber(n, "width"), editStoredNumber(n, "height")}
}

func (b editBox) contains(n editBox) bool {
	return b.w > 0 && b.h > 0 && n.w > 0 && n.h > 0 && n.x >= b.x && n.y >= b.y && n.x+n.w <= b.x+b.w && n.y+n.h <= b.y+b.h
}

func (e editOps) near(anchor object, width, height int) (x, y int, err error) {
	a := editBounds(anchor)
	y = int(min(max(a.y, -editPosition), editPosition))
	left := max(a.x+max(a.w, 0)+frameGap, -editPosition)
	var occupied []editBox
	for _, n := range e.d.nodes {
		b := editBounds(n)
		if b.w > 0 && b.h > 0 && b.y < int64(y)+int64(height) && b.y+b.h > int64(y) {
			occupied = append(occupied, b)
		}
	}
	sort.Slice(occupied, func(i, j int) bool { return occupied[i].x < occupied[j].x })
	for _, b := range occupied {
		if b.x >= left+int64(width) {
			break
		}
		if b.x+b.w > left {
			left = b.x + b.w + frameGap
		}
	}
	if left > editPosition {
		return 0, 0, errors.New("no free place for the group to the right of that node")
	}
	return int(left), y, nil
}

func (e editOps) ids(v any, key string) ([]string, error) {
	var src []any
	switch list := v.(type) {
	case []any:
		src = list
	case []string:
		for _, id := range list {
			src = append(src, id)
		}
	default:
		return nil, fmt.Errorf("%s must be an array of ids", key)
	}
	if len(src) > MaxNodeChanges {
		return nil, fmt.Errorf("%s can list at most %d ids", key, MaxNodeChanges)
	}
	var result []string
	seen := make(map[string]bool)
	for _, value := range src {
		id, err := e.ref(value, key)
		if err != nil {
			return nil, err
		}
		if seen[id] {
			return nil, fmt.Errorf("%s repeats id %q", key, id)
		}
		seen[id] = true
		result = append(result, id)
	}
	return result, nil
}

func (e *editOps) clone(op EditOp) error {
	if err := editKeys(op, "op", "clone", "dx", "dy"); err != nil {
		return err
	}
	ids, err := e.ids(op["clone"], "clone")
	if err != nil {
		return err
	}
	if len(ids) == 0 {
		return errors.New("no node to clone")
	}
	dx, err := editInt(op["dx"], "dx")
	if err != nil {
		return err
	}
	dy, err := editInt(op["dy"], "dy")
	if err != nil {
		return err
	}
	selected := make(map[string]bool)
	var groups []editBox
	for _, id := range ids {
		i := e.d.findNode(id)
		if i < 0 {
			return fmt.Errorf("%w: node %q is not on the canvas", ErrEditConflict, id)
		}
		n := e.d.nodes[i]
		selected[id] = true
		if n.str("type") == NodeGroup {
			groups = append(groups, editBounds(n))
		}
	}
	mapping := make(map[string]string)
	for _, src := range e.d.nodes {
		old := src.str("id")
		if old == "" || src.str("type") == "" || mapping[old] != "" {
			continue
		}
		box := editBounds(src)
		if !selected[old] && !slices.ContainsFunc(groups, func(group editBox) bool { return group.contains(box) }) {
			continue
		}
		if e.pageReference(src) || indexOf(e.b.Frames, old) >= 0 {
			e.out.Skipped = append(e.out.Skipped, old)
			continue
		}
		x, y := box.x+int64(dx), box.y+int64(dy)
		if x < math.MinInt32 || x > math.MaxInt32 || y < math.MinInt32 || y > math.MaxInt32 {
			return fmt.Errorf("cloning %q would move it outside the canvas coordinate limits", old)
		}
		if err := e.countCloneBytes(src); err != nil {
			return err
		}
		n := slices.Clone(src)
		id := e.newID()
		n.set("id", id)
		n.set("x", x)
		n.set("y", y)
		e.d.nodes = append(e.d.nodes, n)
		mapping[old] = id
		e.saveID(old, id)
		e.added(id)
	}
	if len(mapping) == 0 {
		return errors.New("no cloneable nodes; frames cannot be cloned, use canvas_show")
	}
	for _, src := range e.d.edges {
		from, to := mapping[src.str("fromNode")], mapping[src.str("toNode")]
		if old := src.str("id"); from != "" && to != "" && old != "" {
			if err := e.countCloneBytes(src); err != nil {
				return err
			}
			edge := slices.Clone(src)
			id := e.newID()
			edge.set("id", id)
			edge.set("fromNode", from)
			edge.set("toNode", to)
			e.d.edges = append(e.d.edges, edge)
			e.saveID(old, id)
			e.added(id)
		}
	}
	return nil
}

// Limit staged clone output even if a later operation would delete it again.
// This also bounds repeat clones that use results of earlier operations.
func (e *editOps) countCloneBytes(o object) error {
	e.cloneBytes += 2
	for _, m := range o {
		e.cloneBytes += len(m.Key) + len(m.Value) + 4
	}
	if e.cloneBytes > maxDocumentBytes {
		return errors.New("clone exceeds the canvas document size limit")
	}
	return nil
}

func editDeleteObjects(op EditOp, key string) ([]any, error) {
	v, ok := op[key]
	if !ok {
		return nil, nil
	}
	items, ok := v.([]any)
	if !ok || len(items) > MaxNodeChanges {
		return nil, fmt.Errorf("%s must be an array with at most %d entries", key, MaxNodeChanges)
	}
	return items, nil
}

func (e editOps) delete(op EditOp) error {
	if err := editKeys(op, "op", "nodes", "edges", "frames", "stamp"); err != nil {
		return err
	}
	stamp, hasStamp := op["stamp"]
	if hasStamp {
		s, err := editString(stamp, "stamp", 256)
		if err != nil || s == "" {
			return errors.New("stamp must be a non-empty string")
		}
		if s != FileStamp(*e.b) {
			return fmt.Errorf("%w: deletion used an old stamp", ErrEditConflict)
		}
	}
	nodes, err := editDeleteObjects(op, "nodes")
	if err != nil {
		return err
	}
	edges, err := editDeleteObjects(op, "edges")
	if err != nil {
		return err
	}
	frames := make(map[string]bool)
	if v, ok := op["frames"]; ok {
		ids, err := e.ids(v, "frames")
		if err != nil {
			return err
		}
		if len(ids) > 0 && !hasStamp {
			return errors.New("deleting frames requires a stamp")
		}
		for _, id := range ids {
			if i := e.d.findNode(id); i < 0 || !pageNode(e.d.nodes[i]) || indexOf(e.b.Frames, id) < 0 {
				return fmt.Errorf("%w: frame %q is not on the canvas", ErrEditConflict, id)
			}
			frames[id] = true
		}
	}
	if len(nodes)+len(edges)+len(frames) == 0 {
		return errors.New("nothing to delete")
	}
	dropNodes, err := e.checkDeleteEntries(nodes, "node", hasStamp, frames)
	if err != nil {
		return err
	}
	dropEdges, err := e.checkDeleteEntries(edges, "edge", hasStamp, frames)
	if err != nil {
		return err
	}
	if !hasStamp && len(dropNodes) > 0 {
		for _, edge := range e.d.edges {
			if id := edge.str("id"); (dropNodes[edge.str("fromNode")] || dropNodes[edge.str("toNode")]) && !dropEdges[id] {
				return fmt.Errorf("deleting incident edge %q requires a stamp or a complete expect in edges", id)
			}
		}
	}
	if e.agent && len(frames) > 0 {
		for _, f := range e.b.Frames {
			if frames[f.ID] {
				dropNodes[f.ID] = true
				e.out.Skipped = append(e.out.Skipped, f.ID)
			}
		}
		e.b.Frames = slices.DeleteFunc(e.b.Frames, func(f Frame) bool { return frames[f.ID] })
		e.b.removed = true
	}
	e.d.nodes = slices.DeleteFunc(e.d.nodes, func(n object) bool { return dropNodes[n.str("id")] })
	e.d.edges = slices.DeleteFunc(e.d.edges, func(n object) bool {
		return dropEdges[n.str("id")] || dropNodes[n.str("fromNode")] || dropNodes[n.str("toNode")]
	})
	return nil
}

func (e editOps) checkDeleteEntries(items []any, kind string, hasStamp bool, frames map[string]bool) (map[string]bool, error) {
	selected := make(map[string]bool)
	for _, entry := range items {
		body, ok := entry.(map[string]any)
		if !ok || body == nil {
			return nil, fmt.Errorf("a %s deletion must be an object", kind)
		}
		keys := []string{"id", "expect"}
		if kind == "node" {
			keys = append(keys, "edges")
		}
		if err := editKeys(body, keys...); err != nil {
			return nil, err
		}
		id, err := e.ref(body["id"], "id")
		if err != nil {
			return nil, err
		}
		if selected[id] {
			return nil, fmt.Errorf("%s %q is listed twice", kind, id)
		}
		o, err := e.deleteObject(id, kind)
		if err != nil {
			return nil, err
		}
		expect, err := editExpect(body)
		if err != nil {
			return nil, err
		}
		if hasStamp {
			// GET exposes only string styles. The matching stamp already
			// checks the unexposed attributes, so compare the supplied ones.
			if attrs, ok := expect["styleAttributes"].(map[string]any); ok {
				projected := make(map[string]any, len(expect)+len(attrs))
				for key, value := range expect {
					projected[key] = value
				}
				delete(projected, "styleAttributes")
				for key, value := range attrs {
					if _, present := projected["styleAttributes."+key]; present {
						return nil, fmt.Errorf("expect repeats styleAttributes.%s", key)
					}
					projected["styleAttributes."+key] = value
				}
				expect = projected
			}
		}
		if err := editCheckExpect(o, expect); err != nil {
			return nil, err
		}
		if !hasStamp && !completeDeleteExpect(o, kind, expect) {
			return nil, errors.New("delete requires a stamp or complete expect values")
		}
		if kind == "node" {
			if err := e.checkDeleteEdges(body, id, frames); err != nil {
				return nil, err
			}
		}
		selected[id] = true
	}
	return selected, nil
}

func (e editOps) deleteObject(id, kind string) (object, error) {
	if kind == "node" {
		if i := e.d.findNode(id); i >= 0 {
			o := e.d.nodes[i]
			if pageNode(o) || indexOf(e.b.Frames, id) >= 0 {
				return nil, errors.New("a page uses its frame removal route; list its id in frames")
			}
			return o, nil
		}
	} else if i := e.d.findEdge(id); i >= 0 {
		return e.d.edges[i], nil
	}
	return nil, fmt.Errorf("%w: %s %q is not on the canvas", ErrEditConflict, kind, id)
}

func completeDeleteExpect(o object, kind string, expect map[string]any) bool {
	keys := []string{"fromNode", "toNode"}
	if kind == "node" {
		keys = []string{"type", "x", "y", "width", "height"}
		for _, f := range editNodeFields(o.str("type")) {
			if f.required {
				keys = append(keys, f.key)
			}
		}
	}
	for _, key := range keys {
		if _, present := expect[key]; !present {
			return false
		}
	}
	// Anyone can use a board stamp instead. An expect-only request must
	// cover existing optional keys too, including extensions not in GET.
	for _, m := range o {
		if _, present := expect[m.Key]; m.Key != "id" && !present {
			return false
		}
	}
	return true
}

func (e editOps) checkDeleteEdges(body map[string]any, id string, frames map[string]bool) error {
	want, err := e.ids(body["edges"], "nodes.edges")
	if err != nil {
		return err
	}
	var got []string
	// Omit edges the separately selected frames would take with them.
	for _, edge := range e.d.edges {
		from, to := edge.str("fromNode"), edge.str("toNode")
		if (from == id || to == id) && !frames[from] && !frames[to] {
			got = append(got, edge.str("id"))
		}
	}
	sort.Strings(got)
	sort.Strings(want)
	if !slices.Equal(got, want) {
		return fmt.Errorf("%w: edges at node %q no longer match", ErrEditConflict, id)
	}
	return nil
}
