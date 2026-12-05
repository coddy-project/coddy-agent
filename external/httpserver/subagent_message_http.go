//go:build http

package httpserver

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/EvilFreelancer/coddy-agent/internal/agent"
	"github.com/EvilFreelancer/coddy-agent/internal/session"
	"github.com/EvilFreelancer/coddy-agent/internal/subagents"
)

// Limit the time a resume request can hold the parent's admission while the
// child prepares. This is separate from the pool timeout of the admitted run.
const subagentMessageStartupTimeout = 30 * time.Second

func (s *Server) coddySubagentMessage(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if err := session.ValidateFolderSessionID(id); err != nil {
		writeSubagentsError(w, http.StatusBadRequest, err.Error())
		return
	}
	var req struct {
		Text string `json:"text"`
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8*subagents.MaxPromptBytes))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil || dec.Decode(new(any)) != io.EOF || strings.TrimSpace(req.Text) == "" || len(req.Text) > subagents.MaxPromptBytes {
		writeSubagentsError(w, http.StatusBadRequest, "expected a JSON object with nonempty text (at most 32768 bytes)")
		return
	}
	meta, active, err := s.mgr.SubagentMessageTarget(id)
	if err != nil {
		status := http.StatusConflict
		if errors.Is(err, session.ErrSessionGone) {
			status = http.StatusNotFound
		}
		writeSubagentsError(w, status, err.Error())
		return
	}
	if active {
		if _, err := s.mgr.SteerSubagentTurn(id, meta.TaskID, req.Text); err != nil {
			writeSubagentsError(w, http.StatusConflict, err.Error())
			return
		}
		writeJSON(w, http.StatusAccepted, subagentMessageResult{Status: "steered", SessionID: id, TaskID: meta.TaskID})
		return
	}
	startup, cancel := context.WithTimeout(r.Context(), subagentMessageStartupTimeout)
	defer cancel()
	parent, err := s.mgr.LoadHTTPSession(startup, meta.ParentSessionID)
	if err != nil {
		writeSubagentsError(w, http.StatusConflict, err.Error())
		return
	}
	if parent == nil || parent.IsReadOnlyTranscript() {
		writeSubagentsError(w, http.StatusConflict, "the original parent cannot currently resume this child")
		return
	}
	// Stabilize the original parent's workspace and authority while deciding
	// admission. No parent prompt, queue, or next-turn settings are consumed.
	ctx, finish, err := s.mgr.BeginSessionWork(startup, parent.GetID())
	if err != nil {
		writeSubagentsError(w, http.StatusConflict, err.Error())
		return
	}
	defer finish()
	cfg := s.activeCfg()
	a := agent.NewAgent(cfg, parent, NewRelaySender(cfg, io.Discard, ""), s.log)
	a.SetSubagentRuntime(s.mgr)
	a.SetDetachedPermissionBroker(s.detachedPromptBroker())
	task, err := a.ResumeSubagentForOperator(ctx, id, meta.TaskID, meta.Name, req.Text)
	if err != nil {
		writeSubagentsError(w, http.StatusConflict, err.Error())
		return
	}
	writeJSON(w, http.StatusAccepted, subagentMessageResult{Status: "resumed", SessionID: id, TaskID: task.ID})
}

type subagentMessageResult struct {
	Status    string `json:"status"`
	SessionID string `json:"session_id"`
	TaskID    string `json:"task_id"`
}
