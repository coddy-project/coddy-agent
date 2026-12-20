//go:build http && desktop && ui

package httpserver

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/cucumber/godog"
	"golang.org/x/net/websocket"
)

func dialDesktopTurn(t *testing.T, origin string) (*websocket.Conn, error) {
	t.Helper()
	ws, err := websocket.Dial("ws"+strings.TrimPrefix(origin, "http")+"/desktop/stream", "", origin)
	if err == nil {
		t.Cleanup(func() { _ = ws.Close() })
		err = ws.SetDeadline(time.Now().Add(10 * time.Second))
	}
	return ws, err
}

func TestDesktopConcurrentTurnsFeature(t *testing.T) {
	var srv *httptest.Server
	var replies []*websocket.Conn
	suite := godog.TestSuite{Name: "desktop-concurrent-turns", ScenarioInitializer: func(sc *godog.ScenarioContext) {
		sc.Step(`^a desktop that keeps each answer open$`, func() {
			srv = httptest.NewServer(DesktopBridgeHandler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method == "GET" && r.URL.Path == "/" {
					_, _ = io.WriteString(w, "chat")
					return
				}
				body, err := io.ReadAll(r.Body)
				if err != nil || r.Method != "POST" || r.URL.Path != "/v1/responses" || string(body) != "turn" {
					http.Error(w, "bad turn", 400)
					return
				}
				w.Header().Set("X-Coddy-Session-ID", r.Header.Get("X-Coddy-Session-ID"))
				w.Header().Set("Content-Type", "text/event-stream")
				_, _ = io.WriteString(w, "data: first\n\n")
				w.(http.Flusher).Flush()
				<-r.Context().Done()
			}), nil))
			t.Cleanup(srv.Close)
		})
		sc.Step(`^eight tabs start independent streaming turns outside the HTTP pool$`, func() error {
			for i := 0; i < 8; i++ {
				ws, err := dialDesktopTurn(t, srv.URL)
				if err != nil {
					return err
				}
				sid := fmt.Sprintf("sess_chat%d", i)
				if err = websocket.JSON.Send(ws, map[string]any{"kind": "turn", "session": sid, "size": 4}); err != nil {
					return err
				}
				if _, err = ws.Write([]byte("turn")); err != nil {
					return err
				}
				var meta struct {
					Status  int
					Session string
				}
				if err = websocket.JSON.Receive(ws, &meta); err != nil {
					return err
				}
				if meta.Status != 200 || meta.Session != sid {
					return fmt.Errorf("tab %d got %+v", i, meta)
				}
				var first []byte
				if err = websocket.Message.Receive(ws, &first); err != nil {
					return err
				}
				if string(first) != "data: first\n\n" {
					return fmt.Errorf("unexpected chunk %q", first)
				}
				replies = append(replies, ws)
			}
			return nil
		})
		sc.Step(`^another tab can load the chat page before any answer finishes$`, func() error {
			client := &http.Client{Timeout: 3 * time.Second}
			res, err := client.Get(srv.URL)
			if err != nil {
				return err
			}
			b, err := io.ReadAll(res.Body)
			if closeErr := res.Body.Close(); err == nil {
				err = closeErr
			}
			if err != nil {
				return err
			}
			if string(b) != "chat" || len(replies) != 8 {
				return fmt.Errorf("page %q with %d streams", b, len(replies))
			}
			return nil
		})
	}, Options: &godog.Options{Format: "pretty", Paths: []string{"../../features/desktop_concurrent_turns.feature"}, TestingT: t, Strict: true}}
	if suite.Run() != 0 {
		t.Fatal("desktop concurrency feature failed")
	}
}

func TestDesktopStreamRetainsLoginGate(t *testing.T) {
	s := newLoginServer(t, configuredLogin(t))
	srv := httptest.NewServer(DesktopOriginGuard(s.Handler()))
	defer srv.Close()
	ws, err := dialDesktopTurn(t, srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	if err = websocket.JSON.Send(ws, map[string]any{"kind": "turn", "size": 2}); err != nil {
		t.Fatal(err)
	}
	if _, err = ws.Write([]byte("{}")); err != nil {
		t.Fatal(err)
	}
	var meta struct{ Status int }
	if err = websocket.JSON.Receive(ws, &meta); err != nil || meta.Status != 401 {
		t.Fatalf("login gate: %+v %v", meta, err)
	}
}

func TestDesktopStreamRelayDisconnect(t *testing.T) {
	stopped := make(chan struct{})
	srv := httptest.NewServer(DesktopOriginGuard(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer close(stopped)
		if r.Method != "GET" || r.RequestURI != "/coddy/sessions/sess_chat/composer-stream?since_rev=14" || r.Header.Get("Last-Event-ID") != "7" || r.Header.Get("X-Coddy-Session-ID") != "sess_chat" || r.Header.Get("Upgrade") != "" {
			t.Errorf("wrong relay request: %s %s %v", r.Method, r.RequestURI, r.Header)
		}
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	})))
	defer srv.Close()
	ws, err := dialDesktopTurn(t, srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	if err = websocket.JSON.Send(ws, map[string]string{"kind": "relay", "session": "sess_chat", "since": "14", "last": "7"}); err != nil {
		t.Fatal(err)
	}
	var meta struct{ Status int }
	if err = websocket.JSON.Receive(ws, &meta); err != nil || meta.Status != 200 {
		t.Fatalf("relay: %+v %v", meta, err)
	}
	_ = ws.Close()
	select {
	case <-stopped:
	case <-time.After(3 * time.Second):
		t.Fatal("disconnected relay still subscribed")
	}
}

func TestDesktopStreamOnlyFromWindow(t *testing.T) {
	for _, origin := range []string{"", "null", "http://example.org", "http://127.0.0.1:9999"} {
		r := httptest.NewRequest("GET", "http://127.0.0.1:1234/desktop/stream", nil)
		r.Header.Set("Origin", origin)
		w := httptest.NewRecorder()
		DesktopOriginGuard(http.NotFoundHandler()).ServeHTTP(w, r)
		if w.Code != http.StatusForbidden {
			t.Errorf("origin %q: %d", origin, w.Code)
		}
	}
	for _, start := range []desktopStreamStart{{Kind: "relay", Session: "../config"}, {Kind: "relay", Session: "abc", Last: "bad\r\nX-Test: yes"}, {Kind: "turn", Size: -1}, {Kind: "other"}} {
		req := httptest.NewRequest("GET", "/desktop/stream", nil)
		if start.request(req, t.Context()) != nil {
			t.Errorf("accepted %+v", start)
		}
	}
}
