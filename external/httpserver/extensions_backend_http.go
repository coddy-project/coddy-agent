//go:build http

package httpserver

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"time"

	"github.com/EvilFreelancer/coddy-agent/internal/extensions"
)

func (s *Server) registerExtensionBackendRoutes() {
	s.mux.HandleFunc("GET /coddy/extensions-events", s.extensionEventsStream)
	s.mux.HandleFunc("GET /coddy/modes", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"items": extensions.ListModes(s.activeCfg().Paths.Home)})
	})
	s.mux.HandleFunc("/coddy/extensions/{id}/api/{path...}", s.extensionBackendAPI)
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
		if entry.ID == id && entry.Enabled && entry.API == 2 && entry.Backend.Type != "" && entry.SHA256 == digest {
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
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 4<<20))
	if err != nil {
		http.Error(w, errorJSON("request body exceeds 4 MiB"), http.StatusRequestEntityTooLarge)
		return
	}
	response, err := s.invokeExtensionBackend(r.Context(), entry, "http.request", map[string]any{
		"method": r.Method, "path": r.PathValue("path"), "query": r.URL.RawQuery, "base64": base64.StdEncoding.EncodeToString(body),
	})
	if err != nil {
		http.Error(w, errorJSON(err.Error()), http.StatusBadGateway)
		return
	}
	var result struct {
		Status  int               `json:"status,omitempty"`
		Headers map[string]string `json:"headers,omitempty"`
		Base64  string            `json:"base64,omitempty"`
		Data    json.RawMessage   `json:"data,omitempty"`
	}
	if err := json.Unmarshal(response, &result); err != nil {
		http.Error(w, errorJSON("extension returned an invalid HTTP response"), http.StatusBadGateway)
		return
	}
	for name, value := range result.Headers {
		w.Header().Set(name, value)
	}
	if result.Base64 != "" {
		content, err := base64.StdEncoding.DecodeString(result.Base64)
		if err != nil {
			http.Error(w, errorJSON("extension returned invalid binary content"), http.StatusBadGateway)
			return
		}
		if result.Status == 0 {
			result.Status = http.StatusOK
		}
		w.WriteHeader(result.Status)
		_, _ = w.Write(content)
		return
	}
	if len(result.Data) > 0 {
		w.Header().Set("Content-Type", "application/json")
		if result.Status == 0 {
			result.Status = http.StatusOK
		}
		w.WriteHeader(result.Status)
		_, _ = w.Write(result.Data)
		return
	}
	status := result.Status
	if status == 0 {
		status = http.StatusNoContent
	}
	w.WriteHeader(status)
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
