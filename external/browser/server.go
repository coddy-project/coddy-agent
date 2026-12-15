//go:build browser

package browser

import (
	"crypto/subtle"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"golang.org/x/net/http/httpguts"
	"golang.org/x/net/websocket"

	"github.com/EvilFreelancer/coddy-agent/internal/version"
)

// Paths of the listener. Everything else answers 404.
const (
	pathConnect     = "/browser/v1/connect"
	pathFilesPrefix = "/browser/v1/files/"
)

// Socket timing: the extension pings every 20 s, so a minute of silence is a
// browser that is gone; initialize has to arrive right after the upgrade.
const (
	helloDeadline = 5 * time.Second
	readDeadline  = 60 * time.Second
	writeDeadline = 10 * time.Second
)

// Server is the extension's endpoint on the HTTP server. Its key is
// independent of the HTTP API's credentials and reaches only this protocol,
// its transfers and the side panel's sign-in ticket.
type Server struct {
	Hub *Hub
	// Key is the extension key of the live configuration, "" while the
	// endpoint is off.
	Key func() string
	Log *slog.Logger

	mu      sync.Mutex
	sockets map[*websocket.Conn]struct{}
}

func NewServer(hub *Hub, key func() string, log *slog.Logger) *Server {
	if log == nil {
		log = slog.Default()
	}
	return &Server{Hub: hub, Key: key, Log: log, sockets: make(map[*websocket.Conn]struct{})}
}

// extensionOrigin accepts the origin of an extension page or worker - a
// Chromium extension's (Chrome, Yandex Browser) or a Firefox one's - and
// nothing else, so a web page the user visits cannot open the socket, even to
// a server on localhost.
func extensionOrigin(origin string) bool {
	u, err := url.Parse(origin)
	return err == nil && (u.Scheme == "chrome-extension" || u.Scheme == "moz-extension") && u.Host != "" && u.Path == "" &&
		u.User == nil && u.RawQuery == "" && u.Fragment == ""
}

func (s *Server) key() string {
	if s.Key == nil {
		return ""
	}
	return s.Key()
}

func (s *Server) accepts(key string) bool {
	want := s.key()
	return want != "" && subtle.ConstantTimeCompare([]byte(key), []byte(want)) == 1
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	// Off is not there: browser.enable turned off answers as a server without
	// the module would.
	if s.key() == "" {
		http.NotFound(w, r)
		return
	}
	origin := r.Header.Get("Origin")
	if origin != "" && !extensionOrigin(origin) {
		http.Error(w, "extension origin required", http.StatusForbidden)
		return
	}
	if origin != "" {
		w.Header().Set("Access-Control-Allow-Origin", origin)
		w.Header().Set("Vary", "Origin")
	}
	w.Header().Set("Cache-Control", "no-store")
	if r.Method == http.MethodOptions {
		w.Header().Set("Access-Control-Allow-Headers", "Authorization, Content-Type")
		w.Header().Set("Access-Control-Allow-Methods", "GET, POST, OPTIONS")
		w.WriteHeader(http.StatusNoContent)
		return
	}
	switch {
	case r.URL.Path == pathConnect:
		if !extensionOrigin(origin) {
			http.Error(w, "extension origin required", http.StatusForbidden)
			return
		}
		// The GET pattern also matches HEAD, which is not a handshake.
		if r.Method != http.MethodGet {
			w.Header().Set("Allow", http.MethodGet)
			http.Error(w, "GET required", http.StatusMethodNotAllowed)
			return
		}
		// x/net/websocket asserts http.Hijacker before checking the handshake.
		// Plain HTTP requests can have a gzip writer that hides Hijack.
		connection := r.Header.Values("Connection")
		if _, ok := w.(http.Hijacker); !ok || !strings.EqualFold(r.Header.Get("Upgrade"), "websocket") ||
			!httpguts.HeaderValuesContainsToken(connection, "upgrade") {
			http.Error(w, "WebSocket upgrade required", http.StatusBadRequest)
			return
		}
		// x/net/websocket reads only the first Connection field.
		if len(connection) > 1 {
			r = r.Clone(r.Context())
			r.Header.Set("Connection", strings.Join(connection, ", "))
		}
		// The extension key arrives in initialize, because a browser cannot
		// set headers on a WebSocket.
		websocket.Server{Handshake: func(*websocket.Config, *http.Request) error { return nil }, Handler: s.socket}.ServeHTTP(w, r)
	case strings.HasPrefix(r.URL.Path, pathFilesPrefix):
		if !s.accepts(strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")) {
			http.Error(w, "invalid extension key", http.StatusUnauthorized)
			return
		}
		serveFile(w, r, strings.TrimPrefix(r.URL.Path, pathFilesPrefix))
	default:
		http.NotFound(w, r)
	}
}

type initializeParams struct {
	ProtocolVersion int         `json:"protocolVersion"`
	Key             string      `json:"key"`
	Browser         BrowserInfo `json:"browser"`
	Actions         []string    `json:"actions"`
	// Grant is the extension's current selection, so a command sent before
	// its first browser/tabs already carries the right one.
	Grant string `json:"grant"`
}

type initializeResult struct {
	ProtocolVersion int          `json:"protocolVersion"`
	Server          serverInfo   `json:"server"`
	Limits          serverLimits `json:"limits"`
}

type serverInfo struct {
	Name    string `json:"name"`
	Version string `json:"version"`
}

type serverLimits struct {
	MaxFileBytes int `json:"maxFileBytes"`
}

type tabsParams struct {
	Tabs  []Tab  `json:"tabs"`
	Grant string `json:"grant"`
}

// track remembers a socket, so CloseSockets reaches it. Nothing is capped
// here: a socket that never proves the key is closed by the handshake's
// deadline, and the hub caps the browsers that did, so sockets that never
// authenticate cannot keep the extension out.
func (s *Server) track(ws *websocket.Conn) {
	s.mu.Lock()
	s.sockets[ws] = struct{}{}
	s.mu.Unlock()
}

func (s *Server) untrack(ws *websocket.Conn) {
	s.mu.Lock()
	delete(s.sockets, ws)
	s.mu.Unlock()
	_ = ws.Close()
}

func send(ws *websocket.Conn, frame []byte) error {
	_ = ws.SetWriteDeadline(time.Now().Add(writeDeadline))
	return websocket.Message.Send(ws, string(frame))
}

// handshake reads initialize and answers it. Nothing else is accepted before
// it, and an extension that fails it is told why and closed.
func (s *Server) handshake(ws *websocket.Conn) (*Connection, bool) {
	_ = ws.SetReadDeadline(time.Now().Add(helloDeadline))
	ws.MaxPayloadBytes = 16 << 10
	var raw []byte
	if err := websocket.Message.Receive(ws, &raw); err != nil {
		return nil, false
	}
	var msg message
	if err := json.Unmarshal(raw, &msg); err != nil || !msg.isRequest() || msg.Method != methodInitialize {
		_ = send(ws, failure(msg.ID, codeInvalidRequest, "initialize must be the first message", nil))
		return nil, false
	}
	var p initializeParams
	if err := json.Unmarshal(msg.Params, &p); err != nil {
		_ = send(ws, failure(msg.ID, codeInvalidParams, "invalid initialize parameters", nil))
		return nil, false
	}
	if !s.accepts(p.Key) {
		_ = send(ws, failure(msg.ID, codeUnauthorized, "invalid extension key", nil))
		return nil, false
	}
	if p.ProtocolVersion != ProtocolVersion {
		_ = send(ws, failure(msg.ID, codeProtocolVersion, "unsupported protocol version", map[string]any{"supported": []int{ProtocolVersion}}))
		return nil, false
	}
	c, err := s.Hub.Connect(p.Browser, p.Actions)
	if err != nil {
		_ = send(ws, failure(msg.ID, codeInvalidParams, err.Error(), nil))
		return nil, false
	}
	c.keyDigest = KeyDigest(p.Key)
	_ = s.Hub.UpdateTabs(c, nil, p.Grant)
	frame, err := result(msg.ID, initializeResult{
		ProtocolVersion: ProtocolVersion,
		Server:          serverInfo{Name: "coddy", Version: version.Version},
		Limits:          serverLimits{MaxFileBytes: MaxFileBytes},
	})
	if err != nil || send(ws, frame) != nil {
		s.Hub.Disconnect(c)
		return nil, false
	}
	return c, true
}

func (s *Server) socket(ws *websocket.Conn) {
	s.track(ws)
	defer s.untrack(ws)
	c, ok := s.handshake(ws)
	if !ok {
		return
	}
	defer s.Hub.Disconnect(c)
	s.Log.Info("browser connected", "browser", c.info.ID, "name", c.info.Name, "version", c.info.Version)
	defer s.Log.Info("browser disconnected", "browser", c.info.ID)
	// Commands carry no page data, but answers do: a snapshot of a long page,
	// a screenshot. Files go through the transfer route instead. Screenshots
	// are not bounded: the person asked for the picture, and the websocket
	// library's own default would cut a large one off mid-frame.
	ws.MaxPayloadBytes = 1 << 30

	stopped := make(chan struct{})
	defer close(stopped)
	go func() {
		for {
			select {
			case frame := <-c.out:
				if send(ws, frame) != nil {
					_ = ws.Close()
					return
				}
			case <-c.done:
				// Replaced by a newer connection of the same browser, or the
				// listener is going away.
				_ = ws.Close()
				return
			case <-stopped:
				return
			}
		}
	}()
	for {
		_ = ws.SetReadDeadline(time.Now().Add(readDeadline))
		var raw []byte
		if websocket.Message.Receive(ws, &raw) != nil {
			return
		}
		var msg message
		if json.Unmarshal(raw, &msg) != nil {
			return
		}
		switch {
		case msg.isResponse():
			id, err := msg.stringID()
			if err == nil {
				s.Hub.Answer(c, id, msg.Result, msg.Error)
			}
		case msg.isNotification():
			if !s.notice(c, msg) {
				return
			}
		case msg.isRequest():
			go s.answer(c, msg)
		default:
			return
		}
	}
}

// answer runs one request of the extension and writes its answer. A method
// this server does not know is a newer extension's, which hears so and goes on.
func (s *Server) answer(c *Connection, msg message) {
	var frame []byte
	switch msg.Method {
	case methodPanelOpen:
		frame = s.panelOpen(c, msg)
	default:
		frame = failure(msg.ID, codeMethodNotFound, "method not found: "+msg.Method, nil)
	}
	select {
	case c.out <- frame:
	case <-c.done:
	}
}

// panelOpen answers the side panel opening with a one-time ticket that
// signs its frame in to the web UI of this server, which the extension
// reaches at the address it connected to. The key the extension proved
// stands for the ticket, so the person never types a password of the web UI
// into the panel.
func (s *Server) panelOpen(c *Connection, msg message) []byte {
	ticket := IssuePanelTicket(PanelGrant{BrowserID: c.info.ID, KeyDigest: c.keyDigest}, time.Now())
	out, err := result(msg.ID, map[string]string{"ticket": ticket})
	if err != nil {
		return failure(msg.ID, codeFailed, err.Error(), nil)
	}
	return out
}

// notice handles a notification from the extension. A malformed tab list ends
// the connection: the extension and Coddy no longer agree on what is shared.
func (s *Server) notice(c *Connection, msg message) bool {
	switch msg.Method {
	case methodTabs:
		var p tabsParams
		if json.Unmarshal(msg.Params, &p) != nil {
			return false
		}
		if err := s.Hub.UpdateTabs(c, p.Tabs, p.Grant); err != nil {
			s.Log.Warn("browser sent an invalid tab list", "browser", c.info.ID, "err", err)
			return false
		}
	case methodStop:
		s.Hub.Stop(c)
		s.Log.Info("browser stopped by the user", "browser", c.info.ID)
	case methodPing:
	default:
		// A notification this server does not know is a newer extension's
		// and is ignored, so either side can be upgraded first.
	}
	return true
}

// CloseSockets ends every extension socket. The HTTP server's shutdown does
// not reach a connection the socket took over, so the server calls this when
// it goes away, and when the key changes under the extensions holding the old
// one.
func (s *Server) CloseSockets() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for ws := range s.sockets {
		_ = ws.Close()
	}
}
