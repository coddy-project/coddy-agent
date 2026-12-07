package session

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/EvilFreelancer/coddy-agent/internal/acp"
)

const toolCallMetaVersion = 1

// toolCallStampLayout is RFC3339 with milliseconds. A transcript row reports how
// long a step took by subtracting StartedAt from FinishedAt, and time.RFC3339
// carries whole seconds only - so a call that finished inside the second it
// started in was written down as starting and ending at the same instant, and
// every step faster than a second read "0ms" once the session was reloaded.
// Bundles written before this keep their second-granular stamps; there is no
// sub-second reading left in them to recover.
const toolCallStampLayout = "2006-01-02T15:04:05.000Z07:00"

type ToolCallMeta struct {
	Version      int             `json:"version"`
	ToolCallID   string          `json:"toolCallId"`
	Name         string          `json:"name,omitempty"`
	Kind         string          `json:"kind,omitempty"`
	Status       string          `json:"status,omitempty"`
	StartedAt    string          `json:"startedAt,omitempty"`
	FinishedAt   string          `json:"finishedAt,omitempty"`
	PlanSnapshot []acp.PlanEntry `json:"planSnapshot,omitempty"`
	Display      json.RawMessage `json:"display,omitempty"`
	Data         json.RawMessage `json:"data,omitempty"`
}

// ToolCallDirName maps a tool call id to the name of its folder under
// tool_calls/. An id that is already a safe single path segment keeps its own
// name, so every bundle written so far reads back unchanged; anything else - a
// provider that sends "../x", an id carrying a separator, one longer than a file
// name may be - is stored under a digest of the id instead of escaping the
// bundle or losing the record, and meta.json keeps the id itself. A derived name
// is a safe segment in its turn, so resolving one again is a no-op and a folder
// name handed back by ListToolCalls addresses the same folder.
func ToolCallDirName(toolCallID string) string {
	id := strings.TrimSpace(toolCallID)
	if ValidateToolCallID(id) == nil {
		return id
	}
	sum := sha256.Sum256([]byte(id))
	return "tc_" + hex.EncodeToString(sum[:16])
}

func toolCallDir(sessionDir, toolCallID string) (string, error) {
	if strings.TrimSpace(sessionDir) == "" {
		return "", fmt.Errorf("session directory is empty")
	}
	id := strings.TrimSpace(toolCallID)
	if id == "" {
		return "", fmt.Errorf("toolCallId is empty")
	}
	return filepath.Join(sessionDir, toolCallsDirName, ToolCallDirName(id)), nil
}

func ensureToolCallDir(sessionDir, toolCallID string) (string, error) {
	dir, err := toolCallDir(sessionDir, toolCallID)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	return dir, nil
}

func WriteToolCallArgs(sessionDir, toolCallID, argsJSON string) error {
	dir, err := ensureToolCallDir(sessionDir, toolCallID)
	if err != nil {
		return err
	}
	// Pretty-print the raw bytes: a round trip through interface{} would
	// turn integers past 2^53 into rounded floats, and a permission resume
	// binds to these exact arguments.
	var pretty bytes.Buffer
	if err := json.Indent(&pretty, []byte(argsJSON), "", "  "); err != nil {
		return writeTextAtomic(filepath.Join(dir, "args.json"), argsJSON)
	}
	pretty.WriteByte('\n')
	return writeBytesAtomic(filepath.Join(dir, "args.json"), pretty.Bytes())
}

func WriteToolCallResult(sessionDir, toolCallID, resultMarkdown string) error {
	dir, err := ensureToolCallDir(sessionDir, toolCallID)
	if err != nil {
		return err
	}
	return writeTextAtomic(filepath.Join(dir, "result.md"), resultMarkdown)
}

func WriteToolCallMeta(sessionDir, toolCallID string, meta ToolCallMeta) error {
	dir, err := ensureToolCallDir(sessionDir, toolCallID)
	if err != nil {
		return err
	}
	if meta.Version == 0 {
		meta.Version = toolCallMetaVersion
	}
	if meta.ToolCallID == "" {
		meta.ToolCallID = strings.TrimSpace(toolCallID)
	}
	return writeJSONAtomic(filepath.Join(dir, "meta.json"), meta)
}

// WriteToolCallPlanSnapshot stores the final todo state that a mutating tool call produced.
// It lets historical tool cards render their original rows after later plan mutations.
func WriteToolCallPlanSnapshot(sessionDir, toolCallID string, entries []acp.PlanEntry) error {
	meta, err := ReadToolCallMeta(sessionDir, toolCallID)
	if err != nil {
		return err
	}
	meta.PlanSnapshot = append([]acp.PlanEntry(nil), entries...)
	return WriteToolCallMeta(sessionDir, toolCallID, *meta)
}

func WriteToolCallDisplay(sessionDir, toolCallID string, display, data json.RawMessage) error {
	meta, err := ReadToolCallMeta(sessionDir, toolCallID)
	if err != nil {
		return err
	}
	meta.Display = append(json.RawMessage(nil), display...)
	meta.Data = append(json.RawMessage(nil), data...)
	return WriteToolCallMeta(sessionDir, toolCallID, *meta)
}

func ReadToolCallMeta(sessionDir, toolCallID string) (*ToolCallMeta, error) {
	dir, err := toolCallDir(sessionDir, toolCallID)
	if err != nil {
		return nil, err
	}
	b, err := os.ReadFile(filepath.Join(dir, "meta.json"))
	if err != nil {
		return nil, err
	}
	var meta ToolCallMeta
	if err := json.Unmarshal(b, &meta); err != nil {
		return nil, err
	}
	return &meta, nil
}

func ReadToolCallArgs(sessionDir, toolCallID string) (string, error) {
	dir, err := toolCallDir(sessionDir, toolCallID)
	if err != nil {
		return "", err
	}
	b, err := os.ReadFile(filepath.Join(dir, "args.json"))
	if err != nil {
		return "", err
	}
	return string(b), nil
}

func ReadToolCallResult(sessionDir, toolCallID string) (string, error) {
	dir, err := toolCallDir(sessionDir, toolCallID)
	if err != nil {
		return "", err
	}
	b, err := os.ReadFile(filepath.Join(dir, "result.md"))
	if err != nil {
		return "", err
	}
	return string(b), nil
}

// ToolCallRecorded reports whether the bundle holds a record under the tool
// call id: some call of the session went by it, even when the history no longer
// carries the call (a compaction folded it away). internal/agent asks it before
// it lets a new call keep the id its provider sent.
func ToolCallRecorded(sessionDir, toolCallID string) bool {
	dir, err := toolCallDir(sessionDir, toolCallID)
	if err != nil {
		return false
	}
	_, err = os.Stat(dir)
	return err == nil
}

func ListToolCalls(sessionDir string) ([]string, error) {
	if strings.TrimSpace(sessionDir) == "" {
		return nil, fmt.Errorf("session directory is empty")
	}
	root := filepath.Join(sessionDir, toolCallsDirName)
	de, err := os.ReadDir(root)
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, len(de))
	for _, e := range de {
		if !e.IsDir() {
			continue
		}
		name := strings.TrimSpace(e.Name())
		if name == "" || strings.HasPrefix(name, ".") {
			continue
		}
		out = append(out, name)
	}
	return out, nil
}

func MarkToolCallStarted(sessionDir, toolCallID, name, kind, status string) error {
	now := time.Now().UTC().Format(toolCallStampLayout)
	meta := ToolCallMeta{
		Version:    toolCallMetaVersion,
		ToolCallID: strings.TrimSpace(toolCallID),
		Name:       strings.TrimSpace(name),
		Kind:       strings.TrimSpace(kind),
		Status:     strings.TrimSpace(status),
		StartedAt:  now,
	}
	return WriteToolCallMeta(sessionDir, toolCallID, meta)
}

func MarkToolCallFinished(sessionDir, toolCallID, name, kind, status string) error {
	now := time.Now().UTC().Format(toolCallStampLayout)
	meta := ToolCallMeta{
		Version:    toolCallMetaVersion,
		ToolCallID: strings.TrimSpace(toolCallID),
		Name:       strings.TrimSpace(name),
		Kind:       strings.TrimSpace(kind),
		Status:     strings.TrimSpace(status),
		FinishedAt: now,
	}
	if prev, err := ReadToolCallMeta(sessionDir, toolCallID); err == nil && prev != nil {
		if prev.Version != 0 {
			meta.Version = prev.Version
		}
		if strings.TrimSpace(meta.Name) == "" {
			meta.Name = prev.Name
		}
		if strings.TrimSpace(meta.Kind) == "" {
			meta.Kind = prev.Kind
		}
		if strings.TrimSpace(prev.StartedAt) != "" {
			meta.StartedAt = prev.StartedAt
		}
		meta.Display = prev.Display
		meta.Data = prev.Data
	}
	return WriteToolCallMeta(sessionDir, toolCallID, meta)
}

func writeTextAtomic(path, text string) error {
	var data []byte
	if strings.TrimSpace(text) != "" {
		data = []byte(text)
		if data[len(data)-1] != '\n' {
			data = append(data, '\n')
		}
	}
	return writeBytesAtomic(path, data)
}

// ToolKind maps a tool name to the ACP tool call kind a client draws the call
// with: "read" for the tools that only look, "write" for the ones that change
// the workspace or the configuration, "run_command" for the shell and "other"
// for everything else, MCP tools included.
//
// It is the one mapping of the live turn (internal/agent announces each call
// with it) and of the replay of a loaded session (replayConversation), so a
// call shows the same in both. A tool that only looks belongs in the "read"
// case: a name left out is announced as "other" live and on replay alike.
func ToolKind(name string) string {
	switch name {
	case "read", "keep_result", "glob", "grep", "print_tree", "websearch", "webfetch", "config_get", "config_changes", "coddy_docs_search", "coddy_docs_read":
		return "read"
	case "write", "edit", "apply_patch", "mkdir", "rmdir", "touch", "rm", "mv", "config_commit", "config_rollback":
		return "write"
	case "run_command":
		return "run_command"
	default:
		return "other"
	}
}
