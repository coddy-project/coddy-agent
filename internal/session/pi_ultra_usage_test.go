package session

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/llm"
)

func TestProviderUsagePiACPShowsTheMonthlyWindow(t *testing.T) {
	const token = "ya29.session-bearer"
	var gotAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"remainingPercentage":0,"resetTime":"2027-01-01T08:00:00Z","modelUsages":[{"model":"gemini-4-neon","usedPercentage":99.7}]}`))
	}))
	defer srv.Close()
	restore := llm.SetPiUltraUsageTestHooks(func(context.Context, string) (string, error) {
		return token, nil
	}, srv.URL)
	defer restore()

	m := newUsageManagerWith(t, newUsageStand(t), &usageCapture{}, nil, func(cfg *config.Config) {
		cfg.Providers = append(cfg.Providers, config.ProviderConfig{
			Name: "pi", Type: "acp", Proxy: "none",
			ACP: &config.ACPProviderConfig{
				Command: "/opt/pi/pi-acp",
				Env:     map[string]string{"PI_ACP_PI_COMMAND": "/opt/pi/pi"},
			},
		})
	})
	clock := newFakeUsageClock()
	m.SetProviderUsageClock(clock.Now, clock.After)
	u, err := m.ProviderUsage(context.Background(), "pi", false)
	if err != nil {
		t.Fatal(err)
	}
	if gotAuth != "Bearer "+token {
		t.Fatalf("authorization = %q", gotAuth)
	}
	raw, _ := json.Marshal(u)
	if strings.Contains(string(raw), token) || u.Blocked || u.Plan != "Google AI Ultra" || u.ProviderType != "acp" {
		t.Fatalf("update = %+v", u)
	}
	if len(u.Windows) != 1 || u.Windows[0].ID != "month" || u.Windows[0].Label != "month" || u.Windows[0].UsedPercent != 100 || !u.Windows[0].Exhausted {
		t.Fatalf("window = %+v", u.Windows)
	}
	resetAt := time.Date(2027, 1, 1, 8, 0, 0, 0, time.UTC)
	wantReset := int(resetAt.Sub(clock.Now()).Seconds())
	if u.Windows[0].ResetsAt != "2027-01-01T08:00:00Z" || u.Windows[0].ResetInSec != wantReset {
		t.Fatalf("reset = %+v want %d", u.Windows[0], wantReset)
	}
	if len(m.CachedProviderUsage()["pi"].Windows) != 1 {
		t.Fatal("missing Pi month in the cached snapshot")
	}
	next := usageConfigClone(m.Cfg())
	row := next.FindProvider("pi")
	profile := *row.ACP
	profile.CWD = t.TempDir()
	row.ACP = &profile
	m.storeConfig(next)
	if _, ok := m.CachedProviderUsage()["pi"]; ok {
		t.Fatal("cached snapshot still shows the previous Pi profile")
	}
}

func TestProviderUsageOtherACPIsNotRead(t *testing.T) {
	called := false
	restore := llm.SetPiUltraUsageTestHooks(func(context.Context, string) (string, error) {
		called = true
		return "", context.Canceled
	}, "http://127.0.0.1:0")
	defer restore()
	m := newUsageManagerWith(t, newUsageStand(t), &usageCapture{}, nil, func(cfg *config.Config) {
		cfg.Providers = append(cfg.Providers, config.ProviderConfig{
			Name: "agy", Type: "acp",
			ACP: &config.ACPProviderConfig{Command: "agy", Args: []string{"acp"}},
		})
	})
	u, err := m.ProviderUsage(context.Background(), "agy", false)
	if err != nil || u == nil || !u.Unsupported || u.Disabled || called {
		t.Fatalf("agy err=%v update=%+v called=%v", err, u, called)
	}
}

func TestProviderUsagePiPanelOffIsNotRead(t *testing.T) {
	called := false
	restore := llm.SetPiUltraUsageTestHooks(func(context.Context, string) (string, error) {
		called = true
		return "", context.Canceled
	}, "http://127.0.0.1:0")
	defer restore()
	off := false
	m := newUsageManagerWith(t, newUsageStand(t), &usageCapture{}, nil, func(cfg *config.Config) {
		cfg.Providers = append(cfg.Providers, config.ProviderConfig{
			Name: "pi", Type: "acp", UsageLimitsPanel: &off,
			ACP: &config.ACPProviderConfig{Command: "pi-acp"},
		})
	})
	if ProviderUsageEnabled(m.activeCfg().FindProvider("pi")) {
		t.Fatal("panel off must not be enabled")
	}
	u, err := m.ProviderUsage(context.Background(), "pi", false)
	if err != nil || u == nil || !u.Unsupported || !u.Disabled || called {
		t.Fatalf("panel off err=%v update=%+v called=%v", err, u, called)
	}
}

func TestProviderUsagePiUnauthorizedRetriesAfterTheCommandDelay(t *testing.T) {
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"remainingPercentage":0,"resetTime":"2027-01-01T08:00:00Z"}`))
	}))
	defer srv.Close()
	restore := llm.SetPiUltraUsageTestHooks(func(context.Context, string) (string, error) {
		calls++
		if calls == 1 {
			return "", &llm.ProviderUsageError{Kind: llm.ProviderUsageUnauthorized, Detail: "pi google-ai-ultra login is not ready"}
		}
		return "ya29.session-bearer", nil
	}, srv.URL)
	defer restore()
	m := newUsageManagerWith(t, newUsageStand(t), &usageCapture{}, nil, func(cfg *config.Config) {
		cfg.Providers = append(cfg.Providers, config.ProviderConfig{
			Name: "pi", Type: "acp", Proxy: "none",
			ACP: &config.ACPProviderConfig{
				Command: "pi-acp",
				Env:     map[string]string{"PI_ACP_PI_COMMAND": "/opt/pi/pi"},
			},
		})
	})
	clock := newFakeUsageClock()
	m.SetProviderUsageClock(clock.Now, clock.After)
	first, err := m.ProviderUsage(context.Background(), "pi", false)
	if err != nil || first.Error != ProviderUsageErrorUnauthorized || calls != 1 {
		t.Fatalf("first err=%v update=%+v calls=%d", err, first, calls)
	}
	second, err := m.ProviderUsage(context.Background(), "pi", false)
	if err != nil || second.Error != ProviderUsageErrorUnauthorized || calls != 1 {
		t.Fatalf("sticky err=%v update=%+v calls=%d", err, second, calls)
	}
	clock.advance(providerUsageCredentialRetry)
	third, err := m.ProviderUsage(context.Background(), "pi", false)
	if err != nil || third.Error != "" || calls != 2 || len(third.Windows) != 1 || third.Windows[0].UsedPercent != 100 {
		t.Fatalf("retry err=%v update=%+v calls=%d", err, third, calls)
	}
	if strings.Contains(string(mustJSON(third)), "ya29.session-bearer") {
		t.Fatal("snapshot contains the bearer")
	}
}

func TestProviderUsagePiUnauthorizedDatesTheReplacement(t *testing.T) {
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"remainingPercentage":40,"resetTime":"2027-01-01T08:00:00Z"}`))
	}))
	defer srv.Close()
	restore := llm.SetPiUltraUsageTestHooks(func(context.Context, string) (string, error) {
		calls++
		if calls == 1 {
			return "ya29.session-bearer", nil
		}
		return "", &llm.ProviderUsageError{Kind: llm.ProviderUsageUnauthorized, Detail: "pi google-ai-ultra login is not ready"}
	}, srv.URL)
	defer restore()
	m := newUsageManagerWith(t, newUsageStand(t), &usageCapture{}, nil, func(cfg *config.Config) {
		cfg.Providers = append(cfg.Providers, config.ProviderConfig{
			Name: "pi", Type: "acp", Proxy: "none",
			ACP: &config.ACPProviderConfig{
				Command: "pi-acp",
				Env:     map[string]string{"PI_ACP_PI_COMMAND": "/opt/pi/pi"},
			},
		})
	})
	clock := newFakeUsageClock()
	m.SetProviderUsageClock(clock.Now, clock.After)
	first, err := m.ProviderUsage(context.Background(), "pi", false)
	if err != nil || first.Error != "" || first.FetchedAt == "" || len(first.Windows) != 1 || first.Windows[0].UsedPercent != 60 || first.Windows[0].Exhausted {
		t.Fatalf("first err=%v update=%+v", err, first)
	}
	clock.advance(providerUsageFloor)
	second, err := m.ProviderUsage(context.Background(), "pi", true)
	if err != nil || calls != 2 || second.Error != ProviderUsageErrorUnauthorized || second.FetchedAt == "" || second.FetchedAt == first.FetchedAt || len(second.Windows) != 0 {
		t.Fatalf("replacement err=%v update=%+v calls=%d", err, second, calls)
	}
	if strings.Contains(string(mustJSON(second)), "ya29.session-bearer") {
		t.Fatal("snapshot contains the bearer")
	}
}

func mustJSON(v any) []byte {
	raw, _ := json.Marshal(v)
	return raw
}
