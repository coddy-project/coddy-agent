package remote

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"

	"github.com/EvilFreelancer/coddy-agent/internal/acp"
	"github.com/EvilFreelancer/coddy-agent/internal/llm"
	"github.com/EvilFreelancer/coddy-agent/internal/session"
)

// restTimeout bounds plain REST calls; streaming requests manage their own
// lifetime through the turn context.
const restTimeout = 30 * time.Second

type errorEnvelope struct {
	Error struct {
		Message string `json:"message"`
		// Code is the machine-readable reason some routes carry (the message
		// queue does), so a client branches on it instead of on prose.
		Code string `json:"code"`
	} `json:"error"`
}

// apiError carries the HTTP status so callers can branch on 404 vs failure.
type apiError struct {
	// code is the error envelope's machine-readable reason, when it had one.
	code    string
	status  int
	message string
}

func (e *apiError) Error() string { return e.message }

// isNotFound reports whether err is a remote 404.
func isNotFound(err error) bool {
	var ae *apiError
	return errors.As(err, &ae) && ae.status == http.StatusNotFound
}

// newRequest builds a request with auth and JSON headers against the remote base.
func (h *Handler) newRequest(ctx context.Context, method, path string, body io.Reader) (*http.Request, error) {
	req, err := http.NewRequestWithContext(ctx, method, h.opts.BaseURL+path, body)
	if err != nil {
		return nil, err
	}
	if h.opts.Token != "" {
		req.Header.Set("Authorization", "Bearer "+h.opts.Token)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("Accept", "application/json, text/event-stream")
	return req, nil
}

// remoteError turns a non-2xx response into a readable error. The auth gate
// answers with plain-text "unauthorized", everything else uses the JSON
// error envelope.
func (h *Handler) remoteError(res *http.Response, body []byte) error {
	if res.StatusCode == http.StatusUnauthorized {
		return &apiError{status: res.StatusCode, message: fmt.Sprintf("remote coddy %s: unauthorized (check --remote-token or CODDY_REMOTE_TOKEN)", h.opts.BaseURL)}
	}
	var env errorEnvelope
	if json.Unmarshal(body, &env) == nil && strings.TrimSpace(env.Error.Message) != "" {
		return &apiError{status: res.StatusCode, code: strings.TrimSpace(env.Error.Code), message: "remote coddy: " + env.Error.Message}
	}
	msg := strings.TrimSpace(string(body))
	if len(msg) > 200 {
		msg = msg[:200] + "…"
	}
	if msg == "" {
		msg = res.Status
	}
	return &apiError{status: res.StatusCode, message: "remote coddy: " + msg}
}

// getJSON performs GET path and decodes the response into out.
func (h *Handler) getJSON(ctx context.Context, path string, out interface{}) error {
	ctx, cancel := context.WithTimeout(ctx, restTimeout)
	defer cancel()
	req, err := h.newRequest(ctx, http.MethodGet, path, nil)
	if err != nil {
		return err
	}
	res, err := h.hc.Do(req)
	if err != nil {
		return fmt.Errorf("remote coddy %s: %w", h.opts.BaseURL, err)
	}
	defer func() { _ = res.Body.Close() }()
	body, _ := io.ReadAll(io.LimitReader(res.Body, 16<<20))
	if res.StatusCode != http.StatusOK {
		return h.remoteError(res, body)
	}
	if out == nil {
		return nil
	}
	return json.Unmarshal(body, out)
}

// postJSON performs POST path with the given body; out may be nil. Any 2xx is
// success: the queue answers a new message with 201 Created.
func (h *Handler) postJSON(ctx context.Context, path string, in interface{}, out interface{}) error {
	ctx, cancel := context.WithTimeout(ctx, restTimeout)
	defer cancel()
	var rd io.Reader
	if in != nil {
		raw, err := json.Marshal(in)
		if err != nil {
			return err
		}
		rd = bytes.NewReader(raw)
	}
	req, err := h.newRequest(ctx, http.MethodPost, path, rd)
	if err != nil {
		return err
	}
	res, err := h.hc.Do(req)
	if err != nil {
		return fmt.Errorf("remote coddy %s: %w", h.opts.BaseURL, err)
	}
	defer func() { _ = res.Body.Close() }()
	body, _ := io.ReadAll(io.LimitReader(res.Body, 4<<20))
	if res.StatusCode < 200 || res.StatusCode > 299 {
		return h.remoteError(res, body)
	}
	if out == nil || len(body) == 0 {
		return nil
	}
	return json.Unmarshal(body, out)
}

// deleteJSON performs DELETE path and decodes the answer into out (may be nil).
func (h *Handler) deleteJSON(ctx context.Context, path string, out interface{}) error {
	ctx, cancel := context.WithTimeout(ctx, restTimeout)
	defer cancel()
	req, err := h.newRequest(ctx, http.MethodDelete, path, nil)
	if err != nil {
		return err
	}
	res, err := h.hc.Do(req)
	if err != nil {
		return fmt.Errorf("remote coddy %s: %w", h.opts.BaseURL, err)
	}
	defer func() { _ = res.Body.Close() }()
	body, _ := io.ReadAll(io.LimitReader(res.Body, 4<<20))
	if res.StatusCode != http.StatusOK && res.StatusCode != http.StatusNoContent {
		return h.remoteError(res, body)
	}
	if out == nil || len(body) == 0 {
		return nil
	}
	return json.Unmarshal(body, out)
}

// queueErrorCode returns the machine-readable reason a remote refusal carried.
func queueErrorCode(err error) string {
	var ae *apiError
	if errors.As(err, &ae) {
		return ae.code
	}
	return ""
}

// patchJSON performs PATCH path with the given body.
func (h *Handler) patchJSON(ctx context.Context, path string, in interface{}) error {
	ctx, cancel := context.WithTimeout(ctx, restTimeout)
	defer cancel()
	raw, err := json.Marshal(in)
	if err != nil {
		return err
	}
	req, err := h.newRequest(ctx, http.MethodPatch, path, bytes.NewReader(raw))
	if err != nil {
		return err
	}
	res, err := h.hc.Do(req)
	if err != nil {
		return fmt.Errorf("remote coddy %s: %w", h.opts.BaseURL, err)
	}
	defer func() { _ = res.Body.Close() }()
	body, _ := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if res.StatusCode != http.StatusOK && res.StatusCode != http.StatusNoContent {
		return h.remoteError(res, body)
	}
	return nil
}

// ---- models ----

type modelRow struct {
	ID                 string   `json:"id"`
	OwnedBy            string   `json:"owned_by"`
	Profile            bool     `json:"profile,omitempty"`
	Multimodal         bool     `json:"multimodal,omitempty"`
	ServiceTierChoices []string `json:"service_tier_choices,omitempty"`
	ReasoningLevels    []string `json:"reasoning_levels,omitempty"`
	ReasoningDefault   string   `json:"reasoning_default,omitempty"`
	// Default marks the row the server runs a session that selected no model on.
	Default bool `json:"default,omitempty"`
	// Toolset is the toolsets[] preset the model names.
	Toolset string `json:"toolset,omitempty"`
}

// isProfileModel reports whether a GET /v1/models row is a session profile.
// owned_by alone does not tell: a model row is owned_by its provider, and a
// provider row may itself be named coddy (a coddy acp agent served as a
// model). The server knows a profile by its id, and so does this.
func isProfileModel(row modelRow) bool {
	if row.Profile {
		return true
	}
	if row.OwnedBy != "coddy" {
		return false
	}
	switch strings.TrimSpace(row.ID) {
	case "agent", "plan", "ask":
		return true
	}
	return false
}

type modelsResponse struct {
	Data []modelRow `json:"data"`
}

// ensureModels fetches the remote model catalog once. It doubles as the
// connectivity and authentication probe.
func (h *Handler) ensureModels(ctx context.Context) error {
	h.mu.Lock()
	loaded := len(h.models) > 0
	h.mu.Unlock()
	if loaded {
		return nil
	}
	var res modelsResponse
	if err := h.getJSON(ctx, "/v1/models", &res); err != nil {
		return err
	}
	var models []remoteModel
	var profiles []acp.SessionMode
	defModel := ""
	for _, row := range res.Data {
		if isProfileModel(row) {
			profiles = append(profiles, acp.SessionMode{ID: row.ID, Name: row.ID})
			continue
		}
		if row.Default && defModel == "" {
			defModel = row.ID
		}
		models = append(models, remoteModel{
			ID:                 row.ID,
			OwnedBy:            row.OwnedBy,
			Multimodal:         row.Multimodal,
			ReasoningLevels:    row.ReasoningLevels,
			ServiceTierChoices: row.ServiceTierChoices,
			ReasoningDefault:   row.ReasoningDefault,
			Toolset:            row.Toolset,
		})
	}
	// The presets the server names: what a session it has not created yet
	// can pick, before any snapshot of its own says so. An older server names
	// none, and the console then offers no toolset until one does.
	var info struct {
		Toolsets []string `json:"toolsets"`
	}
	if err := h.getJSON(ctx, "/coddy/info", &info); err != nil {
		info.Toolsets = nil
	}
	h.mu.Lock()
	h.serverToolsets = info.Toolsets
	h.models = models
	h.profiles = profiles
	// A server that marks no row (agent.model empty, or an older server)
	// leaves the first backend as the best guess.
	h.defModel = defModel
	if h.defModel == "" && len(models) > 0 {
		h.defModel = models[0].ID
	}
	h.mu.Unlock()
	return nil
}

// ---- sessions ----

type sessionListResponse struct {
	Sessions []struct {
		ID        string `json:"id"`
		Title     string `json:"title,omitempty"`
		UpdatedAt string `json:"updatedAt,omitempty"`
		CWD       string `json:"cwd,omitempty"`
	} `json:"sessions"`
	NextCursor string `json:"nextCursor,omitempty"`
}

// listSessions reads one page of the server's session list; a non-empty cwd
// narrows it to that workspace, the way ACP session/list does, and
// includePrint adds the runs of one-shot print mode the listing leaves out.
func (h *Handler) listSessions(ctx context.Context, cursor, cwd string, includePrint bool) (*sessionListResponse, error) {
	q := url.Values{"limit": {"100"}}
	if cursor != "" {
		q.Set("cursor", cursor)
	}
	if cwd != "" {
		q.Set("cwd", cwd)
	}
	if includePrint {
		q.Set("include_print", "true")
	}
	var res sessionListResponse
	if err := h.getJSON(ctx, "/coddy/sessions?"+q.Encode(), &res); err != nil {
		return nil, err
	}
	return &res, nil
}

type messageRow struct {
	AgentUpdate   string `json:"agent_update,omitempty"`
	ToolCancelled bool   `json:"tool_cancelled,omitempty"`
	Role          string `json:"role"`
	Content       string `json:"content"`
	Reasoning     string `json:"reasoning,omitempty"`
	ToolCallID    string `json:"tool_call_id,omitempty"`
	ToolCalls     []struct {
		ID       string `json:"id"`
		Function struct {
			Name      string `json:"name"`
			Arguments string `json:"arguments"`
		} `json:"function"`
	} `json:"tool_calls,omitempty"`
	InterruptedTurn   bool `json:"interrupted_turn,omitempty"`
	CompactionSummary bool `json:"compaction_summary,omitempty"`
	// BackgroundWake marks the first message of a turn a finished background
	// task started; it is replayed as the wake, not as a user message.
	BackgroundWake *llm.BackgroundWake `json:"background_wake,omitempty"`
	// GoalTurn marks the first message of a turn the session supervisor
	// started; it is replayed as the goal row, not as the instruction text
	// the model read.
	GoalTurn *llm.GoalTurn `json:"goal_turn,omitempty"`
	// AgentTools are the tool calls the agent behind an acp model ran while
	// it wrote an assistant row: replayed as their rows, before the text.
	AgentTools []llm.AgentToolCall `json:"agent_tools,omitempty"`
}

type messagesResponse struct {
	Messages []messageRow         `json:"messages"`
	UILog    []session.UILogEntry `json:"uiLog,omitempty"`
	// MessagesRev is the revision of the history these messages were read at:
	// a follower of the session's running turn passes it back as since_rev,
	// so the relay leaves out what the transcript already holds.
	MessagesRev         uint64 `json:"messagesRev"`
	SelectedModelID     string `json:"selectedModelId,omitempty"`
	SelectedReasoning   string `json:"selectedReasoning,omitempty"`
	SelectedServiceTier string `json:"selectedServiceTier,omitempty"`
	Model               string `json:"model,omitempty"`
	Mode                string `json:"mode,omitempty"`
	// Settings is the session's settings snapshot: what a surface entering
	// the session shows, its permission mode included (#362).
	Settings *acp.SessionSettings `json:"settings,omitempty"`
	// Goal is the session goal, versioned like the session_goal frames; its
	// goal is null when the session has none.
	Goal *goalPayload `json:"goal,omitempty"`
}

func (h *Handler) sessionMessages(ctx context.Context, id string) (*messagesResponse, error) {
	var res messagesResponse
	if err := h.getJSON(ctx, "/coddy/sessions/"+url.PathEscape(id)+"/messages", &res); err != nil {
		return nil, err
	}
	return &res, nil
}

// DeleteSession removes a session and everything it spawned on the server
// (DELETE /coddy/sessions/{id}): how an --ephemeral print run leaves nothing
// behind there.
func (h *Handler) DeleteSession(ctx context.Context, id string) error {
	return h.deleteJSON(ctx, "/coddy/sessions/"+url.PathEscape(id), nil)
}

func (h *Handler) cancelSession(ctx context.Context, id string) error {
	return h.postJSON(ctx, "/coddy/sessions/"+url.PathEscape(id)+"/cancel", nil, nil)
}

func (h *Handler) patchSelectedModel(ctx context.Context, id, model string) error {
	return h.patchJSON(ctx, "/coddy/sessions/"+url.PathEscape(id), map[string]interface{}{
		"selectedModelId": model,
	})
}

func (h *Handler) patchSelectedReasoning(ctx context.Context, id, reasoning string) error {
	return h.patchJSON(ctx, "/coddy/sessions/"+url.PathEscape(id), map[string]interface{}{
		"selectedReasoning": reasoning,
	})
}

// ToolCallResult fetches the persisted full output of one tool call (ctrl+o
// expand in the console). Mirrors Manager.ToolCallResult.
func (h *Handler) ToolCallResult(sessionID, toolCallID string) (string, bool) {
	var res struct {
		Result string `json:"result"`
	}
	path := "/coddy/sessions/" + url.PathEscape(sessionID) + "/tool-calls/" + url.PathEscape(toolCallID)
	if err := h.getJSON(context.Background(), path, &res); err != nil {
		return "", false
	}
	if res.Result == "" {
		return "", false
	}
	return res.Result, true
}

// ---- command catalogs ----

type commandItemsResponse struct {
	HasMore bool `json:"has_more"`
	Items   []struct {
		Name        string `json:"name"`
		Description string `json:"description,omitempty"`
	} `json:"items"`
}

// commandCatalog merges built-in commands and skill slash commands from the
// remote server into one ACP catalog (best effort; errors are logged).
func (h *Handler) commandCatalog(ctx context.Context, sessionID string) []acp.AvailableCommand {
	seen := map[string]bool{}
	var out []acp.AvailableCommand
	add := func(page commandItemsResponse) {
		for _, it := range page.Items {
			if it.Name == "" || seen[it.Name] {
				continue
			}
			seen[it.Name] = true
			out = append(out, acp.AvailableCommand{Name: it.Name, Description: it.Description})
		}
	}
	var builtins commandItemsResponse
	if err := h.getJSON(ctx, "/coddy/commands", &builtins); err != nil {
		h.log.Warn("remote commands catalog", "error", err)
	} else {
		add(builtins)
	}

	// Share the original timeout and response budget across all skill pages.
	ctx, cancel := context.WithTimeout(ctx, restTimeout)
	defer cancel()
	remaining := int64(4 << 20)
	for page := 1; remaining > 0; page++ {
		path := fmt.Sprintf("/coddy/slash-commands?page=%d&page_size=200", page)
		req, err := h.newRequest(ctx, http.MethodGet, path, nil)
		if err != nil {
			h.log.Warn("remote slash-commands request", "error", err)
			break
		}
		if sessionID != "" {
			req.Header.Set("X-Coddy-Session-ID", sessionID)
		}
		res, err := h.hc.Do(req)
		if err != nil {
			h.log.Warn("remote slash-commands catalog", "error", err)
			break
		}
		body, err := io.ReadAll(io.LimitReader(res.Body, remaining))
		_ = res.Body.Close()
		if err != nil || res.StatusCode != http.StatusOK {
			h.log.Warn("remote slash-commands response", "status", res.StatusCode, "error", err)
			break
		}
		var skills commandItemsResponse
		if err := json.Unmarshal(body, &skills); err != nil {
			h.log.Warn("remote slash-commands page", "error", err)
			break
		}
		remaining -= int64(len(body))
		before := len(out)
		add(skills)
		if !skills.HasMore || len(skills.Items) == 0 || (page > 1 && len(out) == before) {
			break
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}
