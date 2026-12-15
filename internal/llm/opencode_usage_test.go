package llm

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/EvilFreelancer/coddy-agent/internal/config"
)

const openCodeUsageFixture = `{"usage":{
 "rolling":{"status":"ok","percent":0,"resetsAt":"2030-01-01T10:00:00.123Z"},
 "weekly":{"status":"ok","percent":12,"resetsAt":"2030-01-07T00:00:00Z"},
 "monthly":{"status":"rate-limited","percent":100,"resetsAt":"2030-02-01T00:00:00Z"}}}`

func TestOpenCodeUsageCredentials(t *testing.T) {
	p := config.ProviderConfig{Name: "work", Type: "opencode", Proxy: "none"}
	env := config.ProviderAPIKeyEnvVarName(p.Name)
	t.Setenv(env, "")
	path := filepath.Join(t.TempDir(), "auth.json")
	if err := SaveOpenCodeAuth(path, "saved-key"); err != nil {
		t.Fatal(err)
	}
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/go/v1/usage" || r.Method != "GET" || r.Header.Get("x-org-id") != "" || r.Header.Get("User-Agent") != opencodeUserAgent() || r.Header.Get("x-opencode-session") == "" {
			t.Error("unexpected usage request")
		}
		if r.Header.Get("Authorization") != "Bearer saved-key" {
			http.Error(w, "bad key", http.StatusUnauthorized)
			return
		}
		_, _ = io.WriteString(w, openCodeUsageFixture)
	}))
	defer api.Close()
	t.Setenv(EnvOpenCodeBaseURL, api.URL+"/go/v1/")
	u, fp, err := OpenCodeUsageForProvider(t.Context(), p, path)
	if err != nil || u.Weekly.Percent == nil || *u.Weekly.Percent != 12 || fp != OpenCodeUsageFingerprint(p, path) {
		t.Fatalf("saved key: %+v, %v", u, err)
	}
	t.Setenv(env, "other-key")
	if _, _, err := OpenCodeUsageForProvider(t.Context(), p, path); err == nil || OpenCodeUsageFingerprint(p, path) == fp {
		t.Error("environment key did not supersede login")
	}
	p.APIKey = "saved-key"
	if _, _, err := OpenCodeUsageForProvider(t.Context(), p, path); err != nil {
		t.Error(err)
	}
}

func TestOpenCodeUsageFailures(t *testing.T) {
	for _, tc := range []struct {
		name       string
		status     int
		body, kind string
	}{
		{"rejected", 401, "private", ProviderUsageUnauthorized},
		{"forbidden", 403, "private", ProviderUsageUnauthorized},
		{"backoff", 429, "private", ProviderUsageUnavailable},
		{"redirect", 302, "private", ProviderUsageUnavailable},
		{"oversized", 200, openCodeUsageFixture + strings.Repeat(" ", 256<<10), ProviderUsageInvalid},
		{"empty", 200, `{"usage":{}}`, ProviderUsageInvalid},
		{"no percent", 200, strings.Replace(openCodeUsageFixture, `"percent":0,`, "", 1), ProviderUsageInvalid},
		{"too large", 200, strings.Replace(openCodeUsageFixture, `"percent":0`, `"percent":101`, 1), ProviderUsageInvalid},
		{"negative", 200, strings.Replace(openCodeUsageFixture, `"percent":0`, `"percent":-5`, 1), ProviderUsageInvalid},
		{"unknown state", 200, strings.Replace(openCodeUsageFixture, `"ok"`, `"private"`, 1), ProviderUsageInvalid},
		{"bad clock", 200, strings.Replace(openCodeUsageFixture, "2030-01-07T00:00:00Z", "private", 1), ProviderUsageInvalid},
	} {
		t.Run(tc.name, func(t *testing.T) {
			api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/usage" {
					t.Error("followed redirect")
					return
				}
				w.Header().Set("Location", "/other")
				w.Header().Set("Retry-After", "45")
				w.WriteHeader(tc.status)
				_, _ = io.WriteString(w, tc.body)
			}))
			defer api.Close()
			t.Setenv(EnvOpenCodeBaseURL, api.URL)
			p := config.ProviderConfig{Type: "opencode", Proxy: "none", APIKey: "private"}
			_, _, err := OpenCodeUsageForProvider(t.Context(), p, "")
			var failure *ProviderUsageError
			if !errors.As(err, &failure) || failure.Kind != tc.kind || strings.Contains(err.Error(), "private") {
				t.Fatalf("error: %v", err)
			}
			if tc.status == 429 && failure.RetryAfter != 45*time.Second {
				t.Error("lost retry delay")
			}
		})
	}
}

func TestOpenCodeUsageRefreshBackoff(t *testing.T) {
	p := config.ProviderConfig{Name: "work", Type: "opencode", Proxy: "none"}
	t.Setenv(config.ProviderAPIKeyEnvVarName(p.Name), "")
	path := filepath.Join(t.TempDir(), "auth.json")
	if err := SaveOpenCodeAuthFile(path, []byte(`{"access_token":"expired","refresh_token":"refresh","expires_at":1,"org_id":"org-one"}`)); err != nil {
		t.Fatal(err)
	}
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/auth/device/token" {
			t.Error("unexpected usage request")
		}
		w.Header().Set("Retry-After", "90")
		http.Error(w, "private", http.StatusTooManyRequests)
	}))
	defer api.Close()
	t.Setenv(EnvOpenCodeConsoleURL, api.URL)
	t.Setenv(EnvOpenCodeBaseURL, api.URL)
	_, _, err := OpenCodeUsageForProvider(t.Context(), p, path)
	var failure *ProviderUsageError
	if !errors.As(err, &failure) || failure.Status != http.StatusTooManyRequests || failure.Kind != ProviderUsageUnavailable || failure.RetryAfter != 90*time.Second || strings.Contains(err.Error(), "private") {
		t.Fatalf("refresh backoff: %v", err)
	}
}
