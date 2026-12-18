package session

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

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
			Name: "pi", Type: "acp",
			ACP: &config.ACPProviderConfig{
				Command: "/opt/pi/pi-acp",
				Env:     map[string]string{"PI_ACP_PI_COMMAND": "/opt/pi/pi"},
			},
		})
	})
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
	if u.Windows[0].ResetsAt != "2027-01-01T08:00:00Z" || u.Windows[0].ResetInSec <= 0 {
		t.Fatalf("reset = %+v", u.Windows[0])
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
