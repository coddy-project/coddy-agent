package remote

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/session"
)

func TestLocalCWDScopesContinueAndMentions(t *testing.T) {
	cwd := t.TempDir()
	seen := map[string]string{}
	var mu sync.Mutex
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		seen[r.URL.Path] = r.URL.Query().Get("cwd")
		mu.Unlock()
		switch r.URL.Path {
		case "/coddy/sessions":
			_, _ = w.Write([]byte(`{"sessions":[]}`))
		case "/coddy/mentions":
			_, _ = w.Write([]byte(`{"items":[]}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	h, err := NewHandler(Options{BaseURL: srv.URL, LocalCWD: cwd})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.LatestSessionID(context.Background(), false); err == nil {
		t.Fatal("expected no previous session")
	}
	if _, err := h.SearchMentions(context.Background(), session.MentionSearch{Query: "a"}); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	for _, path := range []string{"/coddy/sessions", "/coddy/mentions"} {
		if seen[path] != cwd {
			t.Errorf("%s cwd = %q, want %q", path, seen[path], cwd)
		}
	}
}
