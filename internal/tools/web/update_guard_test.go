package web

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/tooling"
)

func TestHTTPRequestCannotInstallOrRestartCoddy(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/redirect" {
			http.Redirect(w, r, "/coddy/update/restart", http.StatusTemporaryRedirect)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()
	for _, tc := range []struct {
		method, path string
		blocked      bool
	}{
		{"POST", "/coddy/update", true},
		{"POST", "/swarm/nodes/one/coddy/update/restart?x=y", true},
		{"POST", "/coddy/%75pdate", true},
		{"POST", "/redirect", true},
		{"GET", "/coddy/update", false},
		{"POST", "/coddy/skills/update", false},
	} {
		t.Run(tc.method+tc.path, func(t *testing.T) {
			args := fmt.Sprintf(`{"url":%q,"method":%q,"follow_redirects":true}`, srv.URL+tc.path, tc.method)
			_, err := executeHTTPRequest(t.Context(), args, &tooling.Env{})
			if tc.blocked {
				if err == nil || !strings.Contains(err.Error(), "Coddy update") {
					t.Fatalf("expected Coddy update refusal, got %v", err)
				}
			} else if err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestUpdateGuardRootsRelativePath(t *testing.T) {
	req := httptest.NewRequest(http.MethodPost, "/", nil)
	req.URL.Path = "node/../coddy/update"
	if guardUpdateRequest(req) == nil {
		t.Fatal("relative update path was not blocked")
	}
}
