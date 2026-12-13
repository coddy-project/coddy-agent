package llm

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestGrokUsesCLITokenOnlyForTheOfficialHost(t *testing.T) {
	t.Setenv("CODDY_GROK_BASE_URL", "")
	if !grokUsesCLIToken("https://cli-chat-proxy.grok.com/v1") {
		t.Fatal("official host")
	}
	if !grokUsesCLIToken("https://CLI-CHAT-PROXY.GROK.COM/v1") {
		t.Fatal("host case")
	}
	if grokUsesCLIToken("https://evil.example/v1") {
		t.Fatal("other host")
	}
	t.Setenv("CODDY_GROK_BASE_URL", "http://127.0.0.1:9/v1")
	if !grokUsesCLIToken("http://127.0.0.1:9/v1") {
		t.Fatal("process redirect")
	}
}

func TestGrokEndpointDefaultsToTheOfficialProxy(t *testing.T) {
	t.Setenv("CODDY_GROK_BASE_URL", "")
	if got := ProviderEndpoint("grok", ""); got != grokDefaultBase {
		t.Fatalf("endpoint = %s", got)
	}
}

func TestGrokFreshLoginSkipsRefresh(t *testing.T) {
	path := writeGrokAuth(t, "access-1", "refresh-1", time.Now().Add(time.Hour).UTC().Format(time.RFC3339Nano))
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	s := &grokStore{Path: path, Refresh: func(context.Context, string, string, string) (string, string, time.Time, error) {
		t.Fatal("refreshed a fresh token")
		return "", "", time.Time{}, nil
	}}
	got, err := s.access(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if got != "access-1" {
		t.Fatalf("token = %q", got)
	}
	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(after) != string(before) {
		t.Fatal("auth file changed")
	}
}

func TestGrokRefreshKeepsOtherFields(t *testing.T) {
	path := writeGrokAuth(t, "access-1", "refresh-1", time.Now().Add(-time.Hour).UTC().Format(time.RFC3339Nano))
	s := &grokStore{Path: path, Refresh: func(context.Context, string, string, string) (string, string, time.Time, error) {
		return "access-2", "refresh-2", time.Now().Add(time.Hour), nil
	}}
	got, err := s.access(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if got != "access-2" {
		t.Fatalf("token = %q", got)
	}
	acc, _, _, err := readGrokAccount(path)
	if err != nil {
		t.Fatal(err)
	}
	if acc.Key != "access-2" || acc.RefreshToken != "refresh-2" || acc.fields["note"] != "keep" {
		t.Fatalf("account = %+v", acc)
	}
	st, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	// Windows reports the writable bit only, so 0600 is not observable there.
	if runtime.GOOS != "windows" && st.Mode().Perm() != 0o600 {
		t.Fatalf("mode = %o", st.Mode().Perm())
	}
}

func TestGrokRefreshRaceDoesNotOverwrite(t *testing.T) {
	path := writeGrokAuth(t, "access-1", "refresh-1", time.Now().Add(-time.Hour).UTC().Format(time.RFC3339Nano))
	s := &grokStore{Path: path, Refresh: func(context.Context, string, string, string) (string, string, time.Time, error) {
		if err := os.WriteFile(path, []byte(grokAuthJSON("access-raced", "refresh-raced", time.Now().Add(time.Hour).UTC().Format(time.RFC3339Nano))), 0o600); err != nil {
			t.Fatal(err)
		}
		return "access-2", "refresh-2", time.Now().Add(time.Hour), nil
	}}
	got, err := s.access(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if got != "access-raced" {
		t.Fatalf("token = %q", got)
	}
	acc, _, _, err := readGrokAccount(path)
	if err != nil {
		t.Fatal(err)
	}
	if acc.Key != "access-raced" || acc.RefreshToken != "refresh-raced" {
		t.Fatalf("account overwritten: %+v", acc)
	}
}

func TestGrokIncompleteRefreshDoesNotWrite(t *testing.T) {
	path := writeGrokAuth(t, "access-1", "refresh-1", time.Now().Add(-time.Hour).UTC().Format(time.RFC3339Nano))
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	s := &grokStore{Path: path, Refresh: func(context.Context, string, string, string) (string, string, time.Time, error) {
		return "", "refresh-2", time.Now().Add(time.Hour), nil
	}}
	if _, err := s.access(context.Background()); err == nil || !strings.Contains(err.Error(), "incomplete") {
		t.Fatal(err)
	}
	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(after) != string(before) {
		t.Fatal("auth file changed")
	}
}

func TestGrokOAuthRefreshFormHidesTheBodyOnFailure(t *testing.T) {
	var form string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		form = r.Form.Encode()
		http.Error(w, "secret-leak", http.StatusUnauthorized)
	}))
	defer srv.Close()
	_, _, _, err := grokOAuthRefresh(context.Background(), srv.Client(), srv.URL, "client-1", "refresh-1")
	if err == nil || strings.Contains(err.Error(), "secret-leak") || !strings.Contains(err.Error(), "401") {
		t.Fatal(err)
	}
	if !strings.Contains(form, "grant_type=refresh_token") || !strings.Contains(form, "client_id=client-1") || !strings.Contains(form, "refresh_token=refresh-1") {
		t.Fatalf("form = %s", form)
	}
}

func TestGrokExplicitKeySkipsTheAuthFile(t *testing.T) {
	t.Setenv("CODDY_GROK_BASE_URL", "")
	t.Setenv("CODDY_GROK_CLIENT_VERSION", "1.2.3")
	t.Setenv("CODDY_GROK_AUTH_FILE", filepath.Join(t.TempDir(), "missing.json"))
	var gotAuth, gotVer string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		gotVer = r.Header.Get(grokVersionHeader)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}]}`))
	}))
	defer srv.Close()
	p, err := NewProvider(ProviderInput{Type: "grok", Name: "grok", Model: "grok-4.7", APIKey: "explicit-key", BaseURL: srv.URL})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.Complete(context.Background(), []Message{{Role: RoleUser, Content: "hi"}}, nil); err != nil {
		t.Fatal(err)
	}
	if gotAuth != "Bearer explicit-key" || gotVer != "1.2.3" {
		t.Fatalf("auth=%q version=%q", gotAuth, gotVer)
	}
}

func TestGrokCrossHostRedirectDoesNotResendCredentials(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.2:0")
	if err != nil {
		t.Skip(err)
	}
	var evilAuth string
	evilHit := false
	evil := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		evilHit = true
		evilAuth = r.Header.Get("Authorization")
		http.Error(w, "no", http.StatusOK)
	}))
	evil.Listener = ln
	evil.Start()
	t.Cleanup(evil.Close)

	good := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Location", evil.URL+"/stolen")
		w.WriteHeader(http.StatusFound)
	}))
	t.Cleanup(good.Close)

	const chat = `{"choices":[{"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}]}`
	secretOf := func(cli bool) string {
		if cli {
			return "access-1"
		}
		return "explicit-key"
	}
	run := func(t *testing.T, cli bool) {
		t.Helper()
		evilHit = false
		evilAuth = ""
		secret := secretOf(cli)
		t.Setenv("CODDY_GROK_CLIENT_VERSION", "1.2.3")
		in := ProviderInput{Type: "grok", Name: "grok", Model: "grok-4.7", BaseURL: good.URL}
		if cli {
			t.Setenv("CODDY_GROK_BASE_URL", good.URL)
			t.Setenv("CODDY_GROK_AUTH_FILE", writeGrokAuth(t, "access-1", "refresh-1", time.Now().Add(time.Hour).UTC().Format(time.RFC3339Nano)))
		} else {
			t.Setenv("CODDY_GROK_BASE_URL", "")
			t.Setenv("CODDY_GROK_AUTH_FILE", filepath.Join(t.TempDir(), "missing.json"))
			in.APIKey = "explicit-key"
		}
		p, err := NewProvider(in)
		if err != nil {
			t.Fatal(err)
		}
		_, err = p.Complete(context.Background(), []Message{{Role: RoleUser, Content: "hi"}}, nil)
		if err == nil {
			t.Fatal("cross-host redirect completed")
		}
		if evilHit || strings.Contains(evilAuth, secret) || strings.Contains(err.Error(), secret) {
			t.Fatalf("leaked hit=%v auth=%q err=%v", evilHit, evilAuth, err)
		}
	}
	t.Run("cli", func(t *testing.T) { run(t, true) })
	t.Run("explicit", func(t *testing.T) { run(t, false) })

	t.Run("same host", func(t *testing.T) {
		var hops int
		var saw string
		var srv *httptest.Server
		srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			hops++
			saw = r.Header.Get("Authorization")
			if r.URL.Path != "/v1/landed" {
				w.Header().Set("Location", srv.URL+"/v1/landed")
				w.WriteHeader(http.StatusTemporaryRedirect)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(chat))
		}))
		t.Cleanup(srv.Close)
		t.Setenv("CODDY_GROK_BASE_URL", "")
		t.Setenv("CODDY_GROK_CLIENT_VERSION", "1.2.3")
		t.Setenv("CODDY_GROK_AUTH_FILE", filepath.Join(t.TempDir(), "missing.json"))
		p, err := NewProvider(ProviderInput{Type: "grok", Name: "grok", Model: "grok-4.7", APIKey: "explicit-key", BaseURL: srv.URL})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := p.Complete(context.Background(), []Message{{Role: RoleUser, Content: "hi"}}, nil); err != nil {
			t.Fatal(err)
		}
		if hops < 2 || saw != "Bearer explicit-key" {
			t.Fatalf("hops=%d auth=%q", hops, saw)
		}
	})
}

func TestGrokOtherHostDoesNotSendTheCLIToken(t *testing.T) {
	t.Setenv("CODDY_GROK_BASE_URL", "")
	t.Setenv("CODDY_GROK_CLIENT_VERSION", "1.2.3")
	t.Setenv("CODDY_GROK_AUTH_FILE", writeGrokAuth(t, "access-1", "refresh-1", time.Now().Add(time.Hour).UTC().Format(time.RFC3339Nano)))
	hit := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hit = true
		http.Error(w, "no", http.StatusOK)
	}))
	defer srv.Close()
	p, err := NewProvider(ProviderInput{Type: "grok", Name: "grok", Model: "grok-4.7", BaseURL: srv.URL})
	if err != nil {
		t.Fatal(err)
	}
	_, err = p.Complete(context.Background(), []Message{{Role: RoleUser, Content: "hi"}}, nil)
	if err == nil || hit {
		t.Fatalf("err=%v hit=%v", err, hit)
	}
	if strings.Contains(err.Error(), "access-1") || strings.Contains(err.Error(), "refresh-1") {
		t.Fatal(err)
	}
}

func TestGrokVersionComesFromTheBinary(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("stand-in grok is a shell script")
	}
	bin := filepath.Join(t.TempDir(), "grok")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\necho grok 9.8.7\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CODDY_GROK_BIN", bin)
	t.Setenv("CODDY_GROK_CLIENT_VERSION", "")
	t.Setenv("CODDY_GROK_BASE_URL", "")
	got, err := grokClientVersion()
	if err != nil {
		t.Fatal(err)
	}
	if got != "9.8.7" {
		t.Fatalf("version = %s", got)
	}
}

func TestGrokListModelsSendsTheLogin(t *testing.T) {
	path := writeGrokAuth(t, "access-1", "refresh-1", time.Now().Add(time.Hour).UTC().Format(time.RFC3339Nano))
	t.Setenv("CODDY_GROK_AUTH_FILE", path)
	t.Setenv("CODDY_GROK_CLIENT_VERSION", "1.2.3")
	var gotAuth, gotVer string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		gotVer = r.Header.Get(grokVersionHeader)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":[{"id":"grok-4.7"}]}`))
	}))
	defer srv.Close()
	t.Setenv("CODDY_GROK_BASE_URL", srv.URL)
	models, err := ListModels(context.Background(), ProviderInput{Type: "grok", Name: "grok"})
	if err != nil {
		t.Fatal(err)
	}
	if len(models) != 1 || models[0].ID != "grok-4.7" {
		t.Fatalf("models = %+v", models)
	}
	if gotAuth != "Bearer access-1" || gotVer != "1.2.3" {
		t.Fatalf("auth=%q version=%q", gotAuth, gotVer)
	}
}

func writeGrokAuth(t *testing.T, key, refresh, exp string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "auth.json")
	if err := os.WriteFile(path, []byte(grokAuthJSON(key, refresh, exp)), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func grokAuthJSON(key, refresh, exp string) string {
	body, err := json.MarshalIndent(map[string]any{
		"work": map[string]any{
			"key":            key,
			"refresh_token":  refresh,
			"expires_at":     exp,
			"oidc_issuer":    "https://issuer.example",
			"oidc_client_id": "client-1",
			"note":           "keep",
		},
	}, "", "  ")
	if err != nil {
		panic(err)
	}
	return string(body) + "\n"
}
