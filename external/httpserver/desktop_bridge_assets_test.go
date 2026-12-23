//go:build http && ui && desktop

package httpserver

import (
	"bytes"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/external/ui"
)

func TestDesktopBridgeUsesMatchingChatBundle(t *testing.T) {
	upstream := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusAccepted)
	})
	h := DesktopBridgeHandler(upstream, nil)
	chunks, err := fs.Glob(ui.Assets, "chunks/*.js")
	if err != nil || len(chunks) == 0 {
		t.Fatalf("embedded chunks: %v", err)
	}
	for _, name := range []string{"app.js", "styles.css", "events-worker.js", chunks[0]} {
		want, err := ui.Assets.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "http://127.0.0.1:3000/"+name+"?v=2", nil))
		if w.Code != http.StatusOK || !bytes.Equal(w.Body.Bytes(), want) {
			t.Errorf("%s did not come from the desktop binary (status %d)", name, w.Code)
		}
	}
	for _, path := range []string{"/", "/v1/models", "/coddy/sessions", "/coddy/workspace/files/app.js"} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "http://127.0.0.1:3000"+path, nil))
		if w.Code != http.StatusAccepted {
			t.Errorf("%s did not reach the service (status %d)", path, w.Code)
		}
	}
}
