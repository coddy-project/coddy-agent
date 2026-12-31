package session

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/EvilFreelancer/coddy-agent/internal/bgtask"
	"github.com/EvilFreelancer/coddy-agent/internal/llm"
)

func (b portableBinding) undo(ctx context.Context, root *os.Root, rows []llm.Message, artifacts map[string]Artifact) error {
	const snapshot = rewindUndoDirName + "/snapshot.json"
	const tailFile = rewindUndoDirName + "/tail.json"
	var snap rewindUndoSnapshot
	var tail rewindUndoTail
	snapshotErr := readPortableJSON(ctx, root, snapshot, &snap)
	tailErr := readPortableJSON(ctx, root, tailFile, &tail)
	if errors.Is(snapshotErr, fs.ErrNotExist) && errors.Is(tailErr, fs.ErrNotExist) {
		return nil
	}
	if snapshotErr != nil || tailErr != nil {
		return errors.Join(snapshotErr, tailErr)
	}
	// The digest covers content, roles, compaction flags and tool ids, none
	// of which are rebound. Never legitimize a mismatched prefix by rehashing it.
	if snap.BaseLen < 0 || snap.BaseLen > len(rows) || snap.UserMessageIndex < 0 || snap.PrefixDigest != prefixDigest(rows[:snap.BaseLen]) || len(tail.Messages) == 0 {
		return errors.New("invalid rewind snapshot or tail")
	}
	if err := b.messages(ctx, root, tail.Messages, artifacts); err != nil {
		return fmt.Errorf("%s: %w", tailFile, err)
	}
	if err := b.writeJSON(root, snapshot, snap); err != nil {
		return err
	}
	return b.writeJSON(root, tailFile, tail)
}

func (b portableBinding) records(ctx context.Context, root *os.Root, artifacts map[string]Artifact) error {
	for _, dir := range []string{"background", toolCallsDirName, rewindUndoDirName + "/" + toolCallsDirName} {
		entries, err := fs.ReadDir(root.FS(), dir)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		for _, e := range entries {
			if !e.IsDir() {
				continue
			}
			path := filepath.Join(dir, e.Name(), "meta.json")
			if dir == "background" {
				err = b.background(ctx, root, path, e.Name())
			} else {
				err = b.toolRecord(ctx, root, path, e.Name(), artifacts)
			}
			if err != nil {
				return fmt.Errorf("%s: %w", path, err)
			}
		}
	}
	return nil
}

func (b portableBinding) background(ctx context.Context, root *os.Root, path, id string) error {
	var task bgtask.Snapshot
	if err := readPortableJSON(ctx, root, path, &task); err != nil {
		return err
	}
	number, err := strconv.ParseUint(strings.TrimPrefix(id, "bg_"), 10, 31)
	if err != nil || number == 0 || !strings.HasPrefix(id, "bg_") || task.ID != id {
		return errors.New("invalid background task id")
	}
	if task.SessionID != "" && b.IDs[task.SessionID] != b.ID {
		return errors.New("wrong background task session")
	}
	switch task.Status {
	case bgtask.StatusQueued, bgtask.StatusRunning:
		if b.Export {
			return ErrSessionTurnBusy
		}
		task.Status = bgtask.StatusStopped
	case bgtask.StatusOrphaned, bgtask.StatusSucceeded, bgtask.StatusFailed, bgtask.StatusTimedOut, bgtask.StatusStopped:
	default:
		return errors.New("invalid background task status")
	}
	task.SessionID = b.ID
	if b.merge != nil {
		task.ID = b.merge.tasks[id]
	}
	task.PID = 0
	task.CWD, task.URL = "", ""
	task.NotifyOnFinish, task.WokeAgent = false, false
	if task.Agent != nil {
		task.Agent.Worktree, task.Agent.Branch = "", ""
		if old := task.Agent.SessionID; old != "" {
			next, ok := b.Children[old]
			if !ok || next == b.ID {
				return errors.New("invalid child session reference")
			}
			task.Agent.SessionID = next
		}
	}
	return b.writeJSON(root, path, task)
}

func (b portableBinding) toolRecord(ctx context.Context, root *os.Root, path, id string, artifacts map[string]Artifact) error {
	var call ToolCallMeta
	// Partial tool calls may have only args.json or result.md.
	if err := readPortableJSON(ctx, root, path, &call); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return err
	}
	if call.Version != toolCallMetaVersion || call.ToolCallID == "" || ToolCallDirName(call.ToolCallID) != id {
		return errors.New("invalid tool call identity")
	}
	if b.merge != nil {
		call.ToolCallID = b.merge.callID(call.ToolCallID)
	}
	for _, raw := range []*json.RawMessage{&call.Display, &call.Data} {
		if len(*raw) == 0 {
			continue
		}
		var value any
		decoder := json.NewDecoder(bytes.NewReader(*raw))
		decoder.UseNumber()
		if err := decoder.Decode(&value); err != nil {
			return err
		}
		if err := b.toolReferences(root, artifacts, value, 0); err != nil {
			return err
		}
		data, err := json.Marshal(value)
		if err != nil {
			return err
		}
		*raw = data
	}
	return b.writeJSON(root, path, call)
}

// Only structured fields are links. In particular never substitute in tool
// output, markdown, quoted JSON strings, or arbitrary extension text.
func (b portableBinding) toolReferences(root *os.Root, artifacts map[string]Artifact, value any, depth int) error {
	if depth > 64 {
		return errors.New("tool metadata nesting limit exceeded")
	}
	switch v := value.(type) {
	case []any:
		for _, child := range v {
			if err := b.toolReferences(root, artifacts, child, depth+1); err != nil {
				return err
			}
		}
	case map[string]any:
		for key, child := range v {
			if s, ok := child.(string); ok {
				switch key {
				case "task_id", "taskId", "background_task_id":
					if b.merge != nil {
						v[key] = b.merge.tasks[s]
					}
				case "tool_call_id", "toolCallId":
					if b.merge != nil {
						v[key] = b.merge.callID(s)
					}
				case "session_id", "sessionId", "parent_session_id", "parentSessionId", "child_session_id", "childSessionId":
					v[key] = b.IDs[s]
				case "url", "href", "preview_url", "previewUrl", "download_url", "downloadUrl", "reveal_url", "revealUrl":
					if strings.HasPrefix(s, "/coddy/sessions/") {
						link, err := b.sessionLink(root, artifacts, s)
						if err != nil {
							return err
						}
						v[key] = link
					}
				}
			} else if err := b.toolReferences(root, artifacts, child, depth+1); err != nil {
				return err
			}
		}
	}
	return nil
}

func (b portableBinding) sessionLink(root *os.Root, artifacts map[string]Artifact, link string) (string, error) {
	u, err := url.ParseRequestURI(link)
	if err != nil || !fs.ValidPath(strings.TrimPrefix(u.Path, "/")) || strings.ContainsAny(u.Path, "\\:\x00") {
		return "", errors.New("invalid session link")
	}
	id, route, _ := strings.Cut(strings.TrimPrefix(u.Path, "/coddy/sessions/"), "/")
	next, ok := b.IDs[id]
	if !ok {
		return "", nil
	}
	// Only this bundle is open. Siblings and children have their own pass.
	if next == b.ID {
		switch kind, name, _ := strings.Cut(route, "/"); kind {
		case "assets":
			name, preview := strings.CutSuffix(name, "/thumbnail")
			if name == "" || strings.Contains(name, "/") {
				return "", errors.New("invalid asset link")
			}
			if err := portableRegular(root, "assets/"+name); err != nil {
				return "", err
			}
			if b.merge != nil {
				route = b.merge.path("assets/" + name)
				if preview {
					route += "/thumbnail"
				}
			}
			if preview {
				if err := portableRegular(root, "assets/thumbnails/"+name+".png"); err != nil {
					return "", err
				}
			}
		case "artifacts":
			artifact, action, _ := strings.Cut(name, "/")
			if _, exists := artifacts[artifact]; !exists || (action != "" && action != "preview" && action != "reveal") {
				return "", errors.New("missing linked artifact")
			}
		}
	}
	u.Path = "/coddy/sessions/" + next
	if route != "" {
		u.Path += "/" + route
	}
	u.RawPath = ""
	return u.String(), nil
}
