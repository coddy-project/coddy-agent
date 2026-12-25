package canvas

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path"
	"strings"
)

// SketchRequest contains board-coordinate shapes from the drawing surface.
type SketchRequest struct {
	Shapes  []json.RawMessage `json:"shapes"`
	Over    []string          `json:"over,omitempty"`
	Replace string            `json:"replace,omitempty"`
	Stamp   string            `json:"stamp,omitempty"`
}

const maxSketchRequest = 1 << 20

// SaveSketch reserves a new SVG and adds its node in one board transaction.
func SaveSketch(ref Ref, req SketchRequest) (EditResult, error) {
	if len(req.Over) > 50 {
		return EditResult{}, errors.New("too many covered nodes")
	}
	sizeErr := errors.New("sketch request exceeds the size limit")
	left := maxSketchRequest
	for _, n := range []int{len(req.Replace), len(req.Stamp)} {
		if n > left {
			return EditResult{}, sizeErr
		}
		left -= n
	}
	for _, id := range req.Over {
		if len(id) > left {
			return EditResult{}, sizeErr
		}
		left -= len(id)
	}
	if len(req.Shapes) > 5000 {
		return EditResult{}, errors.New("invalid sketch size")
	}
	for _, shape := range req.Shapes {
		if len(shape) > left {
			return EditResult{}, sizeErr
		}
		left -= len(shape)
	}
	encoded, err := json.Marshal(req)
	if err != nil || len(encoded) > maxSketchRequest {
		return EditResult{}, sizeErr
	}
	if req.Replace != "" && req.Stamp == "" {
		return EditResult{}, errors.New("editing a sketch requires a stamp")
	}
	root, err := os.OpenRoot(ref.Workspace)
	if err != nil {
		return EditResult{}, err
	}
	defer func() { _ = root.Close() }()
	var made string
	var target *os.Root
	var madeBase string
	var madeInfo os.FileInfo
	defer func() {
		if target != nil {
			_ = target.Close()
		}
	}()
	result, err := editDocument(ref, false, func(b *Board, d *Document, out *EditResult) error {
		if req.Stamp != "" && req.Stamp != FileStamp(*b) {
			return ErrEditConflict
		}
		if req.Replace != "" {
			i := d.findNode(req.Replace)
			if i < 0 {
				return ErrEditConflict
			}
			if !nodeItem(d.nodes[i]).Sketch || (editOps{b: b}).pageReference(d.nodes[i]) {
				return errors.New("not a sketch node")
			}
		}
		over := make([]string, 0, len(req.Over))
		seen := map[string]bool{}
		last := -1
		for _, id := range req.Over {
			if seen[id] {
				continue
			}
			seen[id] = true
			if i := d.findNode(id); i >= 0 && id != req.Replace {
				over = append(over, id)
				if i > last {
					last = i
				}
			}
		}
		geometry, err := prepareSketch(req.Shapes)
		if err != nil {
			return err
		}
		box := geometry.box
		var pictureID, pictureFile string
		for _, id := range over {
			n := d.nodes[d.findNode(id)]
			if n.str("type") != NodeFile || n.ext().Sketch {
				continue
			}
			file := n.str("file")
			switch strings.ToLower(path.Ext(file)) {
			case ".png", ".jpg", ".jpeg", ".gif", ".webp", ".svg":
			default:
				continue
			}
			candidate := sketchBounds{n.num("x"), n.num("y"), n.num("width"), n.num("height")}
			if !geometry.fits(candidate) {
				continue
			}
			if pictureID != "" {
				box, pictureID, pictureFile = geometry.box, "", ""
				break
			}
			box, pictureID, pictureFile = candidate, id, file
		}
		svg, err := renderSketch(geometry.shapes, box, over, pictureID, pictureFile)
		if err != nil {
			return err
		}

		dir := path.Join(path.Dir(b.File), "sketches")
		parts := strings.Split(dir, "/")
		current := root
		for _, part := range parts {
			if part == "." || part == "" {
				continue
			}
			info, e := current.Lstat(part)
			if errors.Is(e, os.ErrNotExist) {
				if e = current.Mkdir(part, 0o755); e != nil && !errors.Is(e, os.ErrExist) {
					return e
				}
				info, e = current.Lstat(part)
			}
			if e != nil {
				return e
			}
			if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
				return errors.New("sketch path contains a link or non-directory")
			}
			next, e := current.OpenRoot(part)
			if e != nil {
				return e
			}
			// Check the opened directory and its name. The open handle pins the
			// directory, not its location if another process later moves it.
			opened, e := next.Stat(".")
			after, statErr := current.Lstat(part)
			if e != nil || statErr != nil || !after.IsDir() || after.Mode()&os.ModeSymlink != 0 || !os.SameFile(info, opened) || !os.SameFile(after, opened) {
				_ = next.Close()
				return errors.New("sketch directory changed while opening")
			}
			if current != root {
				_ = current.Close()
			}
			current = next
			target = next
		}
		base := strings.TrimSuffix(path.Base(b.File), path.Ext(b.File))
		for n := 1; n <= 10000; n++ {
			name := path.Join(dir, fmt.Sprintf("%s-%d.svg", base, n))
			baseName := path.Base(name)
			f, e := current.OpenFile(baseName, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
			if errors.Is(e, os.ErrExist) {
				continue
			}
			if e != nil {
				return e
			}
			made = name
			madeBase = baseName
			madeInfo, e = f.Stat()
			if e == nil {
				_, e = f.Write(svg)
			}
			if closeErr := f.Close(); e == nil {
				e = closeErr
			}
			if e != nil {
				return e
			}
			break
		}
		if made == "" {
			return errors.New("no free sketch name")
		}
		node := object{}
		id := newNodeID()
		if req.Replace != "" {
			id = req.Replace
			node = d.nodes[d.findNode(id)]
		}
		node.set("id", id)
		node.set("type", NodeFile)
		node.set("file", made)
		node.set("x", box.x)
		node.set("y", box.y)
		node.set("width", box.width)
		node.set("height", box.height)
		if req.Replace == "" {
			node.set(coddyExt, map[string]bool{"sketch": true})
			node.set("styleAttributes", map[string]string{"border": "invisible"})
		}
		node.obsidianOrder()
		var metadata object
		if raw, ok := d.top.get("metadata"); ok && string(raw) != "null" {
			if err := json.Unmarshal(raw, &metadata); err != nil {
				return errors.New("invalid canvas metadata")
			}
		}
		if _, ok := metadata.get("version"); !ok {
			metadata.set("version", "1.0-1.0")
			d.top.set("metadata", metadata)
		}
		if req.Replace != "" {
			i := d.findNode(req.Replace)
			d.nodes[i] = node
		} else {
			i := last + 1
			if i == 0 {
				i = len(d.nodes)
			}
			d.nodes = append(d.nodes, nil)
			copy(d.nodes[i+1:], d.nodes[i:])
			d.nodes[i] = node
		}
		out.ID = id
		out.File = made
		out.Placement = &Placement{X: box.x, Y: box.y}
		out.Over = over
		out.Added = append(out.Added, id)
		return nil
	})
	if err != nil {
		if made != "" {
			if removeErr := removeReservedSketch(target, madeBase, madeInfo); removeErr != nil {
				return EditResult{}, fmt.Errorf("%w; removing sketch: %v", err, removeErr)
			}
		}
		return EditResult{}, err
	}
	if made == "" {
		return EditResult{}, errors.New("sketch transaction did not run")
	}
	return result, nil
}

// The identity check protects an entry replaced before cleanup. os.Root does
// not provide atomic compare-and-unlink, so a concurrent rename between Lstat
// and Remove can still win the race.
func removeReservedSketch(root *os.Root, name string, identity os.FileInfo) error {
	if identity == nil {
		return errors.New("reserved sketch identity unavailable; leaving entry untouched")
	}
	info, err := root.Lstat(name)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || !os.SameFile(info, identity) {
		return errors.New("reserved sketch entry changed; leaving entry untouched")
	}
	err = root.Remove(name)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}
