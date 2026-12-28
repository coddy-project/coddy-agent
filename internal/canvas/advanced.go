package canvas

import (
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"slices"
	"strings"
)

const advancedVersion = "1.0-1.0"

// SetStartNode sets or clears the first slide after checking the value the
// viewer saw. It uses the same locking and opaque undo receipt as Edit.
func SetStartNode(ref Ref, op EditOp) (EditResult, error) {
	return editDocument(ref, false, func(_ *Board, d *Document, _ *EditResult) error {
		if err := editKeys(op, "startNode", "expect"); err != nil {
			return err
		}
		expect, err := editExpect(op)
		if err != nil {
			return err
		}
		want, ok := expect["startNode"]
		if !ok || len(expect) != 1 {
			return errors.New("expect must include only startNode")
		}
		value, present := op["startNode"]
		if !present {
			return errors.New("startNode is required")
		}
		meta, err := editChildForWrite(d.top, "metadata")
		if err != nil {
			return err
		}
		if !editMatch(d.presentationMetadata(meta), "startNode", want) {
			return fmt.Errorf("%w: field startNode no longer matches expect", ErrEditConflict)
		}
		if value != nil {
			if _, err := (editOps{d: d}).refNode(value, "startNode"); err != nil {
				return err
			}
		}
		if value == nil && editMatch(meta, "startNode", nil) && want == nil {
			return nil
		}
		if err := d.migrateAdvanced(); err != nil {
			return err
		}
		meta = editChild(d.top, "metadata")
		if value == nil {
			meta.del("startNode")
		} else {
			meta.set("startNode", value)
		}
		d.top.set("metadata", meta)
		return nil
	})
}

func (d *Document) presentationMetadata(meta object) object {
	_, versioned := meta.get("version")
	_, hasStart := meta.get("startNode")
	if versioned || hasStart {
		return meta
	}
	for _, n := range d.nodes {
		if n.str("id") != "" && n.str("type") != "" && editMatch(n, "isStartNode", true) {
			meta = slices.Clone(meta)
			meta.set("startNode", n.str("id"))
			break
		}
	}
	return meta
}

func (d *Document) projectedMetadata() json.RawMessage {
	raw, _ := d.top.get("metadata")
	meta, err := editChildForWrite(d.top, "metadata")
	if err != nil {
		return raw
	}
	projected := d.presentationMetadata(meta)
	if len(projected) == len(meta) {
		return raw
	}
	encoded, _ := encodeJSON(projected)
	return encoded
}

func advancedCollapsed(n object, legacy bool) *bool {
	if n.str("type") != NodeGroup {
		return nil
	}
	if raw, ok := n.get("collapsed"); ok {
		var value *bool
		_ = json.Unmarshal(raw, &value)
		return value
	}
	if legacy && editMatch(n, "isCollapsed", true) {
		value := true
		return &value
	}
	return nil
}

// migrateAdvanced leaves already-versioned files alone. On a legacy board,
// no point at which the edit can fail comes after migration starts.
func (d *Document) checkAdvancedMigration() (object, bool, error) {
	meta, err := editChildForWrite(d.top, "metadata")
	if err != nil {
		return nil, false, err
	}
	if _, versioned := meta.get("version"); versioned {
		return meta, false, nil
	}
	if hasLegacyPortal(d.top) || slices.ContainsFunc(d.nodes, hasLegacyPortal) || slices.ContainsFunc(d.edges, hasLegacyPortal) {
		return nil, false, fmt.Errorf("%w: open this board once in Obsidian to migrate its portals", ErrEditConflict)
	}
	return meta, true, nil
}

func (d *Document) migrateAdvanced() error {
	meta, migrate, err := d.checkAdvancedMigration()
	if err != nil || !migrate {
		return err
	}
	_, hasMeta := d.top.get("metadata")
	meta = d.presentationMetadata(meta)
	if hasMeta {
		meta.set("version", advancedVersion)
	} else {
		var ordered object
		ordered.set("version", advancedVersion)
		ordered.set("frontmatter", object{})
		meta = append(ordered, meta...)
		if _, hasEdges := d.top.get("edges"); !hasEdges {
			d.top.set("edges", []object{})
		}
	}
	d.top.set("metadata", meta)
	for i := range d.nodes {
		n := &d.nodes[i]
		if _, ok := n.get("isCollapsed"); ok {
			if _, has := n.get("collapsed"); !has && n.str("type") == NodeGroup && editMatch(*n, "isCollapsed", true) {
				n.set("collapsed", true)
			}
			n.del("isCollapsed")
			n.obsidianOrder()
		}
		n.del("isStartNode")
	}
	d.migrated = true
	return nil
}

func hasLegacyPortal(o object) bool {
	_, portal := o.get("portalToFile")
	_, edges := o.get("edgesToNodeFromPortal")
	return portal || edges
}

func (d *Document) advancedEdit() error {
	if d.advancedWrite {
		return nil
	}
	_, migrate, err := d.checkAdvancedMigration()
	if err == nil {
		d.advancedWrite = migrate
	}
	return err
}

func advancedZIndex(n object) *float64 {
	raw, ok := n.get("zIndex")
	if !ok {
		return nil
	}
	var value *float64
	if json.Unmarshal(raw, &value) != nil {
		return nil
	}
	return value
}

// advancedRanks visits the nodes in file order before assigning compact,
// one-based ranks. The raw z-index cannot escape a UI layer's stacking band.
func advancedRanks(nodes []object) []int {
	type orderedNode struct {
		index int
		z     float64
	}
	order := make([]orderedNode, len(nodes))
	counter := float64(1)
	for i, n := range nodes {
		z := counter + 1
		if explicit := advancedZIndex(n); explicit != nil {
			z = *explicit
		}
		counter = max(counter, z)
		order[i] = orderedNode{index: i, z: z}
	}
	slices.SortStableFunc(order, func(a, b orderedNode) int {
		if a.z < b.z {
			return -1
		}
		if a.z > b.z {
			return 1
		}
		return 0
	})
	ranks := make([]int, len(nodes))
	for i, n := range order {
		ranks[n.index] = i + 1
	}
	return ranks
}

func backgroundImageExtension(name string) bool {
	switch strings.ToLower(path.Ext(name)) {
	case ".avif", ".bmp", ".gif", ".ico", ".jpeg", ".jpg", ".png", ".svg", ".webp":
		return true
	}
	return false
}
