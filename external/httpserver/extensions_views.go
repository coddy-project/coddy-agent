//go:build http

package httpserver

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/EvilFreelancer/coddy-agent/internal/extensions"
	"github.com/EvilFreelancer/coddy-agent/internal/extensionviews"
)

type viewClient struct {
	mu                          sync.Mutex
	host                        *extensionviews.Host
	session, home, cwd, surface string
	auth                        [32]byte
	expires                     *time.Timer
}

// Match authGate's credential inputs, not the Cookie header's serialization or
// unrelated browser preferences. Admission itself remains with authGate.
func viewLeaseAuth(r *http.Request) [32]byte {
	credentials := []string{bearerToken(r), opaqueCookie(r, oidcSessionCookie)}
	for _, name := range []string{sessionCookieName(r), tgSessionCookieName(r), browserSessionCookieName(r)} {
		value := ""
		if cookie, err := r.Cookie(name); err == nil && cookie.Value != "" {
			value = name + "=" + cookie.Value
		}
		credentials = append(credentials, value)
	}
	return sha256.Sum256([]byte(strings.Join(credentials, "\x00")))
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
		c.expires.Stop()
		mu.Unlock()
		c.mu.Lock()
		defer c.mu.Unlock()
		c.host.Close()
	}
	s.mux.HandleFunc("POST /coddy/extensions/views", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		var req struct {
			Session  string                `json:"session"`
			Token    string                `json:"token"`
			Input    *extensionviews.Input `json:"input"`
			Width    int                   `json:"width"`
			Height   int                   `json:"height"`
			Viewport json.RawMessage       `json:"viewport"`
			Browser  bool                  `json:"browser"`
			Close    bool                  `json:"close"`
		}
		if !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") || json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&req) != nil || req.Session == "" {
			http.Error(w, errorJSON("invalid view request"), http.StatusBadRequest)
			return
		}
		surface := "web"
		ctx := r.Context()
		if _, ok := ctx.Value(localConsoleCWDKey{}).(string); ok {
			surface = "cli"
			// Only the authenticated IPC handler can install the console marker.
			if len(req.Viewport) != 0 && !req.Close {
				var viewport extensionviews.Viewport
				if json.Unmarshal(req.Viewport, &viewport) != nil {
					http.Error(w, errorJSON("invalid view request"), http.StatusBadRequest)
					return
				}
				ctx = extensionviews.WithViewport(ctx, viewport)
			}
		}
		home := s.activeCfg().Paths.Home
		auth := viewLeaseAuth(r)
		token := req.Token
		opening := token == "" && !req.Close && req.Input == nil
		// An attached console polls even before the first extension is installed.
		// Avoid loading a session and reserving a lease just to return no frames.
		if opening && surface == "cli" {
			entries, err := extensions.NewStore(home).ViewEntries()
			if err != nil {
				http.Error(w, errorJSON("refresh views"), http.StatusConflict)
				return
			}
			if !slices.ContainsFunc(entries, func(e extensions.Entry) bool {
				return e.Enabled && e.Views != nil && slices.Contains(e.Views.Surfaces, "cli")
			}) {
				w.WriteHeader(http.StatusNoContent)
				return
			}
		}
		var c *viewClient
		if !opening {
			mu.Lock()
			c = clients[token]
			mu.Unlock()
			if c == nil || c.auth != auth || c.home != home || c.session != req.Session || c.surface != surface {
				http.Error(w, errorJSON("view expired"), http.StatusConflict)
				return
			}
			// An owner can release a lease even after the session moved or closed.
			if req.Close {
				drop(token, c)
				w.WriteHeader(http.StatusNoContent)
				return
			}
		}
		published := false
		defer func() {
			if c != nil && (!published || r.Context().Err() != nil) {
				drop(token, c)
			}
		}()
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
		if opening {
			mu.Lock()
			if len(clients) >= 32 {
				mu.Unlock()
				w.Header().Set("Retry-After", "5")
				http.Error(w, errorJSON("view capacity reached"), http.StatusServiceUnavailable)
				return
			}
			token = rand.Text()
			c = &viewClient{host: extensionviews.New(home, req.Session, cwd, surface), surface: surface, auth: auth, session: req.Session, home: home, cwd: cwd}
			clients[token] = c
			c.expires = time.AfterFunc(90*time.Second, func() { drop(token, c) })
			mu.Unlock()
		} else if c.cwd != cwd {
			http.Error(w, errorJSON("view expired"), http.StatusConflict)
			return
		}
		c.mu.Lock()
		defer c.mu.Unlock()
		// Expiry or a concurrent close may have removed the host while we waited.
		mu.Lock()
		current := clients[token] == c
		mu.Unlock()
		if !current {
			http.Error(w, errorJSON("view expired"), http.StatusConflict)
			return
		}
		c.expires.Reset(90 * time.Second)
		if r.Context().Err() != nil {
			return
		}
		sources := []string{}
		if req.Browser && surface == "web" {
			sources = append(sources, "browser")
		}
		c.host.CaptureSources(sources)
		frames, err := c.host.Step(ctx, req.Width, req.Height, req.Input)
		if err != nil {
			http.Error(w, errorJSON("refresh views"), http.StatusConflict)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if r.Context().Err() != nil {
			return
		}
		err = json.NewEncoder(w).Encode(map[string]any{"token": token, "frames": frames, "accepted": req.Input != nil && req.Input.Handled})
		published = err == nil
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
