//go:build http && desktop && ui

package httpserver

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"golang.org/x/net/websocket"
)

// A reader that leaves TCP connected without draining the stream must not
// leave the handler blocked on a full socket buffer indefinitely.
func TestDesktopStreamStalledReader(t *testing.T) {
	stopped := make(chan error, 1)
	srv := httptest.NewServer(DesktopOriginGuard(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.(*desktopStreamWriter).writeTimeout = 150 * time.Millisecond
		chunk := make([]byte, 64<<10)
		for {
			if _, err := w.Write(chunk); err != nil {
				stopped <- r.Context().Err()
				return
			}
		}
	})))
	defer srv.Close()
	ws, err := dialDesktopTurn(t, srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	if err = websocket.JSON.Send(ws, map[string]string{"kind": "relay", "session": "sess_chat"}); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-stopped:
		if err == nil {
			t.Fatal("write failed but request is still live")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("stalled reader retained the handler")
	}
}
