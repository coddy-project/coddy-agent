package llm

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func standGrokEndpoints(base string) func() {
	oldBase, oldToken := grokDefaultBase, grokTokenURL
	grokDefaultBase, grokTokenURL = base+"/v1", base+"/oauth2/token"
	return func() { grokDefaultBase, grokTokenURL = oldBase, oldToken }
}

func TestGrokUsesCLITokenOnlyForTheOfficialHost(t *testing.T) {
	if !grokUsesCLIToken("https://cli-chat-proxy.grok.com/v1") {
		t.Fatal("official host")
	}
	if !grokUsesCLIToken("https://CLI-CHAT-PROXY.GROK.COM/v1") {
		t.Fatal("host case")
	}
	for _, base := range []string{"http://cli-chat-proxy.grok.com/v1", "https://cli-chat-proxy.grok.com:8443/v1", "https://user@cli-chat-proxy.grok.com/v1"} {
		if grokUsesCLIToken(base) {
			t.Errorf("unsafe CLI endpoint %s", base)
		}
	}
	if grokUsesCLIToken("https://evil.example/v1") {
		t.Fatal("other host")
	}

}

func TestGrokEndpointDefaultsToTheOfficialProxy(t *testing.T) {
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
	s := &grokStore{Path: path, Refresh: func(context.Context, string, string) (string, string, time.Time, error) {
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
	if _, err := os.Stat(path + ".refresh.lock"); !os.IsNotExist(err) {
		t.Fatal("fresh read took the refresh lock")
	}
	if string(after) != string(before) {
		t.Fatal("auth file changed")
	}
}

func TestGrokRefreshKeepsOtherFields(t *testing.T) {
	path := writeGrokAuth(t, "access-1", "refresh-1", time.Now().Add(-time.Hour).UTC().Format(time.RFC3339Nano))
	s := &grokStore{Path: path, Refresh: func(context.Context, string, string) (string, string, time.Time, error) {
		return "access-2", "refresh-2", time.Now().Add(time.Hour), nil
	}}
	got, err := s.access(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if got != "access-2" {
		t.Fatalf("token = %q", got)
	}
	acc, top, _, err := readGrokAccount(path)
	if err != nil {
		t.Fatal(err)
	}
	if acc.Key != "access-2" || acc.RefreshToken != "refresh-2" || !strings.Contains(string(top["work"]), `"keep"`) {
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
	s := &grokStore{Path: path, Refresh: func(context.Context, string, string) (string, string, time.Time, error) {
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
	s := &grokStore{Path: path, Refresh: func(context.Context, string, string) (string, string, time.Time, error) {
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
	defer standGrokEndpoints(srv.URL)()
	_, _, _, err := grokOAuthRefresh(t.Context(), srv.Client(), "client-1", "refresh-1")
	if err == nil || strings.Contains(err.Error(), "secret-leak") || !strings.Contains(err.Error(), "401") {
		t.Fatal(err)
	}
	if !strings.Contains(form, "grant_type=refresh_token") || !strings.Contains(form, "client_id=client-1") || !strings.Contains(form, "refresh_token=refresh-1") {
		t.Fatalf("form = %s", form)
	}
}

func TestGrokExplicitKeySkipsTheAuthFile(t *testing.T) {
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

func TestGrokCrossPortRedirectDoesNotResendCredentials(t *testing.T) {
	var evilAuth string
	evilHit := false
	evil := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		evilHit = true
		evilAuth = r.Header.Get("Authorization")
		http.Error(w, "no", http.StatusOK)
	}))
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
			in.BaseURL = ""
			defer standGrokEndpoints(good.URL)()
			t.Setenv("CODDY_GROK_AUTH_FILE", writeGrokAuth(t, "access-1", "refresh-1", time.Now().Add(time.Hour).UTC().Format(time.RFC3339Nano)))
		} else {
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
	t.Setenv("CODDY_GROK_CLIENT_VERSION", "1.2.3")
	t.Setenv("CODDY_GROK_AUTH_FILE", writeGrokAuth(t, "access-1", "refresh-1", time.Now().Add(time.Hour).UTC().Format(time.RFC3339Nano)))
	hit := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hit = true
		http.Error(w, "no", http.StatusOK)
	}))
	defer srv.Close()
	p, err := NewProvider(ProviderInput{Type: "grok", Name: "grok", Model: "grok-4.7", BaseURL: srv.URL})
	if err == nil {
		_, err = p.Complete(t.Context(), []Message{{Role: RoleUser, Content: "hi"}}, nil)
	}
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
	got, err := grokClientVersion(t.Context())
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
	defer standGrokEndpoints(srv.URL)()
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

func writeGrokAuth(t testing.TB, key, refresh, exp string) string {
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
			"oidc_issuer":    "https://auth.x.ai",
			"oidc_client_id": "client-1",
			"note":           "keep",
		},
	}, "", "  ")
	if err != nil {
		panic(err)
	}
	return string(body) + "\n"
}

func BenchmarkGrokFreshLogin(b *testing.B) {
	path := writeGrokAuth(b, "access", "refresh", time.Now().Add(time.Hour).Format(time.RFC3339))
	store := grokStore{Path: path}
	b.ReportAllocs()
	for b.Loop() {
		if _, err := store.access(b.Context()); err != nil {
			b.Fatal(err)
		}
	}
}

func TestGrokUnsafeOrAmbiguousLogin(t *testing.T) {
	body := grokAuthJSON("access", "refresh", time.Now().Add(time.Hour).Format(time.RFC3339))
	for name, raw := range map[string]string{
		"foreign issuer":  strings.Replace(body, "https://auth.x.ai", "https://cursor.com", 1),
		"insecure issuer": strings.Replace(body, "https://auth.x.ai", "http://auth.x.ai", 1),
		"two accounts":    strings.TrimSuffix(body, "}\n") + "," + strings.Replace(body[1:], "work", "personal", 1),
	} {
		t.Run(name, func(t *testing.T) {
			if !json.Valid([]byte(raw)) {
				t.Fatal("bad fixture")
			}
			path := filepath.Join(t.TempDir(), "auth.json")
			if err := os.WriteFile(path, []byte(raw), 0600); err != nil {
				t.Fatal(err)
			}
			if _, err := (&grokStore{Path: path}).access(t.Context()); err == nil {
				t.Fatal("accepted unsafe login")
			}
		})
	}
}

func TestGrokRefreshPreservesConcurrentMetadata(t *testing.T) {
	path := writeGrokAuth(t, "access", "refresh", time.Now().Add(-time.Hour).Format(time.RFC3339))
	store := grokStore{Path: path, Refresh: func(context.Context, string, string) (string, string, time.Time, error) {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		edited := strings.Replace(string(data), `"note": "keep"`, `"note": 9007199254740993`, 1)
		if err := os.WriteFile(path, []byte(edited), 0600); err != nil {
			t.Fatal(err)
		}
		return "new", "next", time.Now().Add(time.Hour), nil
	}}
	if _, err := store.access(t.Context()); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(path)
	if err != nil || !strings.Contains(string(raw), "9007199254740993") {
		t.Fatal("lost updated metadata", err)
	}
}

func TestGrokVersionRecoversFromFailure(t *testing.T) {
	t.Setenv("CODDY_GROK_BIN", filepath.Join(t.TempDir(), "missing"))
	t.Setenv("CODDY_GROK_CLIENT_VERSION", "")
	rt := &grokRT{}
	if _, err := rt.version(t.Context()); err == nil {
		t.Fatal("missing binary succeeded")
	}
	t.Setenv("CODDY_GROK_CLIENT_VERSION", "1.2.3")
	if got, err := rt.version(t.Context()); err != nil || got != "1.2.3" {
		t.Fatal("cached failure", err)
	}
}

func TestGrokRefreshOnceAcrossCallers(t *testing.T) {
	path := writeGrokAuth(t, "old", "keep", time.Now().Add(-time.Hour).Format(time.RFC3339))
	var calls atomic.Int32
	store := grokStore{Path: path, Refresh: func(context.Context, string, string) (string, string, time.Time, error) {
		calls.Add(1)
		return "new", "", time.Now().Add(time.Hour), nil
	}}
	results := make(chan bool, 4)
	for range cap(results) {
		go func() { token, err := store.access(t.Context()); results <- err == nil && token == "new" }()
	}
	for range cap(results) {
		if !<-results {
			t.Error("refresh failed")
		}
	}
	acc, _, _, err := readGrokAccount(path)
	if err != nil || calls.Load() != 1 || acc.RefreshToken != "keep" {
		t.Fatalf("refresh calls = %d, error = %v", calls.Load(), err)
	}
}

func TestGrokRefusesAnotherRowsLogin(t *testing.T) {
	t.Setenv("CODDY_GROK_CLIENT_VERSION", "1.2.3")
	t.Setenv("CODDY_GROK_AUTH_FILE", writeGrokAuth(t, "fresh", "r", time.Now().Add(time.Hour).Format(time.RFC3339)))
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Error("unexpected request") }))
	defer srv.Close()
	defer standGrokEndpoints(srv.URL)()
	in := ProviderInput{Type: "grok", Name: "other", Model: "m", NoCLILogin: true}
	if _, err := NewProvider(in); err == nil {
		t.Error("chat accepted the login")
	}
	if _, err := ListModels(t.Context(), in); err == nil {
		t.Error("discovery accepted the login")
	}
	if _, err := withGrokClient(nil, in, grokDefaultBase); err == nil {
		t.Error("accepted nil HTTP client")
	}
}
