package canvas

import (
	"encoding/hex"
	"fmt"
	"path/filepath"
)

// EditScope is the board snapshot and impact a permission decision applies to.
type EditScope struct {
	Ref
	Stamp          string
	RequireCurrent bool
	OnlyAdds       bool
	Changes        bool // The call changes an object not owned by this turn.
	Removes        bool // The call removes an object not owned by this turn.
}

// InspectEdit resolves and reads the exact file targeted by a tool call. Owned
// ids are recognized only if the caller's turn still has this exact snapshot.
func InspectEdit(ref Ref, ops []EditOp, owned func(Ref, string, string) bool) (EditScope, error) {
	if len(ops) == 0 || len(ops) > MaxNodeChanges {
		return EditScope{}, fmt.Errorf("expected 1 to %d canvas operations", MaxNodeChanges)
	}
	workspace, err := filepath.EvalSymlinks(ref.Workspace)
	if err != nil {
		return EditScope{}, err
	}
	ref.Workspace = workspace
	file, err := resolveCanvasFile(workspace, ref.File, true)
	if err != nil {
		return EditScope{}, err
	}
	ref.File = file
	b := Board{File: file, Workspace: workspace, edit: &documentEdit{}}
	readBoardFile(&b)
	if !b.fileOK {
		return EditScope{}, fmt.Errorf("%s cannot be read: %s", file, b.Error)
	}
	s := EditScope{Ref: ref, Stamp: FileStamp(b), OnlyAdds: true}
	d := b.edit.doc
	isOwned := func(id string) bool { return id != "" && owned != nil && owned(ref, s.Stamp, id) }
	locals := map[string]string{}
	dropNodes := map[string]bool{}
	dropLocalNodes := false
	for _, op := range ops {
		typ, _ := op["op"].(string)
		id, _ := op["id"].(string)
		switch typ {
		case "add_node", "add_edge":
			if local, ok := op["local"].(string); ok && frameIDRe.MatchString(local) && locals[local] == "" && d.findNode(local) < 0 && d.findEdge(local) < 0 {
				if typ == "add_node" {
					locals[local] = "nodes"
				} else {
					locals[local] = "edges"
				}
			}
		case "clone":
		case "patch_node", "patch_edge":
			s.OnlyAdds = false
			local := (typ == "patch_node" && locals[id] == "nodes") || (typ == "patch_edge" && locals[id] == "edges")
			if !isOwned(id) && !local {
				s.Changes = true
			}
		case "delete":
			s.OnlyAdds = false
			for _, key := range []string{"nodes", "edges", "frames"} {
				entries, _ := op[key].([]any)
				for _, entry := range entries {
					var id string
					if key == "frames" {
						id, _ = entry.(string)
					} else if target, ok := entry.(map[string]any); ok {
						id, _ = target["id"].(string)
					}
					if locals[id] == key {
						// The writer uses the generated ID, not the alias spelling.
						dropLocalNodes = dropLocalNodes || key == "nodes"
						continue
					}
					if !isOwned(id) {
						s.Removes = true
					}
					if key != "edges" {
						dropNodes[id] = true
					}
				}
			}
		default:
			return EditScope{}, fmt.Errorf("unknown canvas operation %q", typ)
		}
	}
	if !s.Removes && (len(dropNodes) > 0 || dropLocalNodes) {
		// A generated ID cannot collide with an existing object, but a
		// dangling edge may already name an ID that the generator can pick.
		var nodeIDs map[string]bool
		if dropLocalNodes {
			nodeIDs = make(map[string]bool, len(d.nodes))
			for _, n := range d.nodes {
				nodeIDs[n.str("id")] = true
			}
		}
		for _, edge := range d.edges {
			from, to := edge.str("fromNode"), edge.str("toNode")
			if (dropNodes[from] || dropNodes[to] || (dropLocalNodes && (canMatchGeneratedID(from, nodeIDs) || canMatchGeneratedID(to, nodeIDs)))) && !isOwned(edge.str("id")) {
				s.Removes = true
				break
			}
		}
	}
	return s, nil
}

func canMatchGeneratedID(id string, nodeIDs map[string]bool) bool {
	var raw [8]byte // newNodeID encodes eight bytes as hexadecimal.
	if len(id) != hex.EncodedLen(len(raw)) || nodeIDs[id] {
		return false
	}
	_, err := hex.Decode(raw[:], []byte(id))
	return err == nil
}

// CheckEditScope is called under the writer's file lock, before any mutation.
func CheckEditScope(s EditScope, b *Board, _ *Document) error {
	if b.File != s.File || FileStamp(*b) != s.Stamp || (s.RequireCurrent && b.state.Current != s.File) {
		return ErrEditConflict
	}
	return nil
}
