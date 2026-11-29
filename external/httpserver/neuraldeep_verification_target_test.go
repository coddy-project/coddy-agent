//go:build http

package httpserver

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/llm"
)

func TestNeuralDeepUnsafeTargetPreservesPendingAttempt(t *testing.T) {
	for _, target := range []string{"http://hub.neuraldeep.ru/app/device", "https://hub.neuraldeep.tech/app/device", "https://hub.neuraldeep.ru.evil.invalid/app/device", "https://user@hub.neuraldeep.ru/app/device", "https://hub.neuraldeep.ru/app/device/", "https://hub.neuraldeep.ru:444/app/device"} {
		t.Run(target, func(t *testing.T) {
			home := t.TempDir()
			var polls atomic.Int32
			hub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/api/cli/device/start" {
					polls.Add(1)
					http.Error(w, "unexpected", 500)
					return
				}
				_ = json.NewEncoder(w).Encode(map[string]any{"device_code": "mock", "user_code": "mock", "verification_uri": target})
			}))
			defer hub.Close()
			srv := newNeuralDeepTestServer(t, home)
			t.Cleanup(srv.Drain)
			srv.neuralDeepHubFor = func(string) string { return hub.URL }
			path := config.NeuralDeepAuthPath(home, "neuraldeep")
			if err := llm.SaveNeuralDeepAuth(path, "sk-existing", "https://hub.neuraldeep.ru", "coddy", "test"); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			old := &codexAuthLoginAttempt{ProviderName: "neuraldeep", Status: "pending", CreatedAt: time.Now(), cancel: cancel}
			srv.neuralDeepAuthLogins["old"] = old
			req := httptest.NewRequest(http.MethodPost, "/coddy/providers/neuraldeep/neuraldeep-auth/device", strings.NewReader(`{"proxy":"none"}`))
			req.Header.Set("Content-Type", "application/json")
			w := httptest.NewRecorder()
			srv.Handler().ServeHTTP(w, req)
			if w.Code != http.StatusBadGateway {
				t.Fatalf("unsafe target returned %d, want 502", w.Code)
			}
			if ctx.Err() != nil {
				t.Fatal("old attempt cancelled")
			}
			srv.codexAuthMu.Lock()
			n := len(srv.neuralDeepAuthLogins)
			srv.codexAuthMu.Unlock()
			if n != 1 {
				t.Fatalf("attempts = %d", n)
			}
			srv.bgWG.Wait()
			if polls.Load() != 0 {
				t.Fatal("unsafe attempt started polling")
			}
			key, err := llm.LoadNeuralDeepKey(path)
			if err != nil || key != "sk-existing" {
				t.Fatalf("key changed: %v", err)
			}
		})
	}
}

func TestNeuralDeepVerificationTargetPolicy(t *testing.T) {
	for _, tc := range []struct {
		base, plain, complete string
		valid                 bool
	}{
		{"", "https://hub.neuraldeep.ru/app/device", "https://hub.neuraldeep.ru/app/device?code=A%2BB", true},
		{"https://api.neuraldeep.tech/v1", "https://hub.neuraldeep.tech/app/device?code=123", "", true},
		{"https://api.neuraldeep.tech/v1", "https://hub.neuraldeep.ru/app/device", "", false},
		{"", "https://hub.neuraldeep.ru/app/device", "https://evil.invalid/app/device", false},
		{"", "https://evil.invalid/app/device", "https://hub.neuraldeep.ru/app/device", false},
		{"", "https://hub.neuraldeep.ru/app%2fdevice", "", false},
	} {
		login := &llm.NeuralDeepDeviceLogin{VerificationURI: tc.plain, VerificationURIComplete: tc.complete}
		if got := validNeuralDeepVerificationTargets(login, tc.base); got != tc.valid {
			t.Errorf("base %q plain %q complete %q: got %v", tc.base, tc.plain, tc.complete, got)
		}
	}
}
