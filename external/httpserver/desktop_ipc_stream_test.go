//go:build http && ui && desktop

package httpserver

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/EvilFreelancer/coddy-agent/internal/localipc"
	"golang.org/x/net/websocket"
)

func TestDesktopStreamThroughAttachedIPC(t *testing.T) {
	home := t.TempDir()
	owner, err := localipc.Claim(home)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := owner.Close(); err != nil {
			t.Errorf("close IPC owner: %v", err)
		}
	}()
	stopped := make(chan string, 2)
	failures := make(chan error, 2)
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		kind := "relay"
		if r.Method == http.MethodPost {
			kind = "turn"
			body, err := io.ReadAll(r.Body)
			if err != nil || r.URL.Path != "/v1/responses" || string(body) != `{"input":"hello"}` || r.Header.Get("X-Coddy-Session-ID") != "sess_turn" {
				failures <- fmt.Errorf("turn request %s %s body %q: %v", r.Method, r.RequestURI, body, err)
			}
		} else if r.Method != http.MethodGet || r.RequestURI != "/coddy/sessions/sess_relay/composer-stream?since_rev=14" || r.Header.Get("Last-Event-ID") != "7" || r.Header.Get("X-Coddy-Session-ID") != "sess_relay" {
			failures <- fmt.Errorf("relay request %s %s headers %v", r.Method, r.RequestURI, r.Header)
		}
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("X-Coddy-Session-ID", r.Header.Get("X-Coddy-Session-ID"))
		_, _ = io.WriteString(w, "data: "+kind+"\n\n")
		w.(http.Flusher).Flush()
		<-r.Context().Done()
		stopped <- kind
	})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- owner.Serve(ctx, handler) }()
	defer func() {
		cancel()
		if err := <-done; err != nil {
			t.Error(err)
		}
	}()
	client, err := localipc.Connect(context.Background(), home)
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(DesktopBridgeHandler(client.ProxyHandler(), nil))
	defer server.Close()
	for _, kind := range []string{"turn", "relay"} {
		t.Run(kind, func(t *testing.T) {
			ws, err := dialDesktopTurn(t, server.URL)
			if err != nil {
				t.Fatal(err)
			}
			start := map[string]any{"kind": kind, "session": "sess_" + kind}
			body := `{"input":"hello"}`
			if kind == "turn" {
				start["size"] = len(body)
			} else {
				start["since"] = "14"
				start["last"] = "7"
			}
			if err = websocket.JSON.Send(ws, start); err != nil {
				t.Fatal(err)
			}
			if kind == "turn" {
				if _, err = ws.Write([]byte(body)); err != nil {
					t.Fatal(err)
				}
			}
			var meta struct {
				Status  int    `json:"status"`
				Session string `json:"session"`
				Type    string `json:"type"`
			}
			if err = websocket.JSON.Receive(ws, &meta); err != nil || meta.Status != 200 || meta.Session != "sess_"+kind || meta.Type != "text/event-stream" {
				t.Fatalf("metadata %+v, %v", meta, err)
			}
			var chunk []byte
			if err = websocket.Message.Receive(ws, &chunk); err != nil || string(chunk) != "data: "+kind+"\n\n" {
				t.Fatalf("chunk %q, %v", chunk, err)
			}
			if err = ws.Close(); err != nil {
				t.Fatal(err)
			}
			select {
			case got := <-stopped:
				if got != kind {
					t.Fatalf("cancelled %q, want %q", got, kind)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("IPC request remained active after disconnect")
			}
			select {
			case err := <-failures:
				t.Fatal(err)
			default:
			}
		})
	}
}
