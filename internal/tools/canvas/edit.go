package canvas

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"strings"
	"sync"

	board "github.com/EvilFreelancer/coddy-agent/internal/canvas"
	"github.com/EvilFreelancer/coddy-agent/internal/llm"
	"github.com/EvilFreelancer/coddy-agent/internal/tooling"
)

const ToolEdit = "canvas_edit"

const sketchGuidance = "For sketches, use question unless the user names a result. In plan and ask mode reply in chat (Mermaid fence for diagrams). "

// EditTool edits a board without replacing its source file through a file tool.
func EditTool() *tooling.Tool {
	return &tooling.Tool{
		Definition: llm.ToolDefinition{
			Name: ToolEdit,
			Description: "Edit an existing .canvas in one write and undo step. Use canvas_show for pages; frame removal and its edges cannot be undone. " +
				sketchGuidance + "Offer applying marks first if over nodes, else best fit (Mermaid card, movable nodes, page, picture). Keep the sketch. Link new results inside a group near it. " +
				"Flat ops: add_node {type,x,y,width?,height?,text?,file?,url?,label?,local?} (group: near ID instead of x,y); add_edge {fromNode,fromSide,toNode,toSide,local?}; patch_node/patch_edge {id,expect,...changes}; clone {clone:[ids],dx,dy}; delete {nodes:[{id,edges:[ids]}],edges:[{id}],frames:[ids],stamp}. Use earlier local names as IDs. Supply original values in expect; report conflicts, never refresh stale marks.",
			InputSchema: map[string]any{
				"type": "object", "additionalProperties": false,
				"properties": map[string]any{
					"file": map[string]any{"type": "string", "description": "The existing .canvas file in the workspace."},
					"ops":  map[string]any{"type": "array", "minItems": 1, "items": map[string]any{"type": "object", "required": []string{"op"}, "properties": map[string]any{"op": map[string]any{"type": "string", "enum": []string{"add_node", "add_edge", "patch_node", "patch_edge", "clone", "delete"}}}}},
				},
				"required": []string{"file", "ops"},
			},
		},
		RequiresPermission: true,
		Execute:            executeEdit,
	}
}

// decodeEdit uses a single strict interpretation for the gate and the writer.
// A duplicate or differently-cased key cannot choose a different target at a
// later stage. Limit nesting before recursing on provider-supplied data.
func decodeEdit(raw string) (string, []board.EditOp, error) {
	if len(raw) > 1024*1024 || !json.Valid([]byte(raw)) {
		return "", nil, errors.New("canvas_edit needs valid JSON of at most 1 MB")
	}
	d := json.NewDecoder(strings.NewReader(raw))
	value, err := uniqueJSON(d, 0)
	if err != nil {
		return "", nil, err
	}
	if _, err := d.Token(); !errors.Is(err, io.EOF) {
		return "", nil, errors.New("expected one canvas_edit object")
	}
	m, ok := value.(map[string]any)
	file, fileOK := m["file"].(string)
	opList, opsOK := m["ops"].([]any)
	if !ok || len(m) != 2 || !fileOK || strings.TrimSpace(file) == "" || !opsOK || len(opList) == 0 {
		return "", nil, errors.New("canvas_edit needs file and a non-empty ops array")
	}
	ops := make([]board.EditOp, 0, len(opList))
	for _, v := range opList {
		m, ok := v.(map[string]any)
		if !ok {
			return "", nil, errors.New("canvas_edit ops must contain objects")
		}
		ops = append(ops, board.EditOp(m))
	}
	return file, ops, nil
}

func uniqueJSON(d *json.Decoder, depth int) (any, error) {
	if depth > 24 {
		return nil, errors.New("canvas_edit arguments are nested too deeply")
	}
	first, err := d.Token()
	if err != nil {
		return nil, err
	}
	switch first {
	case json.Delim('{'):
		m := map[string]any{}
		seen := map[string]bool{}
		for d.More() {
			key, err := d.Token()
			if err != nil {
				return nil, err
			}
			name := key.(string) // json.Valid checked the object's grammar.
			fold := strings.ToLower(name)
			if seen[fold] {
				return nil, fmt.Errorf("duplicate canvas_edit key %q", name)
			}
			seen[fold] = true
			m[name], err = uniqueJSON(d, depth+1)
			if err != nil {
				return nil, err
			}
		}
		_, err := d.Token()
		return m, err
	case json.Delim('['):
		var a []any
		for d.More() {
			v, err := uniqueJSON(d, depth+1)
			if err != nil {
				return nil, err
			}
			a = append(a, v)
		}
		_, err := d.Token()
		return a, err
	default:
		return first, nil
	}
}

type turnKey struct{}
type preparedEditKey struct{}

type snapshotOwnership struct {
	stamp string
	ids   map[string]bool
}

type editTurn struct {
	mu     sync.Mutex
	boards map[string]snapshotOwnership
}

// WithEditTurn starts ownership tracking for a live agent turn only.
func WithEditTurn(ctx context.Context) context.Context {
	return context.WithValue(ctx, turnKey{}, &editTurn{boards: map[string]snapshotOwnership{}})
}

// PreparedEdit holds the one parsed request and snapshot shown to the gate.
type PreparedEdit struct {
	Scope   board.EditScope
	Current bool
	ops     []board.EditOp
	raw     string
}

// GrantKey grants only additions on this canonical board in this session.
func (p *PreparedEdit) GrantKey() string {
	if !p.Scope.OnlyAdds {
		return ""
	}
	return ToolEdit + "|" + filepath.Join(p.Scope.Workspace, filepath.FromSlash(p.Scope.File))
}

func turnBoardKey(ref board.Ref) string {
	return ref.Bundle + "\x00" + filepath.Join(ref.Workspace, filepath.FromSlash(ref.File))
}

// PrepareEdit determines permission requirements before execution.
func PrepareEdit(ctx context.Context, args string, env *tooling.Env) (*PreparedEdit, error) {
	file, ops, err := decodeEdit(args)
	if err != nil {
		return nil, err
	}
	ref, err := refOf(env, file)
	if err != nil {
		return nil, err
	}
	turn, _ := ctx.Value(turnKey{}).(*editTurn)
	scope, err := board.InspectEdit(ref, ops, func(ref board.Ref, stamp, id string) bool {
		if turn == nil {
			return false
		}
		turn.mu.Lock()
		defer turn.mu.Unlock()
		record := turn.boards[turnBoardKey(ref)]
		return record.stamp == stamp && record.ids[id]
	})
	if err != nil {
		return nil, err
	}
	current, err := board.Current(scope.Bundle, scope.Workspace)
	if err != nil {
		return nil, err
	}
	return &PreparedEdit{Scope: scope, Current: current == scope.File, ops: ops, raw: args}, nil
}

// AuthorizeEdit passes the exact in-memory permission decision to execution.
func AuthorizeEdit(ctx context.Context, p *PreparedEdit) context.Context {
	return context.WithValue(ctx, preparedEditKey{}, p)
}

func rememberEdit(ctx context.Context, ref board.Ref, before, after string, added []string) {
	turn, _ := ctx.Value(turnKey{}).(*editTurn)
	if turn == nil || after == "" {
		return
	}
	key := turnBoardKey(ref)
	turn.mu.Lock()
	defer turn.mu.Unlock()
	entry := turn.boards[key]
	if before == "" || entry.stamp != before {
		entry.ids = map[string]bool{}
	}
	for _, id := range added {
		entry.ids[id] = true
	}
	entry.stamp = after
	turn.boards[key] = entry
}

func executeEdit(ctx context.Context, args string, env *tooling.Env) (string, error) {
	p, _ := ctx.Value(preparedEditKey{}).(*PreparedEdit)
	if p == nil || p.raw != args || env == nil || env.EvalScript {
		return "", errors.New("canvas_edit requires its direct agent permission check")
	}
	result, err := board.EditChecked(p.Scope.Ref, p.ops, true, func(b *board.Board, d *board.Document) error {
		return board.CheckEditScope(p.Scope, b, d)
	})
	if err != nil {
		if errors.Is(err, board.ErrEditConflict) {
			return "Canvas edit conflict (409): " + err.Error(), nil
		}
		return "", err
	}
	rememberEdit(ctx, p.Scope.Ref, p.Scope.Stamp, result.Stamp, result.Added)
	if env.RecordFileMutation != nil && result.Stamp != p.Scope.Stamp {
		env.RecordFileMutation(filepath.Join(p.Scope.Workspace, filepath.FromSlash(p.Scope.File)))
	}
	data, err := json.Marshal(result)
	return string(data), err
}
