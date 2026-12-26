package canvas

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"sort"
	"strings"

	"github.com/EvilFreelancer/coddy-agent/internal/webfs"
)

const (
	editPosition = 100000
	editNodeSize = 20000
)

// editOps works on the transaction's private document; the caller commits it
// only if every operation succeeds.
type editOps struct {
	b          *Board
	d          *Document
	out        *EditResult
	local      map[string]string
	usedIDs    map[string]bool
	cloneBytes int
	agent      bool
}

func applyEdits(b *Board, d *Document, ops []EditOp, out *EditResult, agent bool) error {
	if len(ops) == 0 || len(ops) > MaxNodeChanges {
		return fmt.Errorf("provide 1 to %d edit operations", MaxNodeChanges)
	}
	var ids map[string]bool
	if b.edit != nil {
		ids = b.edit.ids
	}
	if ids == nil {
		var err error
		ids, err = d.editIDs()
		if err != nil {
			return err
		}
	}
	e := editOps{b: b, d: d, out: out, local: make(map[string]string), usedIDs: ids, agent: agent}
	for i, op := range ops {
		var err error
		switch op["op"] {
		case "add_node":
			err = e.addNode(op)
		case "add_edge":
			err = e.addEdge(op)
		case "patch_node":
			err = e.patchNode(op)
		case "patch_edge":
			err = e.patchEdge(op)
		case "clone":
			err = e.clone(op)
		case "delete":
			err = e.delete(op)
		default:
			err = errors.New("unknown op")
		}
		if err != nil {
			return fmt.Errorf("canvas edit operation %d: %w", i+1, err)
		}
	}
	if d.advancedWrite {
		return d.migrateAdvanced()
	}
	return nil
}

func editKeys(op map[string]any, keys ...string) error {
	for key := range op {
		if !slices.Contains(keys, key) {
			return fmt.Errorf("unexpected field %q", key)
		}
	}
	return nil
}

func editString(v any, key string, limit int) (string, error) {
	s, ok := v.(string)
	if !ok || (limit != 0 && len(s) > limit) {
		return "", fmt.Errorf("invalid %s", key)
	}
	return s, nil
}

func editInt(v any, key string) (int, error) {
	// Use one bound across architectures, including 32-bit builds, before
	// converting from the JSON decoder's float64.
	switch n := v.(type) {
	case float64:
		if n >= math.MinInt32 && n <= math.MaxInt32 && n == math.Trunc(n) {
			return int(n), nil
		}
	case int:
		if n >= math.MinInt32 && n <= math.MaxInt32 {
			return n, nil
		}
	}
	return 0, fmt.Errorf("%s must be an integer", key)
}

func (e editOps) ref(v any, key string) (string, error) {
	id, err := editString(v, key, 1024)
	if err != nil || id == "" {
		return "", fmt.Errorf("%s must name an id", key)
	}
	if dest, ok := e.local[id]; ok {
		return dest, nil
	}
	return id, nil
}

func (e editOps) refNode(v any, key string) (string, error) {
	id, err := e.ref(v, key)
	if err == nil {
		if i := e.d.findNode(id); i < 0 || e.d.nodes[i].str("type") == "" {
			err = fmt.Errorf("%s: node %q is not on the canvas", key, id)
		}
	}
	return id, err
}

func (e editOps) newID() string {
	for {
		id := newNodeID()
		if !e.usedIDs[id] {
			e.usedIDs[id] = true
			return id
		}
	}
}

func (e editOps) saveLocal(op EditOp, id string) error {
	if v, ok := op["local"]; ok {
		name, _ := v.(string)
		if !frameIDRe.MatchString(name) || e.usedIDs[name] {
			return errors.New("local must be a new id made of letters, digits, - or _ (at most 64)")
		}
		e.local[name] = id
		e.usedIDs[name] = true
		e.saveID(name, id)
	}
	return nil
}

func (e editOps) saveID(key, id string) {
	if e.out.IDs == nil {
		e.out.IDs = make(map[string]string)
	}
	e.out.IDs[key] = id
}

func (e editOps) added(id string) { e.out.Added = append(e.out.Added, id) }

func pageNode(n object) bool { return n.str("type") == NodeFile && webfs.IsHTML(n.str("file")) }

func (e editOps) pageReference(n object) bool {
	if pageNode(n) {
		return true
	}
	if n.str("type") != NodeFile || n.str("file") == "" {
		return false
	}
	realWS, err := filepath.EvalSymlinks(e.b.Workspace)
	if err != nil {
		return false
	}
	file, err := insideWorkspace(e.b.Workspace, realWS, n.str("file"))
	return err == nil && webfs.IsHTML(file)
}

func (e editOps) file(value string) (string, error) {
	value = strings.TrimSpace(value)
	if webfs.IsHTML(value) {
		return "", errors.New("use canvas_show to add or change a page")
	}
	if value == "" || webfs.HasDotSegment(value) {
		return "", errors.New("file must name a non-hidden workspace file")
	}
	realWS, err := filepath.EvalSymlinks(e.b.Workspace)
	if err != nil {
		return "", fmt.Errorf("working directory: %w", err)
	}
	rel, err := insideWorkspace(e.b.Workspace, realWS, value)
	if err != nil {
		return "", err
	}
	if webfs.IsHTML(rel) {
		return "", errors.New("use canvas_show to add or change a page")
	}
	info, err := os.Stat(filepath.Join(realWS, filepath.FromSlash(rel)))
	if err != nil || !info.Mode().IsRegular() {
		return "", errors.New("file must name a regular workspace file")
	}
	return rel, nil
}

var editHexColor = regexp.MustCompile(`^#([0-9a-fA-F]{3}|[0-9a-fA-F]{6})$`)

type editField struct {
	key      string
	limit    int
	required bool
	choices  []string
}

func (e editOps) setField(o *object, value any, f editField) error {
	if value == nil && !f.required {
		o.del(f.key)
		return nil
	}
	s, err := editString(value, f.key, f.limit)
	if err != nil {
		return err
	}
	if f.choices != nil && !slices.Contains(f.choices, s) {
		return fmt.Errorf("invalid %s %q", f.key, s)
	}
	switch f.key {
	case "file":
		s, err = e.file(s)
		if err != nil {
			return err
		}
	case "url":
		u, err := url.Parse(s)
		if err != nil || u.Hostname() == "" || !slices.Contains([]string{"http", "https"}, u.Scheme) {
			return errors.New("url must be an http or https address with a host")
		}
	case "color":
		if !slices.Contains([]string{"1", "2", "3", "4", "5", "6"}, s) && !editHexColor.MatchString(s) {
			return errors.New("color must be 1 through 6, #rgb or #rrggbb")
		}
	}
	o.set(f.key, s)
	return nil
}

var editColor = editField{key: "color", limit: 7}
var editLabel = editField{key: "label", limit: maxReportText}
var editSides = []string{"top", "right", "bottom", "left"}
var editEnds = []string{"none", "arrow"}

func editNodeFields(typ string) []editField {
	fields := []editField{editColor}
	switch typ {
	case NodeText:
		return append(fields, editField{key: "text", limit: maxItemText, required: true})
	case NodeFile:
		return append(fields, editField{key: "file", limit: 4096, required: true})
	case NodeLink:
		return append(fields, editField{key: "url", limit: 8192, required: true})
	case NodeGroup:
		return append(fields, editLabel)
	default:
		return nil
	}
}

var editEdgeFields = []editField{
	{key: "fromSide", required: true, choices: editSides}, {key: "toSide", required: true, choices: editSides},
	{key: "fromEnd", choices: editEnds}, {key: "toEnd", choices: editEnds}, editColor, editLabel,
}

func editFieldKeys(fields []editField, base ...string) []string {
	for _, f := range fields {
		base = append(base, f.key)
	}
	return base
}

func editExpect(op map[string]any) (map[string]any, error) {
	value, present := op["expect"]
	if !present {
		return nil, nil
	}
	expect, ok := value.(map[string]any)
	if !ok || expect == nil {
		return nil, errors.New("expect must be an object")
	}
	return expect, nil
}

func editMatch(o object, key string, want any) bool {
	raw, present := o.get(key)
	if !present {
		// Imported blank cards may omit text; the editor reads them as empty.
		return want == nil || (key == "text" && want == "" && o.str("type") == NodeText)
	}
	var got any
	if json.Unmarshal(raw, &got) != nil {
		return false
	}
	// GET omits empty optional labels, so the browser expects null for both.
	if key == "label" && want == nil && got == "" {
		return true
	}
	if n, ok := want.(int); ok {
		want = float64(n)
	}
	return reflect.DeepEqual(got, want)
}

func editCheckExpect(o object, expect map[string]any) error {
	for key, want := range expect {
		actual := o
		attr, nested := strings.CutPrefix(key, "styleAttributes.")
		if nested {
			actual = editChild(o, "styleAttributes")
			key = attr
		}
		if !editMatch(actual, key, want) {
			return fmt.Errorf("%w: %q field %q no longer matches expect", ErrEditConflict, o.str("id"), key)
		}
	}
	return nil
}

func (e editOps) setFields(o *object, op EditOp, fields []editField, expect map[string]any, patch bool) error {
	for _, f := range fields {
		v, ok := op[f.key]
		if !ok {
			continue
		}
		if patch {
			if _, present := expect[f.key]; !present {
				return fmt.Errorf("expect must include %q", f.key)
			}
		}
		if err := e.setField(o, v, f); err != nil {
			return err
		}
	}
	return nil
}

func (e editOps) addNode(op EditOp) error {
	typ, _ := op["type"].(string)
	fields := editNodeFields(typ)
	if fields == nil {
		return errors.New("type must be text, file, link or group")
	}
	if err := editKeys(op, editFieldKeys(fields, "op", "type", "local", "x", "y", "width", "height", "edge", "near", "styleAttributes")...); err != nil {
		return err
	}
	w, h := 400, 300
	if typ == NodeText {
		w, h = 260, 140
	}
	var err error
	if v, ok := op["width"]; ok {
		if w, err = editInt(v, "width"); err != nil {
			return err
		}
	}
	if v, ok := op["height"]; ok {
		if h, err = editInt(v, "height"); err != nil {
			return err
		}
	}
	w, h = clamp(w, 60, editNodeSize), clamp(h, 40, editNodeSize)
	var x, y int
	if near, present := op["near"]; present {
		if typ != NodeGroup {
			return errors.New("near is only for a group")
		}
		for _, key := range []string{"width", "height"} {
			if _, ok := op[key]; !ok {
				return fmt.Errorf("near requires %s", key)
			}
		}
		for _, key := range []string{"x", "y"} {
			if _, ok := op[key]; ok {
				return fmt.Errorf("near cannot be combined with %s", key)
			}
		}
		id, err := e.refNode(near, "near")
		if err != nil {
			return err
		}
		x, y, err = e.near(e.d.nodes[e.d.findNode(id)], w, h)
		if err != nil {
			return err
		}
		e.out.Placement = &Placement{X: x, Y: y}
	} else {
		if x, err = editInt(op["x"], "x"); err != nil {
			return err
		}
		if y, err = editInt(op["y"], "y"); err != nil {
			return err
		}
		x, y = clamp(x, -editPosition, editPosition), clamp(y, -editPosition, editPosition)
	}
	id := e.newID()
	var n object
	n.set("id", id)
	n.set("type", typ)
	switch typ {
	case NodeText:
		n.set("text", "")
	case NodeFile, NodeLink:
		key := typ
		if typ == NodeLink {
			key = "url"
		}
		if _, ok := op[key]; !ok {
			return fmt.Errorf("%s is required", key)
		}
	}
	if err := e.setFields(&n, op, fields, nil, false); err != nil {
		return err
	}
	if err := e.style(&n, op, nodeEditStyles, nil, false); err != nil {
		return err
	}
	n.set("x", x)
	n.set("y", y)
	n.set("width", w)
	n.set("height", h)
	n.obsidianOrder()
	var expansion EditOp
	if v, ok := op["edge"]; ok {
		body, ok := v.(map[string]any)
		if !ok || body == nil {
			return errors.New("edge must be an object")
		}
		if err := editKeys(body, "from", "fromSide"); err != nil {
			return err
		}
		from, err := e.refNode(body["from"], "edge.from")
		if err != nil {
			return err
		}
		side, _ := body["fromSide"].(string)
		index := slices.Index(editSides, side)
		if index < 0 {
			return errors.New("invalid edge.fromSide")
		}
		expansion = EditOp{"fromNode": from, "fromSide": side, "toNode": id, "toSide": editSides[(index+2)%4]}
	}
	if err := e.saveLocal(op, id); err != nil {
		return err
	}
	e.d.nodes = append(e.d.nodes, n)
	e.added(id)
	if expansion != nil {
		if err := e.addEdge(expansion); err != nil {
			return err
		}
	}
	e.out.ID = id
	return nil
}

func (e editOps) addEdge(op EditOp) error {
	if err := editKeys(op, editFieldKeys(editEdgeFields, "op", "local", "fromNode", "toNode", "styleAttributes")...); err != nil {
		return err
	}
	from, err := e.refNode(op["fromNode"], "fromNode")
	if err != nil {
		return err
	}
	to, err := e.refNode(op["toNode"], "toNode")
	if err != nil {
		return err
	}
	for _, k := range []string{"fromSide", "toSide"} {
		if s, ok := op[k].(string); !ok || !slices.Contains(editSides, s) {
			return fmt.Errorf("invalid %s", k)
		}
	}
	id := e.newID()
	var edge object
	edge.set("id", id)
	edge.set("fromNode", from)
	edge.set("fromSide", op["fromSide"])
	edge.set("toNode", to)
	edge.set("toSide", op["toSide"])
	if err := e.setFields(&edge, op, editEdgeFields, nil, false); err != nil {
		return err
	}
	if err := e.style(&edge, op, edgeEditStyles, nil, false); err != nil {
		return err
	}
	if err := e.saveLocal(op, id); err != nil {
		return err
	}
	e.d.edges = append(e.d.edges, edge)
	e.out.ID = id
	e.added(id)
	return nil
}

func (e editOps) patchNode(op EditOp) error {
	id, err := e.ref(op["id"], "id")
	if err != nil {
		return err
	}
	i := e.d.findNode(id)
	if i < 0 {
		return fmt.Errorf("%w: %w: %s", ErrEditConflict, ErrFrameNotFound, id)
	}
	n := slices.Clone(e.d.nodes[i])
	fields := editNodeFields(n.str("type"))
	if fields == nil {
		return fmt.Errorf("unknown node type %q for %q", n.str("type"), id)
	}
	if err := editKeys(op, editFieldKeys(fields, "op", "id", "expect", "x", "y", "width", "height", "device", "styleAttributes", "collapsed")...); err != nil {
		return err
	}
	if _, change := op["file"]; change && e.pageReference(n) {
		return errors.New("use canvas_show to change a page")
	}
	expect, err := editExpect(op)
	if err != nil {
		return err
	}
	comparison := n
	_, versioned := editChild(e.d.top, "metadata").get("version")
	if _, has := n.get("collapsed"); !has && advancedCollapsed(n, !versioned) != nil {
		comparison = slices.Clone(n)
		comparison.set("collapsed", true)
	}
	if err := editCheckExpect(comparison, expect); err != nil {
		return err
	}
	if value, present := op["collapsed"]; present {
		if n.str("type") != NodeGroup {
			return errors.New("collapsed is only for a group")
		}
		if _, present := expect["collapsed"]; !present {
			return errors.New("expect must include collapsed")
		}
		if collapsed, ok := value.(bool); value != nil && (!ok || !collapsed) {
			return errors.New("collapsed must be true or null")
		}
		if value != nil || advancedCollapsed(n, !versioned) != nil {
			if err := e.d.advancedEdit(); err != nil {
				return err
			}
		}
		if value == nil {
			n.del("collapsed")
		} else {
			n.set("collapsed", true)
		}
		if !versioned {
			n.del("isCollapsed")
		}
	}
	if err := e.setFields(&n, op, fields, expect, true); err != nil {
		return err
	}
	if err := e.style(&n, op, nodeEditStyles, expect, true); err != nil {
		return err
	}
	if err := e.patchGeometry(&n, op); err != nil {
		return err
	}
	n.obsidianOrder()
	e.d.nodes[i] = n
	return nil
}

func (e editOps) patchEdge(op EditOp) error {
	if err := editKeys(op, editFieldKeys(editEdgeFields, "op", "id", "expect", "styleAttributes")...); err != nil {
		return err
	}
	id, err := e.ref(op["id"], "id")
	if err != nil {
		return err
	}
	i := e.d.findEdge(id)
	if i < 0 {
		return fmt.Errorf("%w: edge %q is not on the canvas", ErrEditConflict, id)
	}
	expect, err := editExpect(op)
	if err != nil {
		return err
	}
	edge := slices.Clone(e.d.edges[i])
	if err := editCheckExpect(edge, expect); err != nil {
		return err
	}
	if err := e.setFields(&edge, op, editEdgeFields, expect, true); err != nil {
		return err
	}
	if err := e.style(&edge, op, edgeEditStyles, expect, true); err != nil {
		return err
	}
	e.d.edges[i] = edge
	return nil
}

func editChild(o object, key string) object {
	child, _ := editChildForWrite(o, key)
	return child
}

func editChildForWrite(o object, key string) (object, error) {
	var child object
	if raw, ok := o.get(key); ok && json.Unmarshal(raw, &child) != nil {
		return nil, fmt.Errorf("stored %s must be an object", key)
	}
	return child, nil
}

var nodeEditStyles = map[string][]string{
	"shape":  {"rectangle", "pill", "diamond", "parallelogram", "circle", "predefined-process", "document", "database"},
	"border": {"solid", "dashed", "dotted", "invisible"}, "textAlign": {"left", "center", "right"},
}

var edgeEditStyles = map[string][]string{
	"path":              {"solid", "long-dashed", "short-dashed", "dotted"},
	"arrow":             {"triangle", "triangle-outline", "thin-triangle", "halved-triangle", "diamond", "diamond-outline", "circle", "circle-outline", "blunt"},
	"pathfindingMethod": {"bezier", "direct", "square", "a-star"},
}

func (e editOps) style(o *object, op EditOp, allowed map[string][]string, expect map[string]any, patch bool) error {
	v, present := op["styleAttributes"]
	if !present {
		return nil
	}
	prior, err := editChildForWrite(*o, "styleAttributes")
	if err != nil {
		return err
	}
	_, whole := expect["styleAttributes"]
	if v == nil {
		if patch && !whole {
			return errors.New("expect must include styleAttributes")
		}
		o.del("styleAttributes")
		return nil
	}
	attrs, ok := v.(map[string]any)
	if !ok || attrs == nil {
		return errors.New("styleAttributes must be an object")
	}
	var keys []string
	for key := range attrs {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		val, choices := attrs[key], allowed[key]
		s, str := val.(string)
		if choices == nil || (val != nil && (!str || !slices.Contains(choices, s))) {
			return fmt.Errorf("invalid styleAttributes.%s", key)
		}
		if patch && !whole {
			if _, ok := expect["styleAttributes."+key]; !ok {
				return fmt.Errorf("expect must include styleAttributes.%s", key)
			}
		}
		if val == nil {
			prior.del(key)
		} else {
			prior.set(key, s)
		}
	}
	if len(prior) == 0 {
		o.del("styleAttributes")
	} else {
		if err := e.d.advancedEdit(); err != nil {
			return err
		}
		o.set("styleAttributes", prior)
	}
	return nil
}
