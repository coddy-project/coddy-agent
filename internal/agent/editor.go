package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/EvilFreelancer/coddy-agent/internal/llm"
	toolfs "github.com/EvilFreelancer/coddy-agent/internal/tools/fs"
)

// EditorExecutor is private to the submission that supplied it. Background
// children and unrelated sessions cannot borrow a parent's editor.
type EditorExecutor struct {
	SessionID string
	Workspace string
	Tools     map[string]time.Duration
	Execute   func(context.Context, EditorCall) (EditorResult, error)
}
type EditorCall struct {
	SessionID  string             `json:"session_id"`
	Workspace  string             `json:"workspace"`
	ToolCallID string             `json:"tool_call_id"`
	Tool       string             `json:"tool"`
	Arguments  json.RawMessage    `json:"arguments"`
	Preview    toolfs.EditPreview `json:"preview"`
	Deadline   int64              `json:"deadline"`
}
type EditorResult struct {
	Status  string `json:"status"`
	Output  string `json:"output,omitempty"`
	Error   string `json:"error,omitempty"`
	Version string `json:"version,omitempty"`
}

type editorContextKey struct{}

func WithEditor(ctx context.Context, ex *EditorExecutor) context.Context {
	return context.WithValue(ctx, editorContextKey{}, ex)
}

func (a *Agent) executeEditor(ctx context.Context, tc llm.ToolCall) (bool, string, error) {
	ex, _ := ctx.Value(editorContextKey{}).(*EditorExecutor)
	if ex == nil || a.subagent != nil || ex.SessionID != a.state.GetID() || ex.Workspace != a.state.GetCWD() {
		return false, "", nil
	}
	timeout, ok := ex.Tools[tc.Name]
	if !ok {
		return false, "", nil
	}
	if ctx.Err() != nil {
		return true, "", ctx.Err()
	}
	preview, err := toolfs.PreviewEdit(ex.Workspace, tc.Name, tc.InputJSON)
	if err != nil {
		return false, "", nil
	}
	if timeout <= 0 {
		timeout = time.Minute
	}
	callCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	deadline, _ := callCtx.Deadline()
	if tc.Name != "read" {
		a.publishFileEdit("file.edit_proposed", preview.Path, preview.Before, preview.After)
	}
	answer, err := ex.Execute(callCtx, EditorCall{SessionID: ex.SessionID, Workspace: ex.Workspace, ToolCallID: tc.ID, Tool: tc.Name, Arguments: json.RawMessage(tc.InputJSON), Preview: preview, Deadline: deadline.UnixMilli()})
	unknown := errors.New("editor outcome unknown: inspect the document before retrying")
	if err != nil {
		return true, "", unknown
	}
	switch answer.Status {
	case "declined":
		if answer.Error != "" || answer.Output != "" {
			return true, "", unknown
		}
		if ctx.Err() != nil {
			return true, "", ctx.Err()
		}
		return false, "", nil
	case "error", "rejected":
		return true, "", fmt.Errorf("editor %s: %s", answer.Status, answer.Error)
	case "handled":
		if answer.Error != "" || answer.Version != preview.Version {
			return true, "", unknown
		}
		if tc.Name != "read" {
			a.recordFileMutation(preview.Path)
			a.publishFileEdit("file.edit_applied", preview.Path, preview.Before, preview.After)
		} else {
			a.callObservationPaths = append(a.callObservationPaths, preview.Path)
		}
		return true, answer.Output, nil
	default:
		return true, "", unknown
	}
}
