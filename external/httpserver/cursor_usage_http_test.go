//go:build http

package httpserver

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/session"
	"github.com/cucumber/godog"
)

func TestCursorTeamUsageSettings(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fake CLI uses a POSIX shell")
	}
	calls := 0
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if r.Method != "CONNECT" || r.Host != "api.cursor.com:443" {
			t.Errorf("unexpected proxy request: %s %s", r.Method, r.Host)
		}
		w.WriteHeader(502)
	}))
	defer proxy.Close()
	dir := t.TempDir()
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	if err := os.WriteFile(filepath.Join(dir, "agent"), []byte(`#!/bin/sh
[ -z "$WORK_CURSOR_ADMIN_API_KEY" ] || exit 1
printf '{"isAuthenticated":true,"userInfo":{"email":"dev@example.test"}}\n'
`), 0700); err != nil {
		t.Fatal(err)
	}
	ts := newProviderModelsServer(t, &config.Config{Paths: config.Paths{Home: dir}, Providers: []config.ProviderConfig{{Name: "work", Type: config.CursorProviderType, Proxy: proxy.URL}}})
	post := func(row, body string, want int) map[string]any {
		t.Helper()
		r, err := ts.Client().Post(ts.URL+"/coddy/providers/"+row+"/cursor-auth/usage", "application/json", strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = r.Body.Close() }()
		data, err := io.ReadAll(r.Body)
		if err != nil {
			t.Fatal(err)
		}
		if r.StatusCode != want {
			t.Fatalf("status %d: %s", r.StatusCode, data)
		}
		var out map[string]any
		if err := json.Unmarshal(data, &out); err != nil {
			t.Fatal(err)
		}
		return out
	}
	t.Setenv("WORK_CURSOR_ADMIN_API_KEY", "")
	if out := post("work", `{"email":"dev@example.test"}`, 200); out["unsupported"] != true {
		t.Fatal(out)
	}
	t.Setenv("WORK_CURSOR_ADMIN_API_KEY", "fake-admin-key")
	if out := post("new", `{"email":"dev@example.test"}`, 200); out["unsupported"] != true {
		t.Fatal(out)
	}
	if out := post("work", `{"email":"dev@example.test","proxy":"none"}`, 409); out["ok"] == true {
		t.Fatal(out)
	}
	post("work", `{"email":"other@example.test"}`, 409)
	if calls != 0 {
		t.Fatal("unsupported or changed draft made a request")
	}
	if out := post("work", `{"email":"dev@example.test"}`, 502); out["ok"] == true {
		t.Fatal(out)
	}
	if calls != 1 {
		t.Fatalf("proxy calls %d", calls)
	}
}

type cursorTestTransport func(*http.Request) (*http.Response, error)

func (f cursorTestTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestCursorTeamSpendDistinguishesZeroMissingAndUnmatched(t *testing.T) {
	for _, tc := range []struct {
		name, wire string
		found      bool
		limit      *float64
	}{
		{name: "no limits reported", wire: `{"teamMemberSpend":[{"email":"other@example.test","spendCents":99},{"email":"DEV@example.test","spendCents":0,"monthlyLimitDollars":null}]}`, found: true},
		{name: "explicit zero limit", wire: `{"teamMemberSpend":[{"email":"dev@example.test","spendCents":0,"monthlyLimitDollars":0}]}`, found: true, limit: new(float64)},
		{name: "no match", wire: `{"teamMemberSpend":[]}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			hc := &http.Client{Transport: cursorTestTransport(func(r *http.Request) (*http.Response, error) {
				key, pass, ok := r.BasicAuth()
				if !ok || key != "fake-key" || pass != "" || r.URL.String() != cursorSpendURL || r.Method != http.MethodPost {
					t.Fatal("wrong request")
				}
				var body map[string]any
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body["searchTerm"] != "dev@example.test" {
					t.Fatal(body, err)
				}
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(tc.wire))}, nil
			})}
			out, err := cursorTeamSpend(context.Background(), hc, "fake-key", "dev@example.test")
			if err != nil || (out != nil) != tc.found {
				t.Fatal(out, err)
			}
			if out != nil && (out.SpendCents == nil || *out.SpendCents != 0 || (out.MonthlyLimitDollars == nil) != (tc.limit == nil) || tc.limit != nil && *out.MonthlyLimitDollars != *tc.limit) {
				t.Fatal(out)
			}
		})
	}
}

func TestCursorTeamUsageFeature(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fake CLI uses a POSIX shell")
	}
	suite := godog.TestSuite{Name: "cursor_team_usage", Options: &godog.Options{Format: "pretty", Paths: []string{"../../features/cursor_team_usage.feature"}, TestingT: t}, ScenarioInitializer: func(sc *godog.ScenarioContext) {
		var server *httptest.Server
		var gotProxy, gotKey string
		var answer map[string]any
		sc.Step(`^a signed-in Cursor CLI and a saved provider with an Admin key and proxy$`, func() {
			dir := t.TempDir()
			t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
			t.Setenv("WORK_CURSOR_ADMIN_API_KEY", "fake-admin-key")
			if err := os.WriteFile(filepath.Join(dir, "agent"), []byte("#!/bin/sh\nprintf '{\"isAuthenticated\":true,\"userInfo\":{\"email\":\"dev@example.test\"}}\\n'\n"), 0700); err != nil {
				t.Fatal(err)
			}
			cfg := &config.Config{Paths: config.Paths{Home: dir}, Providers: []config.ProviderConfig{{Name: "work", Type: config.CursorProviderType, Proxy: "http://proxy.test:8080"}}}
			mgr := session.NewManager(cfg, noopSender{}, nil, slog.Default(), dir, nil)
			srv := New(cfg, mgr, slog.Default(), dir)
			srv.cursorUsageClient = func(proxy string) (*http.Client, error) {
				gotProxy = proxy
				return &http.Client{Transport: cursorTestTransport(func(r *http.Request) (*http.Response, error) {
					gotKey, _, _ = r.BasicAuth()
					return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"teamMemberSpend":[{"email":"dev@example.test","spendCents":123,"monthlyLimitDollars":0}]}`))}, nil
				})}, nil
			}
			server = httptest.NewServer(srv.Handler())
			t.Cleanup(server.Close)
		})
		sc.Step(`^Settings explicitly checks team spending$`, func() {
			res, err := server.Client().Post(server.URL+"/coddy/providers/work/cursor-auth/usage", "application/json", strings.NewReader(`{"email":"dev@example.test","proxy":"http://proxy.test:8080"}`))
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = res.Body.Close() }()
			if res.StatusCode != 200 {
				t.Fatalf("status %d", res.StatusCode)
			}
			if err := json.NewDecoder(res.Body).Decode(&answer); err != nil {
				t.Fatal(err)
			}
		})
		sc.Step(`^the Admin API receives the key through that proxy$`, func() {
			if gotProxy != "http://proxy.test:8080" || gotKey != "fake-admin-key" {
				t.Fatal("wrong proxy or key")
			}
		})
		sc.Step(`^Settings receives the member's reported spending and zero limit$`, func() {
			v, ok := answer["spending"].(map[string]any)
			if !ok || answer["ok"] != true || v["spendCents"] != float64(123) || v["monthlyLimitDollars"] != float64(0) {
				t.Fatal(answer)
			}
		})
	}}
	if suite.Run() != 0 {
		t.Fatal("cursor_team_usage feature failed")
	}
}
