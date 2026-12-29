package extensions

import (
	"bytes"
	"context"
	"crypto/sha256"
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
	if caller, ok := callingEntry(ctx); ok && caller.API >= 3 {
		if caller.ID != request.Extension {
			return nil, &HostCallError{Code: "permission_denied", Message: "cannot call the host as another extension"}
		}
		store := NewStore(h.Home)
		if !store.authorizedHostCall(ctx) {
			current, err := store.enabledEntry(caller.ID, caller.SHA256)
			if err != nil {
				return nil, ErrUnavailable
			}
			ctx = withCallingEntry(ctx, current)
			ctx = context.WithValue(ctx, authorizedStoreKey{}, store.dir)
		}
	}
	switch request.Operation {
	case "workspace.read":
		return h.workspaceRead(request.Data)
	case "workspace.write":
		return h.workspaceWrite(ctx, request)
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
		return h.netFetch(ctx, request)
	case "time.now":
		now := time.Now()
		return json.Marshal(map[string]any{"unix_ms": now.UnixMilli(), "iso": now.UTC().Format(time.RFC3339Nano)})
	case "time.sleep":
		return h.timeSleep(ctx, request.Data)
	case "blob.create", "blob.write", "blob.read", "blob.stat", "blob.release", "blob.publish":
		return h.blobCall(request)
	case "channel.deliver", "channel.answer", "channel.health", "channel.stop", "channel.command", "channel.admins", "channel.admitted":
		return ChannelHostBrokerForHome(h.Home).Call(ctx, request)
	case "crypto.hmac":
		return h.cryptoHMAC(ctx, request)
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

func (h *LocalHost) workspaceCWD() (string, error) {
	cwd := strings.TrimSpace(h.CWD)
	if cwd == "" || cwd == "." || !filepath.IsAbs(cwd) {
		return "", errors.New("a workspace is unavailable in this extension context")
	}
	return cwd, nil
}

func (h *LocalHost) workspaceRoot(raw string) (*os.Root, string, error) {
	if strings.TrimSpace(raw) == "" {
		return nil, "", errors.New("path is required")
	}
	cwd, err := h.workspaceCWD()
	if err != nil {
		return nil, "", err
	}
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

func (h *LocalHost) workspaceWrite(ctx context.Context, request HostRequest) (json.RawMessage, error) {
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
	entry, ok := h.grantedEntry(ctx, request.Extension)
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
	beforeBytes := int64(0)
	if info, statErr := root.Stat(name); statErr == nil {
		beforeBytes = info.Size()
	}
	if h.Events != nil {
		h.Events.Publish("file.edit_proposed", FileEditEventData(request.SessionID, request.Extension, filepath.Join(h.CWD, name), beforeBytes, int64(len(content))))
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
		h.Events.Publish("file.edit_applied", FileEditEventData(request.SessionID, request.Extension, filepath.Join(h.CWD, name), beforeBytes, int64(len(content))))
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

// extensionProcessEnv keeps the small non-secret environment a directly
// executed program needs to run. Coddy itself commonly carries provider
// tokens, HTTP credentials and proxy settings in its environment; those are
// configuration of the host process, not input the operator granted to an
// extension, so the child never inherits them implicitly.
func extensionProcessEnv() []string {
	allowed := map[string]bool{
		"PATH": true, "PATHEXT": true,
		"HOME": true, "USERPROFILE": true, "HOMEDRIVE": true, "HOMEPATH": true,
		"USER": true, "LOGNAME": true, "SHELL": true,
		"LANG": true, "LC_ALL": true, "LC_CTYPE": true, "TZ": true,
		"TMPDIR": true, "TEMP": true, "TMP": true,
		"SYSTEMROOT": true, "SYSTEMDRIVE": true, "WINDIR": true, "COMSPEC": true,
		"APPDATA": true, "LOCALAPPDATA": true, "PROGRAMDATA": true,
		"XDG_CONFIG_HOME": true, "XDG_DATA_HOME": true, "XDG_CACHE_HOME": true,
		"SSL_CERT_FILE": true, "SSL_CERT_DIR": true, "NODE_EXTRA_CA_CERTS": true,
		"SSH_AUTH_SOCK": true,
	}
	env := make([]string, 0, len(allowed))
	for _, item := range os.Environ() {
		name, _, ok := strings.Cut(item, "=")
		if ok && allowed[strings.ToUpper(name)] {
			env = append(env, item)
		}
	}
	return env
}

func (h *LocalHost) processExec(ctx context.Context, request HostRequest) (json.RawMessage, error) {
	entry, ok := h.grantedEntry(ctx, request.Extension)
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
	cwd, err := h.workspaceCWD()
	if err != nil {
		return nil, err
	}
	command := exec.CommandContext(ctx, body.Program, body.Args...)
	command.Dir = cwd
	command.Env = extensionProcessEnv()
	stdout, stderr := &cappedBuffer{limit: 8 << 20}, &cappedBuffer{limit: 8 << 20}
	command.Stdout, command.Stderr = stdout, stderr
	platform.AdaptCommand(command)
	err = command.Run()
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
	entry, err := NewStore(h.Home).verifiedEntry(id)
	return entry, err == nil && entry.Enabled
}

func (h *LocalHost) grantedEntry(ctx context.Context, id string) (Entry, bool) {
	if entry, ok := callingEntry(ctx); ok && entry.API >= 3 && NewStore(h.Home).authorizedHostCall(ctx) {
		return entry, entry.ID == id
	}
	return h.entry(id)
}

func (h *LocalHost) netFetch(ctx context.Context, request HostRequest) (json.RawMessage, error) {
	var body fetchRequest
	if err := json.Unmarshal(request.Data, &body); err != nil {
		return nil, err
	}
	caller, _ := callingEntry(ctx)
	var policy *fetchPolicy
	var err error
	if caller.API >= 3 && NewStore(h.Home).authorizedHostCall(ctx) {
		policy, err = h.fetchPolicyFromEntry(caller)
	} else {
		policy, err = h.fetchPolicyFor(caller)
	}
	if err != nil {
		return nil, err
	}
	if err := policy.setTimeout(body.TimeoutMS); err != nil {
		return nil, err
	}
	expandedURL, err := policy.substitute(body.URL)
	if err != nil {
		return nil, err
	}
	target, err := url.Parse(expandedURL)
	if err != nil || target.Hostname() == "" || target.Scheme != "http" && target.Scheme != "https" || target.User != nil || target.Fragment != "" {
		return nil, errors.New("net.fetch requires an absolute HTTP(S) URL without credentials or a fragment")
	}
	if !policy.net.AllowsHost(target.Host, target.Scheme) {
		return nil, &HostCallError{Code: "forbidden", Message: "request host is not allowed by backend.net.hosts in the extension manifest"}
	}
	method := body.Method
	if method == "" {
		method = http.MethodGet
	}
	payload, err := base64.StdEncoding.DecodeString(body.Base64)
	if err != nil || len(payload) > maxFetchBody {
		return nil, errors.New("request body must be valid base64 of at most 4 MiB")
	}
	var reader io.Reader = bytes.NewReader(payload)
	length := int64(len(payload))
	var closer io.Closer
	contentType := ""
	if policy.v3 {
		reader, length, closer, contentType, err = policy.requestBody(&body, payload)
		if err != nil {
			return nil, err
		}
	}
	defer func() {
		if closer != nil {
			_ = closer.Close()
		}
	}()
	httpRequest, err := http.NewRequestWithContext(ctx, method, target.String(), reader)
	if err != nil {
		return nil, err
	}
	httpRequest.ContentLength = length
	for name, value := range body.Headers {
		if strings.EqualFold(name, "Host") || strings.EqualFold(name, "Cookie") || strings.HasPrefix(strings.ToLower(name), "sec-") {
			return nil, fmt.Errorf("header %s is forbidden", name)
		}
		if value, err = policy.substitute(value); err != nil {
			return nil, err
		}
		httpRequest.Header.Set(name, value)
	}
	if contentType != "" {
		// The host assembles a multipart body, so it owns its boundary.
		httpRequest.Header.Set("Content-Type", contentType)
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	defer transport.CloseIdleConnections()
	transport.Proxy = nil
	if err := policy.configure(transport); err != nil {
		return nil, err
	}
	client := &http.Client{Transport: transport, Timeout: policy.timeout, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	response, err := client.Do(httpRequest)
	if err != nil {
		if policy.v3 {
			var requestErr *url.Error
			if expandedURL != body.URL && errors.As(err, &requestErr) {
				// net/http may re-encode parts of the URL. Do not return any
				// representation of a URL that contained a substituted secret.
				err = &url.Error{Op: requestErr.Op, URL: "[redacted]", Err: requestErr.Err}
			}
			failure := policy.networkError(err)
			if policy.net != nil && policy.net.CAFile == "" && strings.Contains(strings.ToLower(failure.Message), "certificate") {
				failure.Message += "; if this platform uses an additional root certificate, add its PEM bundle as backend.net.ca_file"
			}
			return nil, failure
		}
		return nil, err
	}
	defer func() { _ = response.Body.Close() }()
	if policy.v3 {
		for name, values := range response.Header {
			if policy.scrub(name) != name {
				delete(response.Header, name)
				continue
			}
			for index, value := range values {
				values[index] = policy.scrub(value)
			}
			response.Header[name] = values
		}
		if body.ResponseBody == "handle" && response.StatusCode >= 200 && response.StatusCode < 300 {
			return policy.responseBlob(response)
		}
	}
	content, err := io.ReadAll(io.LimitReader(response.Body, 8<<20+1))
	if err != nil {
		if policy.v3 {
			return nil, policy.networkError(err)
		}
		return nil, err
	}
	if len(content) > 8<<20 {
		return nil, errors.New("response exceeds 8 MiB")
	}
	return json.Marshal(map[string]any{"status": response.StatusCode, "headers": response.Header, "base64": base64.StdEncoding.EncodeToString(content)})
}

// maxSleep is the longest one time.sleep holds a guest: long enough to wait
// out a rate limit the platform named, short enough that a stop is prompt.
const maxSleep = 10 * time.Minute

// timeSleep holds the guest for the asked milliseconds. A guest that sleeps
// by itself burns its instance's CPU on the clock, since wazero runs it on
// one thread; here the thread waits on a timer instead. When the host stops
// the guest the call says so rather than failing: the guest ends its work
// and returns.
func (h *LocalHost) timeSleep(ctx context.Context, data json.RawMessage) (json.RawMessage, error) {
	var body struct {
		MS int64 `json:"ms"`
	}
	if err := json.Unmarshal(data, &body); err != nil || body.MS < 0 || body.MS > int64(maxSleep/time.Millisecond) {
		return nil, &HostCallError{Code: "invalid_request", Message: "ms must be between 0 and 600000"}
	}
	timer := time.NewTimer(time.Duration(body.MS) * time.Millisecond)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return json.RawMessage(`{"cancelled":true}`), nil
	case <-timer.C:
		return json.RawMessage(`{"cancelled":false}`), nil
	}
}

// blobCall is the blob side of the ABI: bodies stay on the host's disk and
// the guest works with a handle.
func (h *LocalHost) blobCall(request HostRequest) (json.RawMessage, error) {
	store := BlobStoreForHome(h.Home)
	switch request.Operation {
	case "blob.create":
		var body struct {
			Name string `json:"name"`
			MIME string `json:"mime,omitempty"`
		}
		if err := json.Unmarshal(request.Data, &body); err != nil {
			return nil, invalidFetch("blob.create needs a name")
		}
		blob, err := store.Create(request.Extension, body.Name, body.MIME)
		if err != nil {
			return nil, err
		}
		return json.Marshal(map[string]any{"handle": blob.Handle, "max_bytes": maxBlobBytes})
	case "blob.write":
		var body struct {
			Handle string `json:"handle"`
			Offset int64  `json:"offset"`
			Base64 string `json:"base64"`
		}
		if err := json.Unmarshal(request.Data, &body); err != nil {
			return nil, invalidFetch("blob.write needs a handle, an offset and base64")
		}
		data, err := base64.StdEncoding.DecodeString(body.Base64)
		if err != nil || len(data) > maxBlobChunk {
			return nil, &HostCallError{Code: "too_large", Message: "one blob.write takes at most 2 MiB"}
		}
		blob, err := store.Lookup(request.Extension, body.Handle)
		if err != nil {
			return nil, err
		}
		if _, err := blob.WriteAt(data, body.Offset); err != nil {
			return nil, err
		}
		return json.Marshal(map[string]any{"size": blob.Size()})
	case "blob.read":
		var body struct {
			Handle string `json:"handle"`
			Offset int64  `json:"offset"`
			Limit  int    `json:"limit,omitempty"`
		}
		if err := json.Unmarshal(request.Data, &body); err != nil {
			return nil, invalidFetch("blob.read needs a handle")
		}
		limit := body.Limit
		if limit == 0 {
			limit = maxBlobChunk
		}
		if body.Offset < 0 || limit < 1 || limit > maxBlobChunk {
			return nil, invalidFetch("blob.read offset must not be negative and limit must be between 1 byte and 2 MiB")
		}
		blob, err := store.Lookup(request.Extension, body.Handle)
		if err != nil {
			return nil, err
		}
		reader, err := blob.Reader()
		if err != nil {
			return nil, err
		}
		defer func() { _ = reader.Close() }()
		if _, err := reader.Seek(body.Offset, io.SeekStart); err != nil {
			return nil, err
		}
		data, err := io.ReadAll(io.LimitReader(reader, int64(limit)))
		if err != nil {
			return nil, err
		}
		return json.Marshal(map[string]any{"base64": base64.StdEncoding.EncodeToString(data), "size": blob.Size()})
	case "blob.stat":
		var body struct {
			Handle string `json:"handle"`
		}
		if err := json.Unmarshal(request.Data, &body); err != nil {
			return nil, invalidFetch("blob.stat needs a handle")
		}
		blob, err := store.Lookup(request.Extension, body.Handle)
		if err != nil {
			return nil, err
		}
		return json.Marshal(map[string]any{
			"handle": blob.Handle, "name": blob.Name, "mime": blob.MIME, "size": blob.Size(), "attached": blob.Attached,
		})
	case "blob.publish":
		var body struct {
			Handle string `json:"handle"`
			TTLMS  int    `json:"ttl_ms,omitempty"`
		}
		if err := json.Unmarshal(request.Data, &body); err != nil {
			return nil, invalidFetch("blob.publish needs a handle")
		}
		if body.TTLMS == 0 {
			body.TTLMS = 600000
		}
		published, err := store.Publish(request.Extension, body.Handle, time.Duration(body.TTLMS)*time.Millisecond)
		if err != nil {
			return nil, err
		}
		return json.Marshal(published)
	default: // blob.release
		var body struct {
			Handle string `json:"handle"`
		}
		if err := json.Unmarshal(request.Data, &body); err != nil {
			return nil, invalidFetch("blob.release needs a handle")
		}
		blob, err := store.Lookup(request.Extension, body.Handle)
		if err != nil {
			return nil, err
		}
		if err := blob.Release(); err != nil {
			return nil, err
		}
		return json.RawMessage(`{"ok":true}`), nil
	}
}

var kvLocks sync.Map

func (h *LocalHost) kv(request HostRequest) (json.RawMessage, error) {
	var body struct {
		Scope     string          `json:"scope"`
		Key       string          `json:"key"`
		Versioned bool            `json:"versioned"`
		IfMatch   *string         `json:"if_match"`
		Value     json.RawMessage `json:"value,omitempty"`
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
	scopeFile := "kv-global.json"
	switch body.Scope {
	case "project":
		cwd, err := h.workspaceCWD()
		if err != nil {
			return nil, errors.New("project-scoped kv requires a workspace")
		}
		sum := sha256.Sum256([]byte(cwd))
		scopeFile = fmt.Sprintf("kv-project-%x.json", sum[:])
	case "session":
		if strings.TrimSpace(request.SessionID) == "" {
			return nil, errors.New("session-scoped kv requires a session id")
		}
		sum := sha256.Sum256([]byte(request.SessionID))
		scopeFile = fmt.Sprintf("kv-session-%x.json", sum[:])
	}
	dir := filepath.Join(h.Home, "extension-data", request.Extension)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	path := filepath.Join(dir, scopeFile)
	lockValue, _ := kvLocks.LoadOrStore(path, &sync.Mutex{})
	lock := lockValue.(*sync.Mutex)
	lock.Lock()
	defer lock.Unlock()
	// The console, serve and scheduler are separate processes over one Coddy
	// home. The mutex covers this process; the flock covers the rest of the
	// read-modify-write cycle.
	unlock, err := platform.LockFile(filepath.Join(dir, "kv.lock"))
	if err != nil {
		return nil, err
	}
	defer unlock()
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
		if body.Versioned {
			return json.Marshal(map[string]any{"value": value, "version": fmt.Sprintf("%x", sha256.Sum256(values[body.Key]))})
		}
		return json.Marshal(map[string]any{"value": value})
	case "kv.put":
		// Compare under both locks, before replacing the scope file.
		if body.IfMatch != nil && *body.IfMatch != fmt.Sprintf("%x", sha256.Sum256(values[body.Key])) {
			return json.RawMessage(`{"ok":false,"conflict":true}`), nil
		}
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
	if request.Operation == "kv.put" && len(data) > 1<<20 {
		return nil, errors.New("kv scope exceeds 1 MiB")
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
