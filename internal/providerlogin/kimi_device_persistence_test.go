package providerlogin

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/llm"
)

func TestKimiLoginStoresDeviceIdentity(t *testing.T) {
	if !llm.KimiRefreshSupported() {
		t.Skip("secure Kimi credential store is unavailable")
	}
	home := t.TempDir()
	if err := os.Chmod(home, 0o700); err != nil {
		t.Fatal(err)
	}
	id, err := config.NewKimiIdentity()
	if err != nil {
		t.Fatal(err)
	}
	store := llm.NewKimiCredentialStore(config.KimiIdentityDir(home, id))
	attempt, err := store.BeginLogin(context.Background(), "global")
	if err != nil {
		t.Fatal(err)
	}
	const deviceID = "9f7f5b16-a233-48f3-8c56-8c5526809c12"
	login := &KimiLogin{store: store, region: "global", attempt: attempt, waitToken: func(context.Context) (llm.KimiToken, error) {
		return llm.KimiToken{AccessToken: "synthetic", RefreshToken: "synthetic-refresh", ExpiresAt: time.Now().Add(time.Hour).Unix(), ExpiresIn: 3600, DeviceID: deviceID}, nil
	}}
	if err := login.Wait(context.Background()); err != nil {
		t.Fatal(err)
	}
	credential, state, err := store.Load("global")
	if err != nil || state != llm.KimiCredentialValid || credential.DeviceID != deviceID {
		t.Fatalf("device ID was not saved: state=%v error=%v", state, err)
	}
}

func TestKimiSourceDuringRotation(t *testing.T) {
	if !llm.KimiRefreshSupported() {
		t.Skip("secure Kimi credential store is unavailable")
	}
	cfg := &config.Config{Paths: config.Paths{Home: t.TempDir()}}
	if err := os.Chmod(cfg.Paths.Home, 0700); err != nil {
		t.Fatal(err)
	}
	p := &config.ProviderConfig{Name: "kimi", Type: "kimi", KimiIdentity: "0123456789abcdef0123456789abcdef"}
	store := llm.NewKimiCredentialStore(config.KimiIdentityDir(cfg.Paths.Home, p.KimiIdentity))
	attempt, err := store.BeginLogin(t.Context(), "global")
	if err != nil {
		t.Fatal(err)
	}
	cred := llm.KimiCredential{AccessToken: "old", RefreshToken: "refresh"}
	if err := store.CompleteLogin(t.Context(), "global", attempt, cred); err != nil {
		t.Fatal(err)
	}
	stand := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if KimiSource(cfg, p) != "managed" {
			t.Error("active rotation appeared signed out")
		}
		http.Error(w, "lost response", http.StatusBadGateway)
	}))
	defer stand.Close()
	r, err := llm.NewKimiCredentialRefresher(store, "global", stand.URL, stand.Client())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.ForceAccessToken(t.Context()); err == nil || KimiSource(cfg, p) != "" {
		t.Fatal("an abandoned rotation must not report a live login")
	}
}
