package canvas

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path"
	"slices"
	"strings"

	"github.com/EvilFreelancer/coddy-agent/internal/mcp"
)

// Organize groups, swaps, mirrors or reverses selected canvas objects.
func Organize(ref Ref, op EditOp) (EditResult, error) {
	if err := editKeys(op, "action", "ids", "stamp"); err != nil {
		return EditResult{}, err
	}
	action, _ := op["action"].(string)
	return editDocument(ref, false, func(b *Board, d *Document, out *EditResult) error {
		e := editOps{b: b, d: d, out: out, usedIDs: b.edit.ids}
		ids, err := organizeInput(e, op)
		if err != nil {
			return err
		}
		if action == "reverse" {
			for _, id := range ids {
				i := d.findEdge(id)
				if i < 0 {
					return fmt.Errorf("%w: edge %q not found", ErrEditConflict, id)
				}
				edge := slices.Clone(d.edges[i])
				organizeSwapKeys(&edge, "fromNode", "toNode")
				organizeSwapKeys(&edge, "fromSide", "toSide")
				d.edges[i] = edge
			}
			return nil
		}
		selected, err := organizeSelection(d, ids, action != "group" && action != "swap")
		if err != nil {
			return err
		}
		switch action {
		case "group":
			box, err := organizeBounds(d, selected)
			if err != nil {
				return err
			}
			if box.x-40 < -editPosition || box.x-40 > editPosition || box.y-40 < -editPosition || box.y-40 > editPosition || box.w+80 > editNodeSize || box.h+80 > editNodeSize {
				return errors.New("selection cannot fit within group bounds")
			}
			id := e.newID()
			var n object
			n.set("id", id)
			n.set("type", NodeGroup)
			n.set("x", box.x-40)
			n.set("y", box.y-40)
			n.set("width", box.w+80)
			n.set("height", box.h+80)
			n.obsidianOrder()
			i := 0
			for i < len(d.nodes) && !selected[d.nodes[i].str("id")] {
				i++
			}
			d.nodes = slices.Insert(d.nodes, i, n)
			out.ID = id
			out.Added = append(out.Added, id)
		case "swap":
			if len(ids) != 2 {
				return errors.New("swap requires two nodes")
			}
			a, b := d.findNode(ids[0]), d.findNode(ids[1])
			n, m := slices.Clone(d.nodes[a]), slices.Clone(d.nodes[b])
			first, err := organizeSelection(d, ids[:1], true)
			if err != nil {
				return err
			}
			second, err := organizeSelection(d, ids[1:], true)
			if err != nil {
				return err
			}
			for id := range first {
				if second[id] {
					return errors.New("cannot swap overlapping selections")
				}
			}
			dx := editStoredNumber(m, "x") - editStoredNumber(n, "x")
			dy := editStoredNumber(m, "y") - editStoredNumber(n, "y")
			for i, item := range d.nodes {
				id := item.str("id")
				if id == ids[0] || id == ids[1] {
					continue
				}
				var sign int64
				if first[id] {
					sign = 1
				}
				if second[id] {
					sign = -1
				}
				if sign == 0 {
					continue
				}
				x, y := editStoredNumber(item, "x")+sign*dx, editStoredNumber(item, "y")+sign*dy
				if x < -editPosition || x > editPosition || y < -editPosition || y > editPosition {
					return errors.New("swap exceeds canvas coordinate limits")
				}
				item = slices.Clone(item)
				item.set("x", x)
				item.set("y", y)
				d.nodes[i] = item
			}
			keys := geometryKeys
			if n.str("type") == NodeGroup || m.str("type") == NodeGroup {
				keys = []string{"x", "y"}
			}
			for _, key := range keys {
				organizeSwapValues(&n, &m, key)
			}
			d.nodes[a], d.nodes[b] = n, m
		case "horizontal", "vertical":
			box, err := organizeBounds(d, selected)
			if err != nil {
				return err
			}
			axis := "x"
			size := "width"
			low, span := box.x, box.w
			if action == "vertical" {
				axis, size, low, span = "y", "height", box.y, box.h
			}
			for i, n := range d.nodes {
				if selected[n.str("id")] {
					n = slices.Clone(n)
					pos := 2*low + span - editStoredNumber(n, axis) - editStoredNumber(n, size)
					if pos < -editPosition || pos > editPosition {
						return errors.New("flip exceeds canvas coordinate limits")
					}
					n.set(axis, pos)
					d.nodes[i] = n
				}
			}
			for i, edge := range d.edges {
				edge = slices.Clone(edge)
				for _, end := range []string{"from", "to"} {
					if selected[edge.str(end+"Node")] {
						side := edge.str(end + "Side")
						if action == "horizontal" {
							switch side {
							case "left":
								edge.set(end+"Side", "right")
							case "right":
								edge.set(end+"Side", "left")
							}
						} else {
							switch side {
							case "top":
								edge.set(end+"Side", "bottom")
							case "bottom":
								edge.set(end+"Side", "top")
							}
						}
					}
				}
				d.edges[i] = edge
			}
		default:
			return errors.New("unknown organization action")
		}
		return nil
	})
}

func organizeSwapValues(a, b *object, key string) {
	av, ap := a.get(key)
	bv, bp := b.get(key)
	if bp {
		a.set(key, json.RawMessage(bv))
	} else {
		a.del(key)
	}
	if ap {
		b.set(key, json.RawMessage(av))
	} else {
		b.del(key)
	}
}
func organizeSwapKeys(o *object, a, b string) {
	ai, bi := -1, -1
	for i, m := range *o {
		if m.Key == a {
			ai = i
		}
		if m.Key == b {
			bi = i
		}
	}
	switch {
	case ai >= 0 && bi >= 0:
		(*o)[ai].Value, (*o)[bi].Value = (*o)[bi].Value, (*o)[ai].Value
	case ai >= 0:
		(*o)[ai].Key = b
	case bi >= 0:
		(*o)[bi].Key = a
	}
}

func organizeInput(e editOps, op EditOp) ([]string, error) {
	stamp, ok := op["stamp"].(string)
	if !ok || stamp == "" {
		return nil, errors.New("stamp is required")
	}
	if stamp != FileStamp(*e.b) {
		return nil, ErrEditConflict
	}
	ids, err := e.ids(op["ids"], "ids")
	if err != nil {
		return nil, err
	}
	if len(ids) == 0 {
		return nil, errors.New("selection is empty")
	}
	return ids, nil
}
func organizeSelection(d *Document, ids []string, expand bool) (map[string]bool, error) {
	selected := map[string]bool{}
	var groups []editBox
	for _, id := range ids {
		i := d.findNode(id)
		if i < 0 || d.nodes[i].str("type") == "" {
			return nil, fmt.Errorf("%w: node %q not found", ErrEditConflict, id)
		}
		selected[id] = true
		if expand && d.nodes[i].str("type") == NodeGroup {
			groups = append(groups, editBounds(d.nodes[i]))
		}
	}
	for _, n := range d.nodes {
		if n.str("id") != "" && n.str("type") != "" && slices.ContainsFunc(groups, func(g editBox) bool { return g.contains(editBounds(n)) }) {
			selected[n.str("id")] = true
		}
	}
	return selected, nil
}
func organizeBounds(d *Document, selected map[string]bool) (editBox, error) {
	var box editBox
	first := true
	for _, n := range d.nodes {
		if !selected[n.str("id")] {
			continue
		}
		b := editBounds(n)
		if b.w <= 0 || b.h <= 0 {
			return box, errors.New("selected node has invalid geometry")
		}
		if first {
			box = b
			first = false
			continue
		}
		right, bottom := max(box.x+box.w, b.x+b.w), max(box.y+box.h, b.y+b.h)
		box.x = min(box.x, b.x)
		box.y = min(box.y, b.y)
		box.w = right - box.x
		box.h = bottom - box.y
	}
	if first {
		return box, errors.New("selection is empty")
	}
	return box, nil
}

func organizeDirectory(workspace, dir string) (*os.Root, error) {
	root, err := os.OpenRoot(workspace)
	if err != nil {
		return nil, err
	}
	if dir == "." {
		return root, nil
	}
	for _, part := range strings.Split(dir, "/") {
		info, err := root.Lstat(part)
		if err != nil {
			_ = root.Close()
			return nil, err
		}
		if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			_ = root.Close()
			return nil, errors.New("canvas directory is not a real directory")
		}
		next, err := root.OpenRoot(part)
		if err != nil {
			_ = root.Close()
			return nil, err
		}
		actual, err := next.Stat(".")
		if err != nil || !os.SameFile(info, actual) {
			_ = next.Close()
			_ = root.Close()
			return nil, ErrEditConflict
		}
		_ = root.Close()
		root = next
	}
	return root, nil
}

// organizeRollback isolates the name before checking its identity. An unrelated
// replacement is retained in quarantine rather than unlinked or overwritten.
func organizeRollback(root *os.Root, name string, created os.FileInfo) error {
	var dir string
	made := false
	for i := 0; i < 10; i++ {
		dir = ".canvas-rollback-" + newNodeID()
		err := root.Mkdir(dir, 0700)
		if errors.Is(err, os.ErrExist) {
			continue
		}
		if err != nil {
			return err
		}
		made = true
		break
	}
	if !made {
		return errors.New("cannot create rollback quarantine")
	}
	quarantine, err := root.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer func() { _ = quarantine.Close() }()
	if err := root.Rename(name, path.Join(dir, "item")); err != nil {
		_ = root.Remove(dir)
		return err
	}
	info, err := quarantine.Lstat("item")
	if err != nil || !os.SameFile(created, info) {
		return fmt.Errorf("destination was replaced; retained in %s", dir)
	}
	if err := quarantine.Remove("item"); err != nil {
		return err
	}
	if err := quarantine.Close(); err != nil {
		return err
	}
	return root.Remove(dir)
}

// Encapsulate moves selected nodes and internal edges into a new neighboring board.
func Encapsulate(ref Ref, op EditOp) (EditResult, error) {
	if err := editKeys(op, "ids", "stamp"); err != nil {
		return EditResult{}, err
	}
	var root *os.Root
	var name string
	var created os.FileInfo
	var opened bool
	var releaseTrust func()
	defer func() {
		if releaseTrust != nil {
			releaseTrust()
		}
	}()
	transaction := &documentEdit{noUndo: true}
	result, err := transaction.run(ref, func(b *Board, d *Document, out *EditResult) error {
		e := editOps{b: b, d: d, out: out, usedIDs: b.edit.ids}
		ids, err := organizeInput(e, op)
		if err != nil {
			return err
		}
		selected, err := organizeSelection(d, ids, true)
		if err != nil {
			return err
		}
		box, err := organizeBounds(d, selected)
		if err != nil {
			return err
		}
		child := &Document{}
		meta, err := editChildForWrite(d.top, "metadata")
		if err != nil {
			return err
		}
		start := meta.str("startNode")
		if _, ok := d.top.get("metadata"); ok {
			var childMeta object
			if version, ok := meta.get("version"); ok {
				childMeta.set("version", json.RawMessage(version))
			}
			childMeta.set("frontmatter", object{})
			if selected[start] {
				childMeta.set("startNode", start)
			}
			child.top.set("nodes", []object{})
			child.top.set("edges", []object{})
			child.top.set("metadata", childMeta)
		}
		frames := 0
		for _, n := range d.nodes {
			if selected[n.str("id")] {
				child.nodes = append(child.nodes, slices.Clone(n))
				if pageNode(n) {
					frames++
				}
			}
		}
		if frames > MaxFrames {
			return fmt.Errorf("selection exceeds %d frames", MaxFrames)
		}
		for _, edge := range d.edges {
			if selected[edge.str("fromNode")] && selected[edge.str("toNode")] {
				child.edges = append(child.edges, slices.Clone(edge))
			}
		}
		advanced := false
		for _, n := range child.nodes {
			for _, key := range []string{"styleAttributes", "zIndex", "collapsed"} {
				if _, ok := n.get(key); ok {
					advanced = true
				}
			}
		}
		for _, edge := range child.edges {
			if _, ok := edge.get("styleAttributes"); ok {
				advanced = true
			}
		}
		if advanced {
			if err := child.migrateAdvanced(); err != nil {
				return err
			}
		}
		root, err = organizeDirectory(b.Workspace, path.Dir(b.File))
		if err != nil {
			return err
		}
		reserved := map[string]bool{}
		if ref.Trust != nil && ref.Trust.Store != nil {
			releaseTrust, err = ref.Trust.Store.transaction()
			if err != nil {
				return err
			}
			trust, err := ref.Trust.Store.read()
			if err != nil {
				return err
			}
			key := mcp.TrustWorkspace(b.Workspace)
			if key == "" {
				return errors.New("cannot resolve canvas trust workspace")
			}
			for _, rec := range trust.Workspaces[key] {
				reserved[rec.File] = true
			}
		}
		state := b.state
		base := strings.TrimSuffix(path.Base(b.File), path.Ext(b.File))
		var f *os.File
		for i := 1; i <= 10000; i++ {
			name = fmt.Sprintf("%s-%d.canvas", base, i)
			rel := path.Join(path.Dir(b.File), name)
			occupied := reserved[rel]
			for k := range state.Roots {
				if strings.HasPrefix(k, rel+"#") {
					occupied = true
					break
				}
			}
			for k := range state.Gens {
				if strings.HasPrefix(k, rel+"#") {
					occupied = true
					break
				}
			}
			if occupied {
				continue
			}
			f, err = root.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
			if errors.Is(err, os.ErrExist) {
				continue
			}
			break
		}
		if err != nil {
			return err
		}
		if f == nil {
			return errors.New("no free canvas filename")
		}
		opened = true
		created, err = f.Stat()
		if err == nil {
			_, err = f.Write(child.Marshal())
		}
		if closeErr := f.Close(); err == nil {
			err = closeErr
		}
		if err != nil {
			return err
		}
		id := e.newID()
		if selected[start] {
			meta.set("startNode", id)
			d.top.set("metadata", meta)
		}
		var n object
		n.set("id", id)
		n.set("type", NodeFile)
		rel := path.Join(path.Dir(b.File), name)
		n.set("file", rel)
		n.set("x", box.x)
		n.set("y", box.y)
		n.set("width", box.w)
		n.set("height", box.h)
		n.obsidianOrder()
		var kept []object
		inserted := false
		for _, old := range d.nodes {
			if selected[old.str("id")] {
				if !inserted {
					kept = append(kept, n)
					inserted = true
				}
				continue
			}
			kept = append(kept, old)
		}
		d.nodes = kept
		var edges []object
		for _, edge := range d.edges {
			from, to := selected[edge.str("fromNode")], selected[edge.str("toNode")]
			if from && to {
				continue
			}
			edge = slices.Clone(edge)
			if from {
				edge.set("fromNode", id)
			}
			if to {
				edge.set("toNode", id)
			}
			edges = append(edges, edge)
		}
		d.edges = edges
		b.Frames = slices.DeleteFunc(b.Frames, func(f Frame) bool { return selected[f.ID] })
		transaction.afterCommit = func(board *Board) {
			if releaseTrust != nil {
				releaseTrust()
				releaseTrust = nil
			}
			if frames > 0 && ref.Trust != nil && ref.Trust.Store != nil {
				if err := ref.Trust.Store.Prune(board.Workspace, board.File, board.Pages()); err != nil {
					out.Warning = "trust_prune_failed"
				}
			}
		}
		out.ID = id
		out.File = rel
		return nil
	})
	if root != nil {
		defer func() { _ = root.Close() }()
		if err != nil && opened {
			if created == nil {
				err = errors.Join(err, fmt.Errorf("new canvas %q could not be identified for safe rollback", name))
			} else if cleanupErr := organizeRollback(root, name, created); cleanupErr != nil {
				err = errors.Join(err, fmt.Errorf("rollback new canvas %q: %w", name, cleanupErr))
			}
		}
	}
	return result, err
}
