package canvas

import (
	"bytes"
	"crypto/rand"
	"errors"
	"fmt"
	"maps"
	"slices"
	"sync"

	"github.com/EvilFreelancer/coddy-agent/internal/session"
)

var ErrEditConflict = errors.New("the canvas changed; reload it and retry")

type EditOp map[string]any

type Placement struct {
	X int `json:"x"`
	Y int `json:"y"`
}

type EditResult struct {
	*Placement
	ID       string            `json:"id,omitempty"`
	IDs      map[string]string `json:"ids,omitempty"`
	Stamp    string            `json:"stamp"`
	Revision int64             `json:"revision"`
	Undo     string            `json:"undo,omitempty"`
	Skipped  []string          `json:"skipped,omitempty"`
	Added    []string          `json:"added,omitempty"`
	File     string            `json:"file,omitempty"`
	Over     []string          `json:"over,omitempty"`
	Warning  string            `json:"warning,omitempty"`
}

// Edit applies an entire request under the same lock as frame mutations.
func Edit(ref Ref, ops []EditOp, agent bool) (EditResult, error) {
	return EditChecked(ref, ops, agent, nil)
}

// EditChecked rechecks the permission decision against the locked document.
func EditChecked(ref Ref, ops []EditOp, agent bool, check func(*Board, *Document) error) (EditResult, error) {
	return editDocument(ref, agent, func(b *Board, d *Document, out *EditResult) error {
		if check != nil {
			if err := check(b, d); err != nil {
				return err
			}
		}
		return applyEdits(b, d, ops, out, agent)
	})
}

type documentEdit struct {
	doc           *Document
	ids           map[string]bool
	previous      State
	before, after []byte
	agent         bool
	restore       string
	result        EditResult
	noUndo        bool
	afterCommit   func(*Board)
}

func editDocument(ref Ref, agent bool, fn func(*Board, *Document, *EditResult) error) (EditResult, error) {
	e := &documentEdit{agent: agent}
	return e.run(ref, fn)
}

func (d *Document) editIDs() (map[string]bool, error) {
	ids := make(map[string]bool, len(d.nodes)+len(d.edges))
	for _, list := range [][]object{d.nodes, d.edges} {
		for _, o := range list {
			id := o.str("id")
			if id != "" && ids[id] {
				return nil, fmt.Errorf("duplicate canvas id %q", id)
			}
			ids[id] = true
		}
	}
	return ids, nil
}

func (e *documentEdit) run(ref Ref, fn func(*Board, *Document, *EditResult) error) (EditResult, error) {
	board := Board{edit: e}
	err := mutate(ref, nil, func(b *Board) (string, error) {
		if !b.fileOK {
			return "", fmt.Errorf("cannot edit %s: %s", b.File, b.Error)
		}
		if e.restore != "" {
			entry, ok := history.find(scope(ref, b.File), b.stamp, e.restore)
			if !ok {
				return "", ErrEditConflict
			}
			e.after = entry.before
		} else {
			ids, err := e.doc.editIDs()
			if err != nil {
				return "", err
			}
			e.ids = ids
			if err := fn(b, e.doc, &e.result); err != nil {
				return "", err
			}
			e.after = e.doc.Marshal()
			if len(e.after) > maxDocumentBytes {
				return "", errors.New("canvas edit exceeds the document size limit")
			}
		}
		return "", nil
	}, func() string { return ReasonUpdated }, &board, nil)
	if err != nil {
		return EditResult{}, err
	}
	e.result.Revision = board.Revision
	e.result.Stamp = board.stamp
	return e.result, nil
}

// Keep the chat bookkeeping in step with the board if the final rename fails.
func (e *documentEdit) remember(st State) {
	e.previous = st
	e.previous.Gens = maps.Clone(st.Gens)
	e.previous.Roots = maps.Clone(st.Roots)
}

func (e *documentEdit) commit(b *Board, ref Ref) error {
	if bytes.Equal(e.before, e.after) {
		if e.restore != "" {
			history.remove(e.restore)
		}
		return nil
	}
	before := e.before
	if !e.noUndo && (b.removed || e.doc.migrated) {
		original, err := parseDocument(before)
		if err != nil {
			return err
		}
		// Removing a page revokes its capability. Undo must not bring it back.
		if b.removed {
			for id := range b.read {
				if e.doc.findNode(id) < 0 {
					original.removeNode(id)
				}
			}
		}
		// Migration is permanent even when the edit that triggered it is undone.
		if e.doc.migrated {
			if err := original.migrateAdvanced(); err != nil {
				return err
			}
		}
		before = original.Marshal()
	}
	if err := replaceBoard(b, e.after); err != nil {
		return err
	}
	if e.restore != "" {
		history.remove(e.restore)
	} else if !e.noUndo && !bytes.Equal(before, e.after) {
		e.result.Undo = rand.Text()
		history.add(undoEntry{key: scope(ref, b.File), token: e.result.Undo, before: before, stamp: b.stamp, agent: e.agent})
	}
	return nil
}

// Restore accepts only an opaque, one-use receipt. No caller-supplied JSON
// ever reaches the file through this path, even for an oversized original.
func Restore(ref Ref, token string) (EditResult, error) {
	if token == "" {
		return EditResult{}, ErrEditConflict
	}
	e := &documentEdit{restore: token}
	return e.run(ref, nil)
}

type undoKey struct{ bundle, workspace, file string }

func scope(ref Ref, file string) undoKey {
	return undoKey{session.CanonicalWorkspacePath(ref.Bundle), session.CanonicalWorkspacePath(ref.Workspace), file}
}

type undoEntry struct {
	key          undoKey
	token, stamp string
	before       []byte
	agent        bool
}

// Retain the exact source, including unknown fields and whitespace. The
// process-wide byte limit also bounds edits made by abandoned browser tabs.
type undoHistory struct {
	sync.Mutex
	entries []undoEntry
	size    int
}

var history undoHistory

func (h *undoHistory) add(entry undoEntry) {
	h.Lock()
	defer h.Unlock()
	h.entries = append(h.entries, entry)
	h.size += cap(entry.before)
	for len(h.entries) > 256 || h.size > 64<<20 {
		h.size -= cap(h.entries[0].before)
		h.entries = slices.Delete(h.entries, 0, 1)
	}
}

func (h *undoHistory) remove(token string) {
	h.Lock()
	defer h.Unlock()
	for i, e := range h.entries {
		if e.token == token {
			h.size -= cap(e.before)
			h.entries = slices.Delete(h.entries, i, i+1)
			return
		}
	}
}

func (h *undoHistory) find(key undoKey, stamp, token string) (undoEntry, bool) {
	h.Lock()
	defer h.Unlock()
	for i := len(h.entries) - 1; i >= 0; i-- {
		e := h.entries[i]
		if e.key == key && e.stamp == stamp && (e.token == token || token == "" && e.agent) {
			return e, true
		}
	}
	return undoEntry{}, false
}

// A mixed selection is removed in two requests. Rebase the last receipt
// only on a server-side frame removal, never on a change read from disk.
func (h *undoHistory) forgetFrame(key undoKey, id, before, after string) {
	h.Lock()
	var entry undoEntry
	for i := len(h.entries) - 1; i >= 0; i-- {
		if h.entries[i].key == key && h.entries[i].stamp == before {
			entry = h.entries[i]
			break
		}
	}
	h.Unlock()
	if entry.token == "" {
		return
	}
	d, err := parseDocument(entry.before)
	if err != nil || !d.removeNode(id) {
		return
	}
	h.remove(entry.token)
	entry.before = d.Marshal()
	if contentStamp(entry.before) == after {
		return
	}
	entry.stamp = after
	h.add(entry)
}

// AgentUndo offers a browser the agent's last edit only while it is current.
func AgentUndo(ref Ref, stamp string) string {
	e, _ := history.find(scope(ref, ref.File), stamp, "")
	return e.token
}
