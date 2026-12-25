//go:build http

package httpserver

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/EvilFreelancer/coddy-agent/internal/extensions"
	"github.com/EvilFreelancer/coddy-agent/internal/extensionviews"
)

type viewClient struct {
	mu                 sync.Mutex
	host               *extensionviews.Host
	session, home, cwd string
	auth               [32]byte
	expires            *time.Timer
}

// A lease belongs to one browser tab. Each refresh drains that session's
// private feed. No guest operation or filesystem path is accepted from HTTP.
func (s *Server) registerViewRoutes() {
	var mu sync.Mutex
	clients := map[string]*viewClient{}
	drop := func(key string, c *viewClient) {
		mu.Lock()
		if clients[key] != c {
			mu.Unlock()
			return
		}
		delete(clients, key)
		mu.Unlock()
		c.mu.Lock()
		defer c.mu.Unlock()
		c.host.Close()
	}
	s.mux.HandleFunc("POST /coddy/extensions/views", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		var req struct {
			Session string                `json:"session"`
			Token   string                `json:"token"`
			Input   *extensionviews.Input `json:"input"`
			Width   int                   `json:"width"`
			Height  int                   `json:"height"`
			Browser bool                  `json:"browser"`
			Close   bool                  `json:"close"`
		}
		if !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") || json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&req) != nil || req.Session == "" {
			http.Error(w, errorJSON("invalid view request"), http.StatusBadRequest)
			return
		}
		home := s.activeCfg().Paths.Home
		auth := sha256.Sum256([]byte(r.Header.Get("Authorization") + "\x00" + r.Header.Get("Cookie")))
		token := req.Token
		if s.mgr == nil {
			http.Error(w, errorJSON("session unavailable"), http.StatusNotFound)
			return
		}
		state, err := s.mgr.LoadHTTPSession(r.Context(), req.Session)
		if err != nil || state == nil {
			http.Error(w, errorJSON("session unavailable"), http.StatusNotFound)
			return
		}
		cwd := state.GetCWD()
		mu.Lock()
		c := clients[token]
		if token == "" && !req.Close && req.Input == nil && len(clients) < 32 {
			token = rand.Text()
			c = &viewClient{host: extensionviews.New(home, req.Session, cwd, "web"), auth: auth, session: req.Session, home: home, cwd: cwd}
			clients[token] = c
			c.expires = time.AfterFunc(90*time.Second, func() { drop(token, c) })
		}
		mu.Unlock()
		if c == nil || c.auth != auth || c.home != home || c.session != req.Session || c.cwd != cwd {
			http.Error(w, errorJSON("view expired"), http.StatusConflict)
			return
		}
		if req.Close {
			c.expires.Stop()
			drop(token, c)
			w.WriteHeader(http.StatusNoContent)
			return
		}
		c.mu.Lock()
		defer c.mu.Unlock()
		c.expires.Reset(90 * time.Second)
		sources := []string{}
		if req.Browser {
			sources = append(sources, "browser")
		}
		c.host.CaptureSources(sources)
		frames, err := c.host.Step(r.Context(), req.Width, req.Height, req.Input)
		if err != nil {
			http.Error(w, errorJSON("refresh views"), http.StatusConflict)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"token": token, "frames": frames})
	})
	s.mux.HandleFunc("GET /coddy/extensions/views/preferences", func(w http.ResponseWriter, r *http.Request) {
		prefs, err := extensions.NewStore(s.activeCfg().Paths.Home).ViewPreferences()
		if err != nil {
			http.Error(w, errorJSON("cannot read preferences"), http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		_ = json.NewEncoder(w).Encode(prefs)
	})
	s.mux.HandleFunc("PUT /coddy/extensions/views/preferences", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			ID, SHA256, Contribution, Surface string
			Visible                           *bool
		}
		if !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") || json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&req) != nil {
			http.Error(w, errorJSON("invalid preference"), http.StatusBadRequest)
			return
		}
		if err := extensions.NewStore(s.activeCfg().Paths.Home).SetViewPreference(req.ID, req.SHA256, req.Contribution, req.Surface, req.Visible); err != nil {
			http.Error(w, errorJSON("unavailable view or surface"), http.StatusConflict)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
}
