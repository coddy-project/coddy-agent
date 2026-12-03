package extensions

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/EvilFreelancer/coddy-agent/internal/platform"
	"github.com/bmatcuk/doublestar/v4"
)

type LocalHost struct {
	Home             string
	CWD              string
	SwitchWorkspace  func(context.Context, string) error
	ReadSession      func() any
	PromptSession    func(context.Context, string, string) (any, error)
	TitleSession     func(string) error
	WriteAsset       func(string, string, []byte) (string, error)
	ReadConfig       func(string) (any, error)
	Complete         func(context.Context, json.RawMessage) (json.RawMessage, error)
	CallTool         func(context.Context, string, string, json.RawMessage) (json.RawMessage, error)
	StopSession      func(string) error
	AppendMessage    func(string, string, string) error
	AskQuestion      func(context.Context, string, json.RawMessage) (json.RawMessage, error)
	AnswerQuestion   func(string, string, string, json.RawMessage) error
	AnswerPermission func(string, string, json.RawMessage) error
	Events           *EventBus
}

func (h *LocalHost) Call(ctx context.Context, request HostRequest) (json.RawMessage, error) {
	if h == nil {
		return nil, errors.New("host is unavailable")
	}
	switch request.Operation {
	case "workspace.read":
		return h.workspaceRead(request.Data)
	case "workspace.write":
		return h.workspaceWrite(request)
	case "workspace.switch":
		var body struct {
			Path string `json:"path"`
		}
		if err := json.Unmarshal(request.Data, &body); err != nil || h.SwitchWorkspace == nil {
			return nil, errors.New("workspace switching is unavailable or the path is invalid")
		}
		if err := h.SwitchWorkspace(ctx, body.Path); err != nil {
			return nil, err
		}
		return json.RawMessage(`{"ok":true}`), nil
	case "process.exec":
		return h.processExec(ctx, request)
	case "net.fetch":
		return h.netFetch(ctx, request.Data)
	case "kv.get", "kv.put", "kv.delete":
		return h.kv(request)
	case "sessions.read":
		if h.ReadSession == nil {
			return nil, errors.New("session reads are unavailable")
		}
		return json.Marshal(h.ReadSession())
	case "sessions.prompt":
		var body struct {
			Text string `json:"text"`
		}
		if err := json.Unmarshal(request.Data, &body); err != nil || strings.TrimSpace(body.Text) == "" || h.PromptSession == nil {
			return nil, errors.New("sessions.prompt requires text and a session runtime")
		}
		result, err := h.PromptSession(ctx, request.SessionID, body.Text)
		if err != nil {
			return nil, err
		}
		return json.Marshal(result)
	case "sessions.stop":
		if h.StopSession == nil {
			return nil, errors.New("session cancellation is unavailable")
		}
		if err := h.StopSession(request.SessionID); err != nil {
			return nil, err
		}
		return json.RawMessage(`{"ok":true}`), nil
	case "sessions.append":
		var body struct {
			Role    string `json:"role"`
			Content string `json:"content"`
		}
		if err := json.Unmarshal(request.Data, &body); err != nil || body.Role != "user" && body.Role != "assistant" || strings.TrimSpace(body.Content) == "" || h.AppendMessage == nil {
			return nil, errors.New("sessions.append requires role user or assistant, content and a session runtime")
		}
		if err := h.AppendMessage(request.SessionID, body.Role, body.Content); err != nil {
			return nil, err
		}
		return json.RawMessage(`{"ok":true}`), nil
	case "tools.call":
		var body struct {
			Name      string          `json:"name"`
			Arguments json.RawMessage `json:"arguments"`
		}
		if err := json.Unmarshal(request.Data, &body); err != nil || strings.TrimSpace(body.Name) == "" || !json.Valid(body.Arguments) || h.CallTool == nil {
			return nil, errors.New("tools.call requires a name, JSON arguments and a tool runtime")
		}
		return h.CallTool(ctx, request.Extension, body.Name, body.Arguments)
	case "questions.ask":
		if h.AskQuestion != nil {
			return h.AskQuestion(ctx, request.SessionID, request.Data)
		}
		return QuestionBrokerForHome(h.Home).Ask(ctx, h.Home, request.Extension, request.SessionID, request.Data)
	case "questions.answer":
		var body struct {
			RequestID string `json:"request_id"`
		}
		if err := json.Unmarshal(request.Data, &body); err != nil || strings.TrimSpace(body.RequestID) == "" {
			return nil, errors.New("questions.answer requires request_id")
		}
		if h.AnswerQuestion == nil {
			h.AnswerQuestion = func(owner, sessionID, requestID string, data json.RawMessage) error {
				return QuestionBrokerForHome(h.Home).Answer(owner, sessionID, requestID, data)
			}
		}
		if err := h.AnswerQuestion(request.Extension, request.SessionID, body.RequestID, request.Data); err != nil {
			return nil, err
		}
		return json.RawMessage(`{"ok":true}`), nil
	case "permissions.answer":
		var body struct {
			ToolCallID string `json:"tool_call_id"`
		}
		if err := json.Unmarshal(request.Data, &body); err != nil || strings.TrimSpace(body.ToolCallID) == "" || h.AnswerPermission == nil {
			return nil, errors.New("permissions.answer requires tool_call_id and a permission runtime")
		}
		if err := h.AnswerPermission(request.SessionID, body.ToolCallID, request.Data); err != nil {
			return nil, err
		}
		return json.RawMessage(`{"ok":true}`), nil
	case "sessions.title":
		var body struct {
			Title string `json:"title"`
		}
		if err := json.Unmarshal(request.Data, &body); err != nil || strings.TrimSpace(body.Title) == "" || h.TitleSession == nil {
			return nil, errors.New("sessions.title requires a title and a session runtime")
		}
		if err := h.TitleSession(body.Title); err != nil {
			return nil, err
		}
		return json.RawMessage(`{"ok":true}`), nil
	case "sessions.assets.write":
		var body struct {
			Name   string `json:"name"`
			MIME   string `json:"mime,omitempty"`
			Base64 string `json:"base64"`
		}
		if err := json.Unmarshal(request.Data, &body); err != nil || h.WriteAsset == nil {
			return nil, errors.New("asset writes are unavailable")
		}
		content, err := base64.StdEncoding.DecodeString(body.Base64)
		if err != nil || len(content) > 8<<20 {
			return nil, errors.New("asset must be valid base64 of at most 8 MiB")
		}
		path, err := h.WriteAsset(body.Name, body.MIME, content)
		if err != nil {
			return nil, err
		}
		return json.Marshal(map[string]any{"path": path})
	case "ide.action":
		if h.Events == nil {
			return nil, errors.New("IDE actions are unavailable")
		}
		h.Events.Publish("ide.action", map[string]any{"session_id": request.SessionID, "action": request.Data})
		return json.RawMessage(`{"accepted":true}`), nil
	case "config.read":
		var body struct {
			Path string `json:"path,omitempty"`
		}
		if len(request.Data) > 0 {
			if err := json.Unmarshal(request.Data, &body); err != nil {
				return nil, err
			}
		}
		if h.ReadConfig == nil {
			return nil, errors.New("configuration reads are unavailable")
		}
		value, err := h.ReadConfig(body.Path)
		if err != nil {
			return nil, err
		}
		return json.Marshal(value)
	case "llm.complete":
		if h.Complete == nil {
			return nil, errors.New("LLM calls are unavailable")
		}
		return h.Complete(ctx, request.Data)
	case "events.publish":
		var body struct {
			Type string          `json:"type"`
			Data json.RawMessage `json:"data"`
		}
		if err := json.Unmarshal(request.Data, &body); err != nil || !contributionIDPattern.MatchString(body.Type) {
			return nil, errors.New("event type must be lowercase kebab-case")
		}
		if h.Events != nil {
			h.Events.Publish("ext."+request.Extension+"."+body.Type, body.Data)
		}
		return json.RawMessage(`{"ok":true}`), nil
	default:
		return nil, fmt.Errorf("host operation %q is not implemented", request.Operation)
	}
}

func (h *LocalHost) workspaceRoot(raw string) (*os.Root, string, error) {
	if strings.TrimSpace(raw) == "" {
		return nil, "", errors.New("path is required")
	}
	cwd := h.CWD
	relative := raw
	if filepath.IsAbs(raw) {
		var err error
		relative, err = filepath.Rel(cwd, raw)
		if err != nil {
			return nil, "", err
		}
	}
	relative = filepath.Clean(relative)
	if relative == ".." || strings.HasPrefix(relative, ".."+string(filepath.Separator)) || filepath.IsAbs(relative) {
		return nil, "", errors.New("path leaves the workspace")
	}
	root, err := os.OpenRoot(cwd)
	if err != nil {
		return nil, "", err
	}
	return root, relative, nil
}

func (h *LocalHost) workspaceRead(data json.RawMessage) (json.RawMessage, error) {
	var body struct {
		Path  string `json:"path"`
		Limit int    `json:"limit,omitempty"`
	}
	if err := json.Unmarshal(data, &body); err != nil {
		return nil, err
	}
	root, name, err := h.workspaceRoot(body.Path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = root.Close() }()
	file, err := root.Open(name)
	if err != nil {
		return nil, err
	}
	defer func() { _ = file.Close() }()
	limit := body.Limit
	if limit == 0 {
		limit = 8 << 20
	}
	if limit < 1 || limit > 8<<20 {
		return nil, errors.New("limit must be between 1 byte and 8 MiB")
	}
	content, err := io.ReadAll(io.LimitReader(file, int64(limit)+1))
	if err != nil {
		return nil, err
	}
	if len(content) > limit {
		return nil, errors.New("file exceeds the requested limit")
	}
	return json.Marshal(map[string]any{"path": body.Path, "size": len(content), "base64": base64.StdEncoding.EncodeToString(content)})
}

func (h *LocalHost) workspaceWrite(request HostRequest) (json.RawMessage, error) {
	data := request.Data
	var body struct {
		Path   string `json:"path"`
		Base64 string `json:"base64"`
	}
	if err := json.Unmarshal(data, &body); err != nil {
		return nil, err
	}
	content, err := base64.StdEncoding.DecodeString(body.Base64)
	if err != nil || len(content) > 4<<20 {
		return nil, errors.New("content must be valid base64 of at most 4 MiB")
	}
	root, name, err := h.workspaceRoot(body.Path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = root.Close() }()
	// Writes fail closed like process.exec: the entry must be installed and
	// enabled at the moment of the call, and the grant must list a glob that
	// matches the path. An allowlist with no globs writes nothing.
	entry, ok := h.entry(request.Extension)
	if !ok {
		return nil, ErrUnavailable
	}
	allowed := false
	for _, pattern := range entry.Grants.WorkspaceWrite.Globs {
		matched, matchErr := doublestar.Match(pattern, filepath.ToSlash(name))
		allowed = allowed || matchErr == nil && matched
	}
	if !allowed {
		return nil, errors.New("workspace write is outside the extension's allowed globs")
	}
	before := []byte{}
	if existing, openErr := root.Open(name); openErr == nil {
		before, _ = io.ReadAll(io.LimitReader(existing, 1<<20))
		_ = existing.Close()
	}
	if h.Events != nil {
		h.Events.Publish("file.edit_proposed", map[string]any{"session_id": request.SessionID, "extension": request.Extension, "path": filepath.Join(h.CWD, name), "before": string(before), "after": string(content)})
	}
	if dir := filepath.Dir(name); dir != "." {
		if err := root.MkdirAll(dir, 0o700); err != nil {
			return nil, err
		}
	}
	file, err := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return nil, err
	}
	_, writeErr := file.Write(content)
	closeErr := file.Close()
	if writeErr != nil {
		return nil, writeErr
	}
	if closeErr != nil {
		return nil, closeErr
	}
	if h.Events != nil {
		h.Events.Publish("file.edit_applied", map[string]any{"session_id": request.SessionID, "extension": request.Extension, "path": filepath.Join(h.CWD, name), "before": string(before), "after": string(content)})
	}
	return json.Marshal(map[string]any{"ok": true, "size": len(content)})
}

type cappedBuffer struct {
	buffer bytes.Buffer
	limit  int
}

func (b *cappedBuffer) Write(data []byte) (int, error) {
	if b.buffer.Len()+len(data) > b.limit {
		return 0, errors.New("process output exceeds 8 MiB")
	}
	return b.buffer.Write(data)
}

func (h *LocalHost) processExec(ctx context.Context, request HostRequest) (json.RawMessage, error) {
	entry, ok := h.entry(request.Extension)
	if !ok {
		return nil, ErrUnavailable
	}
	var body struct {
		Program string   `json:"program"`
		Args    []string `json:"args,omitempty"`
	}
	if err := json.Unmarshal(request.Data, &body); err != nil || strings.TrimSpace(body.Program) == "" {
		return nil, errors.New("process.exec requires program and args")
	}
	if !entry.AllowsProgram(body.Program) {
		return nil, fmt.Errorf("program %q is not allowed for extension %s", body.Program, entry.ID)
	}
	command := exec.CommandContext(ctx, body.Program, body.Args...)
	command.Dir = h.CWD
	stdout, stderr := &cappedBuffer{limit: 8 << 20}, &cappedBuffer{limit: 8 << 20}
	command.Stdout, command.Stderr = stdout, stderr
	platform.AdaptCommand(command)
	err := command.Run()
	result := map[string]any{
		"stdout_base64": base64.StdEncoding.EncodeToString(stdout.buffer.Bytes()),
		"stderr_base64": base64.StdEncoding.EncodeToString(stderr.buffer.Bytes()),
		"success":       err == nil,
	}
	if err != nil {
		result["error"] = err.Error()
	}
	return json.Marshal(result)
}

func (h *LocalHost) entry(id string) (Entry, bool) {
	entries, err := NewStore(h.Home).List()
	if err != nil {
		return Entry{}, false
	}
	for _, entry := range entries {
		if entry.ID == id && entry.Enabled {
			return entry, true
		}
	}
	return Entry{}, false
}

func (h *LocalHost) netFetch(ctx context.Context, data json.RawMessage) (json.RawMessage, error) {
	var body struct {
		URL     string            `json:"url"`
		Method  string            `json:"method,omitempty"`
		Headers map[string]string `json:"headers,omitempty"`
		Base64  string            `json:"base64,omitempty"`
	}
	if err := json.Unmarshal(data, &body); err != nil {
		return nil, err
	}
	target, err := url.Parse(body.URL)
	if err != nil || target.Hostname() == "" || target.Scheme != "http" && target.Scheme != "https" || target.User != nil || target.Fragment != "" {
		return nil, errors.New("net.fetch requires an absolute HTTP(S) URL without credentials or a fragment")
	}
	method := body.Method
	if method == "" {
		method = http.MethodGet
	}
	payload, err := base64.StdEncoding.DecodeString(body.Base64)
	if err != nil || len(payload) > 4<<20 {
		return nil, errors.New("request body must be valid base64 of at most 4 MiB")
	}
	request, err := http.NewRequestWithContext(ctx, method, target.String(), bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	for name, value := range body.Headers {
		if strings.EqualFold(name, "Host") || strings.EqualFold(name, "Cookie") || strings.HasPrefix(strings.ToLower(name), "sec-") {
			return nil, fmt.Errorf("header %s is forbidden", name)
		}
		request.Header.Set(name, value)
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	client := &http.Client{Transport: transport, Timeout: 30 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	response, err := client.Do(request)
	if err != nil {
		return nil, err
	}
	defer func() { _ = response.Body.Close() }()
	content, err := io.ReadAll(io.LimitReader(response.Body, 8<<20+1))
	if err != nil {
		return nil, err
	}
	if len(content) > 8<<20 {
		return nil, errors.New("response exceeds 8 MiB")
	}
	return json.Marshal(map[string]any{"status": response.StatusCode, "headers": response.Header, "base64": base64.StdEncoding.EncodeToString(content)})
}

var kvLocks sync.Map

func (h *LocalHost) kv(request HostRequest) (json.RawMessage, error) {
	var body struct {
		Scope string          `json:"scope"`
		Key   string          `json:"key"`
		Value json.RawMessage `json:"value,omitempty"`
	}
	if err := json.Unmarshal(request.Data, &body); err != nil || body.Key == "" || len(body.Key) > 256 {
		return nil, errors.New("kv requires a nonempty key of at most 256 bytes")
	}
	if body.Scope == "" {
		body.Scope = "global"
	}
	if body.Scope != "global" && body.Scope != "project" && body.Scope != "session" {
		return nil, errors.New("kv scope must be global, project or session")
	}
	path := filepath.Join(h.Home, "extension-data", request.Extension, "kv-"+body.Scope+".json")
	lockValue, _ := kvLocks.LoadOrStore(path, &sync.Mutex{})
	lock := lockValue.(*sync.Mutex)
	lock.Lock()
	defer lock.Unlock()
	values := map[string]json.RawMessage{}
	if data, err := os.ReadFile(path); err == nil {
		if err := json.Unmarshal(data, &values); err != nil {
			return nil, err
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	switch request.Operation {
	case "kv.get":
		value := values[body.Key]
		if len(value) == 0 {
			value = json.RawMessage("null")
		}
		return json.Marshal(map[string]any{"value": value})
	case "kv.put":
		if len(body.Value) > 64<<10 || !json.Valid(body.Value) {
			return nil, errors.New("kv value must be JSON of at most 64 KiB")
		}
		values[body.Key] = append(json.RawMessage(nil), body.Value...)
	case "kv.delete":
		delete(values, body.Key)
	}
	data, err := json.Marshal(values)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	temp := path + ".tmp"
	if err := os.WriteFile(temp, data, 0o600); err != nil {
		return nil, err
	}
	if err := os.Rename(temp, path); err != nil {
		_ = os.Remove(temp)
		return nil, err
	}
	return json.RawMessage(`{"ok":true}`), nil
}
