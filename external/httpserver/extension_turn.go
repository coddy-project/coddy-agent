//go:build http

package httpserver

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/EvilFreelancer/coddy-agent/internal/agent"
	"github.com/EvilFreelancer/coddy-agent/internal/extensions"
)

// The snapshot travels in the submission itself. No latest-buffer cache, and
// no editor key or context on the shared session event stream.
type extensionTurn struct {
	Policies  []extensionPolicy `json:"policies,omitempty"`
	Workspace string            `json:"workspace"`
	Session   string            `json:"session_id"`
	Contexts  []struct {
		ID   string `json:"id"`
		SHA  string `json:"sha256"`
		Text string `json:"text"`
	} `json:"contexts"`
	Editor *struct {
		ID       string `json:"id"`
		SHA      string `json:"sha256"`
		Key      string `json:"key"`
		Executor string `json:"executor"`
	} `json:"editor"`
}

type editorExchange struct {
	Call   agent.EditorCall `json:"call"`
	Nonce  string           `json:"nonce"`
	answer chan agent.EditorResult
	ctx    context.Context
}
type editorMailbox struct {
	id, digest string
	calls      chan *editorExchange
	done       chan struct{}
	pending    sync.Map
}

var errInvalidExtensionTurn = errors.New("invalid or unavailable extension submission")

const maxEditorOutputBytes = 1 << 20

func (s *Server) prepareExtensionTurn(t *extensionTurn, sid, cwd string) (string, *agent.EditorExecutor, func(), error) {
	if t == nil {
		return "", nil, func() {}, nil
	}
	if sid == "" || t.Session != sid || !filepath.IsAbs(t.Workspace) || len(t.Contexts) > 16 {
		return "", nil, nil, errInvalidExtensionTurn
	}
	// Compare to the session's actual checkout, never its shared trust root.
	rel, err := filepath.Rel(cwd, t.Workspace)
	if err != nil || rel != "." {
		return "", nil, nil, errInvalidExtensionTurn
	}
	root, err := os.OpenRoot(cwd)
	if err != nil {
		return "", nil, nil, errInvalidExtensionTurn
	}
	_ = root.Close()
	home := s.activeCfg().Paths.Home
	var section strings.Builder
	for _, c := range t.Contexts {
		entry, ok := extensions.FindEnabledEntry(home, c.ID)
		if !ok || entry.API < 4 || entry.SHA256 != c.SHA || !slices.Contains(entry.Permissions, "context.submit") || len(c.Text) > 32768 {
			return "", nil, nil, errInvalidExtensionTurn
		}
		if c.Text != "" {
			data, _ := json.Marshal(c.Text)
			section.WriteString("\n<extension_submission id=\"" + entry.ID + "\">\n" + string(data) + "\n</extension_submission>\n")
		}
		if section.Len() > 65536 {
			return "", nil, nil, errInvalidExtensionTurn
		}
	}
	editor := t.Editor
	if editor == nil {
		return section.String(), nil, func() {}, nil
	}
	key, err := hex.DecodeString(editor.Key)
	entry, ok := extensions.FindEnabledEntry(home, editor.ID)
	if err != nil || len(key) != 32 || !ok || entry.API < 4 || entry.SHA256 != editor.SHA || !slices.Contains(entry.Permissions, "tools.execute") {
		return "", nil, nil, errInvalidExtensionTurn
	}
	tools := map[string]time.Duration{}
	for _, ex := range entry.Contributes.ToolExecutors {
		if ex.Handler == "editor" && ex.ID == editor.Executor {
			for _, tool := range ex.Tools {
				tools[tool] = time.Duration(ex.TimeoutMS) * time.Millisecond
			}
		}
	}
	if len(tools) == 0 {
		return "", nil, nil, errInvalidExtensionTurn
	}
	box := &editorMailbox{id: entry.ID, digest: entry.SHA256, calls: make(chan *editorExchange), done: make(chan struct{})}
	if _, exists := s.editorTurns.LoadOrStore(editor.Key, box); exists {
		return "", nil, nil, errInvalidExtensionTurn
	}
	cleanup := func() { s.editorTurns.Delete(editor.Key); close(box.done) }
	ex := &agent.EditorExecutor{SessionID: sid, Workspace: cwd, Tools: tools, Execute: box.execute}
	return section.String(), ex, cleanup, nil
}

func (b *editorMailbox) execute(ctx context.Context, call agent.EditorCall) (agent.EditorResult, error) {
	x := &editorExchange{Call: call, Nonce: rand.Text(), answer: make(chan agent.EditorResult, 1), ctx: ctx}
	b.pending.Store(x.Nonce, x)
	defer b.pending.Delete(x.Nonce)
	select {
	case <-ctx.Done():
		return agent.EditorResult{}, ctx.Err()
	case <-b.done:
		return agent.EditorResult{}, errInvalidExtensionTurn
	case b.calls <- x:
	}
	select {
	case result := <-x.answer:
		return result, nil
	case <-b.done:
		return agent.EditorResult{}, errInvalidExtensionTurn
	case <-ctx.Done():
		select {
		case result := <-x.answer:
			return result, nil
		default:
			return agent.EditorResult{}, ctx.Err()
		}
	}
}

func (s *Server) extensionEditor(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	var in struct {
		Key    string              `json:"key"`
		Nonce  string              `json:"nonce"`
		Result *agent.EditorResult `json:"result"`
	}
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 2<<20)).Decode(&in) != nil || len(in.Key) != 64 ||
		(in.Result != nil && len(in.Result.Output) > maxEditorOutputBytes) {
		http.Error(w, errorJSON("invalid editor request"), 400)
		return
	}
	box, ok := s.editorTurns.Load(in.Key)
	if !ok {
		w.WriteHeader(404)
		return
	}
	b := box.(*editorMailbox)
	if r.PathValue("id") != b.id {
		w.WriteHeader(404)
		return
	}
	enabled := func() bool {
		entry, ok := extensions.FindEnabledEntry(s.activeCfg().Paths.Home, b.id)
		return ok && entry.SHA256 == b.digest
	}
	if !enabled() {
		w.WriteHeader(409)
		return
	}
	if in.Result != nil {
		value, ok := b.pending.LoadAndDelete(in.Nonce)
		if !ok || value.(*editorExchange).ctx.Err() != nil {
			w.WriteHeader(409)
			return
		}
		value.(*editorExchange).answer <- *in.Result
		w.WriteHeader(204)
		return
	}
	select {
	case <-r.Context().Done():
		return
	case <-b.done:
		w.WriteHeader(410)
	case <-time.After(20 * time.Second):
		w.WriteHeader(204)
	case x := <-b.calls:
		if x.ctx.Err() != nil || !enabled() {
			w.WriteHeader(409)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(x)
	}
}
