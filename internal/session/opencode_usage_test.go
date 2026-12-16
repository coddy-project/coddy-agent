package session

import (
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/EvilFreelancer/coddy-agent/internal/acp"
	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/llm"
	"github.com/EvilFreelancer/coddy-agent/internal/platform"
)

func TestOpenCodeUsageGateways(t *testing.T) {
	off := false
	for _, tc := range []struct {
		base              string
		panel             *bool
		enabled, disabled bool
	}{
		{"", nil, true, false},
		{" https://OPENCODE.AI/inference/go/v1/ ", nil, true, false},
		{"", &off, false, true},
		{"https://opencode.ai/inference/v1/", nil, false, false},
	} {
		p := config.ProviderConfig{Name: "work", Type: "opencode", APIBase: tc.base, UsageLimitsPanel: tc.panel}
		if ProviderUsageEnabled(&p) != tc.enabled {
			t.Errorf("base %q panel %v: wrong availability", tc.base, tc.panel)
		}
		if tc.enabled {
			continue
		}
		m := openCodeTestManager(t, p)
		u, err := m.ProviderUsage(t.Context(), p.Name, true)
		if err != nil || !u.Unsupported || u.Disabled != tc.disabled || len(m.usage.entries) != 0 {
			t.Errorf("base %q: %+v, %v", tc.base, u, err)
		}
	}
}

func openCodeTestManager(t *testing.T, p config.ProviderConfig) *Manager {
	t.Helper()
	home := t.TempDir()
	t.Setenv(config.ProviderAPIKeyEnvVarName(p.Name), "")
	cfg := &config.Config{Paths: config.Paths{Home: home, CWD: home}, Providers: []config.ProviderConfig{p}}
	cfg.Rules.AutoDiscover = new(bool)
	m := NewManager(cfg, nil, nil, slog.New(slog.DiscardHandler), home, nil)
	t.Cleanup(func() { m.ShutdownProviderUsage(3 * time.Second) })
	return m
}

const goUsagePayload = `{"usage":{
 "rolling":{"status":"ok","percent":0,"resetsAt":"2030-01-01T10:00:00Z"},
 "weekly":{"status":"rate-limited","percent":100,"resetsAt":"2030-01-07T00:00:00Z"},
 "monthly":{"status":"ok","percent":46,"resetsAt":"2030-02-01T00:00:00Z"}}}`

func TestOpenCodeUsageRefreshAndAccountChange(t *testing.T) {
	p := config.ProviderConfig{Name: "work", Type: "opencode", Proxy: "none"}
	m := openCodeTestManager(t, p)
	m.activeCfg().Models = []config.ModelEntry{{Model: "work/model"}}
	updates := make(chan acp.ProviderUsageUpdate, 1)
	m.AddUsageObserver(func(id string, u acp.ProviderUsageUpdate) {
		if id == "chat" {
			updates <- u
		}
	})
	var calls atomic.Int32
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/auth/device/token":
			_, _ = io.WriteString(w, `{"access_token":"fresh","refresh_token":"rotated","expires_in":3600,"org_id":"org-one"}`)
		case "/usage":
			// A model read arrives after the new tokens have been saved
			// but before the Statistics request has received its response.
			if calls.Add(1) == 1 {
				m.publishProviderUsageAsync("chat", &State{SelectedModelID: "work/model"})
			}
			if r.Header.Get("Authorization") != "Bearer fresh" || r.Header.Get("x-org-id") != "org-one" {
				t.Error("wrong credential after refresh")
			}
			_, _ = io.WriteString(w, goUsagePayload)
		default:
			http.NotFound(w, r)
		}
	}))
	defer api.Close()
	t.Setenv(llm.EnvOpenCodeBaseURL, api.URL)
	t.Setenv(llm.EnvOpenCodeConsoleURL, api.URL)
	path := usageAuthPath(m.activeCfg(), &p)
	if err := llm.SaveOpenCodeAuthFile(path, []byte(`{"access_token":"expired","refresh_token":"refresh","expires_at":1,"org_id":"org-one","org_name":"One"}`)); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2030, 1, 1, 5, 0, 0, 0, time.UTC)
	m.SetProviderUsageClock(func() time.Time { return now }, nil)
	before := providerUsageFingerprint(p, path, false)
	for range 2 {
		u, err := m.ProviderUsage(t.Context(), "work", false)
		if err != nil || len(u.Windows) != 3 || u.Windows[0].ResetInSec != 18000 || u.Blocked || !u.Windows[1].Exhausted || u.Windows[2].Exhausted {
			t.Fatalf("usage: %+v, %v", u, err)
		}
	}
	if providerUsageFingerprint(p, path, false) != before {
		t.Error("token rotation changed the account cache key during a read")
	}
	select {
	case u := <-updates:
		if u.Provider != p.Name || len(u.Windows) != 3 || u.Windows[2].UsedPercent != 46 {
			t.Errorf("active model received the wrong update: %+v", u)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("active model did not receive the in-flight usage read")
	}
	if calls.Load() != 1 || len(m.CachedProviderUsage()) != 1 {
		t.Fatal("did not reuse refreshed login")
	}
	if err := llm.SaveOpenCodeAuth(path, "other"); err != nil {
		t.Fatal(err)
	}
	if len(m.CachedProviderUsage()) != 0 {
		t.Fatal("previous account still visible")
	}
}

func TestOpenCodeUsageDiscardsSupersededRead(t *testing.T) {
	p := config.ProviderConfig{Name: "work", Type: "opencode", Proxy: "none"}
	m := openCodeTestManager(t, p)
	path := usageAuthPath(m.activeCfg(), &p)
	if err := llm.SaveOpenCodeAuth(path, "first"); err != nil {
		t.Fatal(err)
	}
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := llm.SaveOpenCodeAuth(path, "second"); err != nil {
			t.Error(err)
		}
		_, _ = io.WriteString(w, goUsagePayload)
	}))
	defer api.Close()
	t.Setenv(llm.EnvOpenCodeBaseURL, api.URL)
	if _, err := m.ProviderUsage(t.Context(), "work", false); !errors.Is(err, errUsageSuperseded) {
		t.Fatalf("superseded read: %v", err)
	}
}

// A refresh can move the subscription to another organization. A failed
// read must not carry the old organization's windows across that boundary.
func TestOpenCodeUsageRefreshFailures(t *testing.T) {
	for _, tc := range []struct {
		name, reply, want string
		stale             bool
	}{
		{"same organization", `{"access_token":"next","refresh_token":"rotated","expires_in":3600,"org_id":"org-one"}`, "unavailable", true},
		{"new organization", `{"access_token":"next","refresh_token":"rotated","expires_in":3600,"org_id":"org-two"}`, "unavailable", false},
		{"revoked", `{"error":"invalid_grant"}`, "unauthorized", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := config.ProviderConfig{Name: "work", Type: "opencode", Proxy: "none"}
			m := openCodeTestManager(t, p)
			path := usageAuthPath(m.activeCfg(), &p)
			login := func(expires int64) {
				if err := llm.SaveOpenCodeAuthFile(path, []byte(fmt.Sprintf(`{"access_token":"first","refresh_token":"refresh","expires_at":%d,"org_id":"org-one","org_name":"One","email":"a@example.org","obtained_at":"2026-01-01T00:00:00Z"}`, expires))); err != nil {
					t.Fatal(err)
				}
			}
			login(time.Now().Unix() + 3600)
			api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/auth/device/token":
					_, _ = io.WriteString(w, tc.reply)
				case "/usage":
					if r.Header.Get("Authorization") == "Bearer first" {
						_, _ = io.WriteString(w, goUsagePayload)
						return
					}
					w.WriteHeader(http.StatusServiceUnavailable)
				default:
					http.NotFound(w, r)
				}
			}))
			defer api.Close()
			t.Setenv(llm.EnvOpenCodeBaseURL, api.URL)
			t.Setenv(llm.EnvOpenCodeConsoleURL, api.URL)
			now := time.Now()
			m.SetProviderUsageClock(func() time.Time { return now }, nil)
			if u, err := m.ProviderUsage(t.Context(), p.Name, false); err != nil || len(u.Windows) != 3 {
				t.Fatal("missing initial usage")
			}
			login(1)
			now = now.Add(time.Minute)
			u, err := m.ProviderUsage(t.Context(), p.Name, false)
			if err != nil || u.Error != tc.want || u.Stale != tc.stale || (len(u.Windows) > 0) != tc.stale {
				t.Fatalf("after refresh: %+v, %v", u, err)
			}
			if !u.Stale && u.FetchedAt != now.UTC().Format(time.RFC3339) {
				t.Fatalf("undated replacement cannot supersede the old limits: %q", u.FetchedAt)
			}
		})
	}
}

func TestOpenCodeUsageRecoversAfterRejectedAccessToken(t *testing.T) {
	p := config.ProviderConfig{Name: "work", Type: "opencode", Proxy: "none"}
	m := openCodeTestManager(t, p)
	path := usageAuthPath(m.activeCfg(), &p)
	var calls atomic.Int32
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.URL.Path != "/usage" {
			t.Error("another process already rotated the rejected token")
		}
		if r.Header.Get("Authorization") != "Bearer rotated" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		_, _ = io.WriteString(w, goUsagePayload)
	}))
	defer api.Close()
	t.Setenv(llm.EnvOpenCodeBaseURL, api.URL)
	t.Setenv(llm.EnvOpenCodeConsoleURL, api.URL)
	now := time.Now()
	m.SetProviderUsageClock(func() time.Time { return now }, nil)
	for _, token := range []string{"rejected", "rotated"} {
		data := fmt.Sprintf(`{"access_token":%q,"refresh_token":"refresh","expires_at":%d,"org_id":"org-one","email":"a@example.org","obtained_at":"2026-01-01T00:00:00Z"}`, token, now.Unix()+3600)
		if err := llm.SaveOpenCodeAuthFile(path, []byte(data)); err != nil {
			t.Fatal(err)
		}
		u, err := m.ProviderUsage(t.Context(), p.Name, false)
		if err != nil || token == "rejected" && u.Error != "unauthorized" || token == "rotated" && len(u.Windows) != 3 {
			t.Fatalf("%s read: %+v %v", token, u, err)
		}
		now = now.Add(2 * time.Minute)
	}
	if calls.Load() != 2 {
		t.Fatal("expected a fresh read")
	}
}

func TestOpenCodeUsageRetriesRejectedLogin(t *testing.T) {
	for _, tc := range []struct {
		name                string
		status, retryStatus int
		wantUsage, wantAuth int32
		wasUnsupported      bool
		command             string
	}{
		{"refresh an unexpired token", 401, 200, 2, 1, false, ""},
		{"endpoint restored", 401, 200, 3, 1, true, ""},
		{"second rejection stops retries", 401, 401, 2, 1, false, ""},
		{"empty helper does not restart retries", 401, 401, 2, 1, false, "exit 0"},
		{"permission denied", 403, 403, 1, 0, false, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := config.ProviderConfig{Name: "work", Type: "opencode", Proxy: "none", APIKeyCommand: tc.command}
			m := openCodeTestManager(t, p)
			clock := newFakeUsageClock()
			m.SetProviderUsageClock(clock.Now, clock.After)
			path := usageAuthPath(m.activeCfg(), &p)
			data := fmt.Sprintf(`{"access_token":"rejected","refresh_token":"refresh","expires_at":%d,"org_id":"org-one","org_name":"One"}`, time.Now().Add(time.Hour).Unix())
			if err := llm.SaveOpenCodeAuthFile(path, []byte(data)); err != nil {
				t.Fatal(err)
			}
			var usage, auth atomic.Int32
			api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/auth/device/token":
					auth.Add(1)
					_, _ = io.WriteString(w, `{"access_token":"fresh","refresh_token":"rotated","expires_in":3600,"org_id":"org-one"}`)
				case "/usage":
					if usage.Add(1) == 1 && tc.wasUnsupported {
						w.WriteHeader(http.StatusNotFound)
						return
					}
					if r.Header.Get("Authorization") == "Bearer rejected" {
						w.WriteHeader(tc.status)
						return
					}
					if r.Header.Get("Authorization") != "Bearer fresh" || r.Header.Get("x-org-id") != "org-one" {
						t.Error("retried with the rejected token or wrong organization")
						w.WriteHeader(http.StatusUnauthorized)
						return
					}
					w.WriteHeader(tc.retryStatus)
					_, _ = io.WriteString(w, goUsagePayload)
				default:
					http.NotFound(w, r)
				}
			}))
			defer api.Close()
			t.Setenv(llm.EnvOpenCodeBaseURL, api.URL)
			t.Setenv(llm.EnvOpenCodeConsoleURL, api.URL)
			if tc.wasUnsupported {
				if u, err := m.ProviderUsage(t.Context(), p.Name, false); err != nil || !u.Unsupported {
					t.Fatalf("missing endpoint: %+v, %v", u, err)
				}
				clock.advance(time.Minute)
			}
			read := func(refresh, success bool) {
				t.Helper()
				u, err := m.ProviderUsage(t.Context(), p.Name, refresh)
				if err != nil || success && (u.Error != "" || len(u.Windows) != 3) || !success && (u.Error != "unauthorized" || len(u.Windows) != 0) {
					t.Fatalf("usage after %d requests: %+v, %v", usage.Load(), u, err)
				}
			}
			read(tc.wasUnsupported, false)
			clock.advance(30 * time.Second)
			read(false, false)
			clock.advance(30 * time.Second)
			read(false, tc.retryStatus == 200)
			if tc.retryStatus != 200 {
				clock.advance(2 * time.Minute)
				read(false, false)
			}
			if usage.Load() != tc.wantUsage || auth.Load() != tc.wantAuth {
				t.Fatalf("usage calls = %d, refreshes = %d", usage.Load(), auth.Load())
			}
		})
	}
}

func TestOpenCodeUsageHelperSwitch(t *testing.T) {
	command := `echo "$CODDY_TEST_USAGE_KEY"`
	switch platform.CurrentShell().Kind {
	case platform.ShellPwsh, platform.ShellPowerShell:
		command = `echo $env:CODDY_TEST_USAGE_KEY`
	case platform.ShellCmd:
		command = `echo %CODDY_TEST_USAGE_KEY%`
	}
	p := config.ProviderConfig{Name: "work", Type: "opencode", Proxy: "none", APIKeyCommand: command}
	m := openCodeTestManager(t, p)
	clock := newFakeUsageClock()
	m.SetProviderUsageClock(clock.Now, clock.After)
	var calls atomic.Int32
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := calls.Add(1)
		if (r.Header.Get("Authorization") == "Bearer first") != (n <= 2) {
			t.Error("unexpected credential")
		}
		if n == 1 {
			_, _ = io.WriteString(w, goUsagePayload)
			return
		}
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer api.Close()
	t.Setenv(llm.EnvOpenCodeBaseURL, api.URL)
	for i, key := range []string{"first", "first", "second"} {
		t.Setenv("CODDY_TEST_USAGE_KEY", key)
		u, err := m.ProviderUsage(t.Context(), p.Name, false)
		if err != nil || u.Stale != (i == 1) || (len(u.Windows) > 0) != (i < 2) || (i > 0 && u.Error != ProviderUsageErrorUnavailable) {
			t.Fatalf("read %d: %+v, %v", i, u, err)
		}
		clock.advance(time.Minute)
	}
	if calls.Load() != 3 || len(m.CachedProviderUsage()[p.Name].Windows) != 0 {
		t.Fatal("metrics retained the previous account's limits")
	}
}

func TestOpenCodeUsageMissingEndpoint(t *testing.T) {
	for _, status := range []int{http.StatusNotFound, http.StatusMethodNotAllowed} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			p := config.ProviderConfig{Name: "work", Type: "opencode", APIKey: "test", Proxy: "none"}
			m := openCodeTestManager(t, p)
			clock := newFakeUsageClock()
			m.SetProviderUsageClock(clock.Now, clock.After)
			var calls atomic.Int32
			api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				if calls.Add(1) == 1 {
					w.WriteHeader(status)
					return
				}
				_, _ = io.WriteString(w, goUsagePayload)
			}))
			defer api.Close()
			t.Setenv(llm.EnvOpenCodeBaseURL, api.URL)
			for range 2 {
				u, err := m.ProviderUsage(t.Context(), p.Name, false)
				if err != nil || !u.Unsupported || u.Disabled || u.Error != "" || calls.Load() != 1 {
					t.Fatalf("missing endpoint: %+v, %v, %d calls", u, err, calls.Load())
				}
				clock.advance(time.Minute)
			}
			u, err := m.ProviderUsage(t.Context(), p.Name, true)
			if err != nil || u.Unsupported || len(u.Windows) != 3 || calls.Load() != 2 {
				t.Fatalf("manual refresh: %+v, %v, %d calls", u, err, calls.Load())
			}
		})
	}
}

func TestOpenCodeUsageCredentialRetry(t *testing.T) {
	for _, tc := range []struct {
		name, command string
		wantRetry     bool
	}{
		{"empty helper", "exit 0", true},
		{"missing login", "", false},
		{"environment key over device login", "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := config.ProviderConfig{Name: "work", Type: "opencode", Proxy: "none", APIKeyCommand: tc.command}
			m := openCodeTestManager(t, p)
			now := time.Now()
			m.SetProviderUsageClock(func() time.Time { return now }, nil)
			api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(http.StatusUnauthorized)
			}))
			defer api.Close()
			t.Setenv(llm.EnvOpenCodeBaseURL, api.URL)
			if tc.name == "environment key over device login" {
				t.Setenv(config.ProviderAPIKeyEnvVarName(p.Name), "rejected-key")
				path := usageAuthPath(m.activeCfg(), &p)
				data := fmt.Sprintf(`{"access_token":"saved","refresh_token":"refresh","expires_at":%d,"org_id":"org-one"}`, now.Unix()+3600)
				if err := llm.SaveOpenCodeAuthFile(path, []byte(data)); err != nil {
					t.Fatal(err)
				}
			}
			u, err := m.ProviderUsage(t.Context(), p.Name, false)
			if err != nil || u.Error != "unauthorized" {
				t.Fatalf("rejection: %+v %v", u, err)
			}
			m.usage.mu.Lock()
			defer m.usage.mu.Unlock()
			e := m.usage.entries[p.Name]
			if m.usageRejectionExpiredLocked(&p, e, now.Add(time.Second)) || m.usageRejectionExpiredLocked(&p, e, now.Add(2*time.Minute)) != tc.wantRetry {
				t.Errorf("expected retry after a minute: %t", tc.wantRetry)
			}
		})
	}
}
