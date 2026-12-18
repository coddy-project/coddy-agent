//go:build http

package httpserver

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"net/textproto"
	"strconv"
	"strings"
	"time"

	"github.com/EvilFreelancer/coddy-agent/internal/agent"
	"github.com/EvilFreelancer/coddy-agent/internal/extensions"
	"golang.org/x/net/http/httpguts"
)

func (s *Server) registerExtensionBackendRoutes() {
	s.mux.HandleFunc("POST /coddy/extensions/{id}/methods/call", s.extensionMethodCall)
	s.mux.HandleFunc("POST /coddy/extensions/{id}/editor", s.extensionEditor)
	s.mux.HandleFunc("GET /coddy/extensions-events", s.extensionEventsStream)
	s.mux.HandleFunc("GET /coddy/modes", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"items": extensions.ListModes(s.activeCfg().Paths.Home)})
	})
	s.mux.HandleFunc("/coddy/extensions/{id}/api/{path...}", s.extensionBackendAPI)
	s.registerExtensionChannelWebhookRoute()
	s.registerExtensionBlobPublicationRoute()
	s.mux.HandleFunc("POST /coddy/extensions/{id}/tools/call", s.extensionToolCall)
	s.mux.HandleFunc("POST /coddy/extensions/{id}/questions/ask", s.extensionQuestionAsk)
	s.mux.HandleFunc("POST /coddy/extensions/{id}/questions/answer", s.extensionQuestionAnswer)
	s.mux.HandleFunc("POST /coddy/sessions/{id}/messages/append", s.extensionMessageAppend)
}

// Only api.call is reachable here. A public method name is data, never a
// guest operation such as a hook, a tool or the HTTP adapter.
func (s *Server) extensionMethodCall(w http.ResponseWriter, r *http.Request) {
	if media, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type")); media != "application/json" {
		http.Error(w, errorJSON("expected application/json"), http.StatusUnsupportedMediaType)
		return
	}
	var req struct {
		SHA256 string            `json:"sha256"`
		Method string            `json:"method"`
		Args   []json.RawMessage `json:"args"`
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<20))
	if errors.As(err, new(*http.MaxBytesError)) {
		http.Error(w, errorJSON("method request exceeds 1 MiB"), http.StatusRequestEntityTooLarge)
		return
	}
	if err != nil || json.Unmarshal(raw, &req) != nil || req.SHA256 == "" || req.Method == "" || req.Args == nil {
		http.Error(w, errorJSON("expected sha256, method and args array"), http.StatusBadRequest)
		return
	}
	entry, ok := extensionBackendEntry(s.activeCfg().Paths.Home, r.PathValue("id"), req.SHA256)
	if !ok || entry.API != 4 {
		http.Error(w, errorJSON("extension backend is unavailable or its digest changed"), http.StatusConflict)
		return
	}
	for _, method := range entry.Contributes.APIMethods {
		if method.Name != req.Method {
			continue
		}
		ctx := extensions.WithHostUses(r.Context(), method.Uses)
		result, err := s.invokeExtensionBackend(ctx, entry, "api.call", map[string]any{"method": method.Name, "args": req.Args})
		if err != nil {
			http.Error(w, errorJSON(err.Error()), http.StatusBadGateway)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		_ = json.NewEncoder(w).Encode(map[string]json.RawMessage{"result": result})
		return
	}
	http.Error(w, errorJSON("method is not published"), http.StatusForbidden)
}

func (s *Server) extensionEventsStream(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, errorJSON("streaming is unavailable"), http.StatusInternalServerError)
		return
	}
	events, unsubscribe := extensions.EventBusForHome(s.activeCfg().Paths.Home).Subscribe()
	defer unsubscribe()
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	_, _ = io.WriteString(w, ": extension events\n\n")
	flusher.Flush()
	heartbeat := time.NewTicker(15 * time.Second)
	defer heartbeat.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-heartbeat.C:
			_, _ = io.WriteString(w, ": keepalive\n\n")
			flusher.Flush()
		case event := <-events:
			payload, err := json.Marshal(event)
			if err != nil {
				continue
			}
			_, _ = io.WriteString(w, "event: extension_backend_event\ndata: "+string(payload)+"\n\n")
			flusher.Flush()
		}
	}
}

func extensionBackendEntry(home, id, digest string) (extensions.Entry, bool) {
	entries, err := extensions.NewStore(home).List()
	if err != nil {
		return extensions.Entry{}, false
	}
	for _, entry := range entries {
		if entry.ID == id && entry.Enabled && entry.HasBackend() && entry.SHA256 == digest {
			return entry, true
		}
	}
	return extensions.Entry{}, false
}

func (s *Server) invokeExtensionBackend(ctx context.Context, entry extensions.Entry, operation string, payload any) (json.RawMessage, error) {
	home := s.activeCfg().Paths.Home
	runtime, err := extensions.RuntimeForHome(home)
	if err != nil {
		return nil, err
	}
	callCtx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	return runtime.InvokeSession(callCtx, entry, operation, extensions.SessionContext{CWD: s.activeCfg().Paths.CWD}, payload, &extensions.LocalHost{Home: home, CWD: s.activeCfg().Paths.CWD})
}

var extensionRequestHeaderAllowlist = map[string]bool{
	"Accept": true, "Accept-Language": true, "Content-Encoding": true, "Content-Length": true,
	"Content-Type": true, "User-Agent": true, "X-Correlation-Id": true, "X-Request-Id": true,
}

func extensionRequestHeaders(headers http.Header) http.Header {
	out := make(http.Header)
	for name, values := range headers {
		canonical := textproto.CanonicalMIMEHeaderKey(name)
		if extensionRequestHeaderAllowlist[canonical] {
			out[canonical] = append([]string(nil), values...)
		}
	}
	return out
}

func (s *Server) extensionBackendAPI(w http.ResponseWriter, r *http.Request) {
	digest := r.URL.Query().Get("sha256")
	if digest == "" {
		digest = r.Header.Get("X-Coddy-Extension-SHA256")
	}
	entry, ok := extensionBackendEntry(s.activeCfg().Paths.Home, r.PathValue("id"), digest)
	if !ok {
		http.Error(w, errorJSON("extension backend is unavailable or its digest changed"), http.StatusConflict)
		return
	}
	home := s.activeCfg().Paths.Home
	body, err := readExtensionHTTPBodyForAPI(w, r, home, entry.ID, entry.API)
	if err != nil {
		status := http.StatusBadGateway
		if errors.Is(err, errExtensionAPIBodyTooLarge) {
			status = http.StatusRequestEntityTooLarge
		}
		http.Error(w, errorJSON(err.Error()), status)
		return
	}
	defer body.cleanup()
	response, err := s.invokeExtensionBackend(r.Context(), entry, "http.request", map[string]any{
		"method": r.Method, "path": r.PathValue("path"), "query": r.URL.RawQuery,
		"headers": extensionRequestHeaders(r.Header), "base64": body.base64, "body_handle": body.handle, "body_size": body.size,
	})
	if err != nil {
		http.Error(w, errorJSON(err.Error()), http.StatusBadGateway)
		return
	}
	var result extensionAPIResult
	if err := json.Unmarshal(response, &result); err != nil {
		http.Error(w, errorJSON("extension returned an invalid HTTP response"), http.StatusBadGateway)
		return
	}
	var blob *extensions.Blob
	if result.BodyHandle != "" {
		blob, err = extensions.BlobStoreForHome(home).Lookup(entry.ID, result.BodyHandle)
		if err != nil {
			http.Error(w, errorJSON("extension returned an unknown body handle"), http.StatusBadGateway)
			return
		}
		defer func() { _ = blob.Release() }()
	}
	if err := writeExtensionAPIResultBlob(w, result, blob); err != nil {
		writeExtensionAPIResultError(w, err)
		return
	}
}

// extensionAPIResult is a v2 WASM backend's answer to http.request as it comes
// off the wire; writeExtensionAPIResult maps it onto the Coddy origin.
type extensionResponseStartedError struct{ err error }

func (e *extensionResponseStartedError) Error() string { return e.err.Error() }
func (e *extensionResponseStartedError) Unwrap() error { return e.err }

func writeExtensionAPIResultError(w http.ResponseWriter, err error) {
	var started *extensionResponseStartedError
	if errors.As(err, &started) {
		return
	}
	http.Error(w, errorJSON(err.Error()), http.StatusBadGateway)
}

type extensionAPIResult struct {
	Status     int               `json:"status,omitempty"`
	Headers    map[string]string `json:"headers,omitempty"`
	Base64     string            `json:"base64,omitempty"`
	BodyHandle string            `json:"body_handle,omitempty"`
	Data       json.RawMessage   `json:"data,omitempty"`
}

// extensionAPIContentHeaders lists the response headers an extension backend
// may set on the Coddy origin: content metadata only. An allowlist, so
// Set-Cookie, Location, WWW-Authenticate and the hop-by-hop headers are never
// copied - an enabled extension must not set cookies for the origin, redirect
// it or answer with an authentication challenge.
var extensionAPIContentHeaders = map[string]bool{
	"Content-Disposition": true,
	"Content-Language":    true,
	"Content-Type":        true,
}

// extensionAPIStatus maps a backend-chosen status onto one the Coddy origin may
// emit. The route serves content or an error: anything outside 2xx and
// 4xx-5xx - a 3xx above all, which would turn the origin into a redirector -
// becomes 502.
func extensionAPIStatus(status int) int {
	if (status >= 200 && status <= 299) || (status >= 400 && status <= 599) {
		return status
	}
	return http.StatusBadGateway
}

// writeExtensionAPIResult writes a backend's http.request answer onto the
// Coddy origin, copying only the content headers of extensionAPIContentHeaders
// and clamping the status with extensionAPIStatus. It writes nothing when the
// base64 body does not decode.
func writeExtensionAPIResult(w http.ResponseWriter, result extensionAPIResult) error {
	return writeExtensionAPIResultBlob(w, result, nil)
}

func writeExtensionAPIResultBlob(w http.ResponseWriter, result extensionAPIResult, blob *extensions.Blob) error {
	var content []byte
	var reader io.Reader
	hasBody := false
	if result.BodyHandle != "" {
		if blob == nil || blob.Size() > maxExtensionAPIBodyBytes {
			return errors.New("extension returned an invalid body handle")
		}
		file, err := blob.Reader()
		if err != nil {
			return err
		}
		defer func() { _ = file.Close() }()
		reader, hasBody = file, true
		w.Header().Set("Content-Length", strconv.FormatInt(blob.Size(), 10))
	} else if result.Base64 != "" {
		decoded, err := base64.StdEncoding.DecodeString(result.Base64)
		if err != nil {
			return errors.New("extension returned invalid binary content")
		}
		content, hasBody = decoded, true
	} else if len(result.Data) > 0 {
		content, hasBody = result.Data, true
	}
	for name, value := range result.Headers {
		canonical := textproto.CanonicalMIMEHeaderKey(name)
		if !extensionAPIContentHeaders[canonical] || !httpguts.ValidHeaderFieldValue(value) {
			continue
		}
		w.Header().Set(canonical, value)
	}
	if len(result.Data) > 0 && result.Base64 == "" && result.BodyHandle == "" {
		w.Header().Set("Content-Type", "application/json")
	}
	// The route is a machine API, not an extension-hosted document surface.
	// Attachment plus nosniff keeps HTML, SVG and type confusion from becoming
	// active Coddy-origin content, while fetch() and other machine clients can
	// still read the body normally. CSP is defense in depth for a client that
	// renders the response despite the download instruction.
	w.Header().Set("Content-Disposition", "attachment")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "sandbox; default-src 'none'")
	status := result.Status
	if status == 0 {
		status = http.StatusOK
		if !hasBody {
			status = http.StatusNoContent
		}
	} else {
		status = extensionAPIStatus(status)
	}
	w.WriteHeader(status)
	if reader != nil {
		_, err := io.Copy(w, reader)
		if err != nil {
			return &extensionResponseStartedError{err: err}
		}
	}
	if hasBody {
		_, _ = w.Write(content)
	}
	return nil
}

func (s *Server) tryExtensionHostRequest(ctx context.Context, id, digest string, body any) (json.RawMessage, bool, error) {
	entry, ok := extensionBackendEntry(s.activeCfg().Paths.Home, id, digest)
	if !ok {
		return nil, false, nil
	}
	response, err := s.invokeExtensionBackend(ctx, entry, "extension.request", body)
	if err != nil {
		return nil, true, err
	}
	var result struct {
		Data json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(response, &result); err != nil {
		return nil, true, errors.New("extension host response must be an object with data")
	}
	if len(result.Data) == 0 {
		result.Data = json.RawMessage("null")
	}
	return result.Data, true, nil
}

func extensionActionEntry(home, id, digest, operation string) (extensions.Entry, bool) {
	entry, ok := extensions.FindEnabledEntry(home, id)
	// A package needs no backend to act for its own page: the permissions
	// alone grant it, as they do a manifest-only package on API 2.
	return entry, ok && entry.API >= 2 && entry.SHA256 == digest && entry.AllowsHostOperation(operation)
}

func extensionActionBody(w http.ResponseWriter, r *http.Request) (map[string]json.RawMessage, bool) {
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<20))
	if err != nil {
		http.Error(w, errorJSON("extension action body exceeds 1 MiB"), http.StatusRequestEntityTooLarge)
		return nil, false
	}
	var body map[string]json.RawMessage
	if err := json.Unmarshal(data, &body); err != nil {
		http.Error(w, errorJSON("extension action must be a JSON object"), http.StatusBadRequest)
		return nil, false
	}
	return body, true
}

func extensionActionDigest(body map[string]json.RawMessage) string {
	var digest string
	_ = json.Unmarshal(body["sha256"], &digest)
	return digest
}

func extensionActionString(body map[string]json.RawMessage, name string) string {
	var value string
	_ = json.Unmarshal(body[name], &value)
	return strings.TrimSpace(value)
}

func (s *Server) extensionToolCall(w http.ResponseWriter, r *http.Request) {
	body, ok := extensionActionBody(w, r)
	if !ok {
		return
	}
	entry, allowed := extensionActionEntry(s.activeCfg().Paths.Home, r.PathValue("id"), extensionActionDigest(body), "tools.call")
	if !allowed {
		http.Error(w, errorJSON("tool calling is not granted to this extension digest"), http.StatusForbidden)
		return
	}
	name := extensionActionString(body, "name")
	arguments := body["arguments"]
	sessionID := extensionActionString(body, "session_id")
	if name == "" || !json.Valid(arguments) || sessionID == "" {
		http.Error(w, errorJSON("tools.call requires name, arguments and session_id"), http.StatusBadRequest)
		return
	}
	state, err := s.mgr.LoadHTTPSession(r.Context(), sessionID)
	if err != nil || state == nil {
		http.Error(w, errorJSON("session does not exist"), http.StatusNotFound)
		return
	}
	result, err := agent.NewAgent(s.activeCfg(), state, nil, s.log).CallExtensionTool(r.Context(), entry.ID, name, arguments)
	if err != nil {
		http.Error(w, errorJSON(err.Error()), http.StatusBadRequest)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write(result)
}

func (s *Server) extensionQuestionAsk(w http.ResponseWriter, r *http.Request) {
	body, ok := extensionActionBody(w, r)
	if !ok {
		return
	}
	entry, allowed := extensionActionEntry(s.activeCfg().Paths.Home, r.PathValue("id"), extensionActionDigest(body), "questions.ask")
	if !allowed {
		http.Error(w, errorJSON("question asking is not granted to this extension digest"), http.StatusForbidden)
		return
	}
	result, err := extensions.QuestionBrokerForHome(s.activeCfg().Paths.Home).Ask(r.Context(), s.activeCfg().Paths.Home, entry.ID, extensionActionString(body, "session_id"), body["payload"])
	if err != nil {
		http.Error(w, errorJSON(err.Error()), http.StatusBadRequest)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write(result)
}

func (s *Server) extensionQuestionAnswer(w http.ResponseWriter, r *http.Request) {
	body, ok := extensionActionBody(w, r)
	if !ok {
		return
	}
	entry, allowed := extensionActionEntry(s.activeCfg().Paths.Home, r.PathValue("id"), extensionActionDigest(body), "questions.answer")
	if !allowed {
		http.Error(w, errorJSON("question answering is not granted to this extension digest"), http.StatusForbidden)
		return
	}
	if err := extensions.QuestionBrokerForHome(s.activeCfg().Paths.Home).Answer(entry.ID, extensionActionString(body, "session_id"), extensionActionString(body, "request_id"), body["payload"]); err != nil {
		http.Error(w, errorJSON(err.Error()), http.StatusConflict)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = io.WriteString(w, `{"ok":true}`)
}

// extensionActionText reads a free-form text field without trimming it:
// whitespace at the edges is content in a chat message, unlike in identifiers.
func extensionActionText(body map[string]json.RawMessage, name string) string {
	var value string
	if raw, ok := body[name]; ok {
		_ = json.Unmarshal(raw, &value)
	}
	return value
}

func (s *Server) extensionMessageAppend(w http.ResponseWriter, r *http.Request) {
	body, ok := extensionActionBody(w, r)
	if !ok {
		return
	}
	_, allowed := extensionActionEntry(s.activeCfg().Paths.Home, extensionActionString(body, "extension"), extensionActionDigest(body), "sessions.append")
	if !allowed {
		http.Error(w, errorJSON("message appending is not granted to this extension digest"), http.StatusForbidden)
		return
	}
	if err := s.mgr.AppendSessionMessage(r.Context(), r.PathValue("id"), extensionActionString(body, "role"), extensionActionText(body, "content")); err != nil {
		http.Error(w, errorJSON(err.Error()), http.StatusBadRequest)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = io.WriteString(w, `{"ok":true}`)
}
