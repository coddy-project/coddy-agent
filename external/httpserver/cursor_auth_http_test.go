//go:build http

package httpserver

import (
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/cucumber/godog"
)

func fakeCursorServer(t *testing.T) (string, func(method, path, body string, want int) map[string]any) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("fake CLI uses a POSIX shell")
	}
	dir := t.TempDir()
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("FAKE_CURSOR_STATE", filepath.Join(dir, "signed-in"))
	t.Setenv("HTTPS_PROXY", "http://inherited.invalid:8080")
	t.Setenv("GLOBAL_AGENT_HTTPS_PROXY", "http://inherited.invalid:8080")
	script := `#!/bin/sh
	case "$1" in
	 login) [ "$NO_OPEN_BROWSER" = 1 ] && [ "$HTTPS_PROXY" = http://draft.invalid:8080 ] || exit 3
	   if [ -f "$FAKE_CURSOR_STATE.no-link" ]; then touch "$FAKE_CURSOR_STATE"; exit 0; fi
	   printf 'Waiting for browser authentication...\nOpen a browser and navigate to this link: https://cursor.com/loginDeepControl?challenge=fake&uuid=fake\n'
   if [ -f "$FAKE_CURSOR_STATE.delay" ]; then sleep 5; fi
   touch "$FAKE_CURSOR_STATE" ;;
	status) [ "$2 $3" = '--format json' ] || exit 4
	   [ ! -f "$FAKE_CURSOR_STATE.status-fail" ] || exit 7
   if [ -f "$FAKE_CURSOR_STATE" ]; then result=true; else result=false; fi
   printf '{"isAuthenticated":%s,"message":"private account data","userInfo":{"email":"dev@example.test","userId":"private account data"}}\n' "$result" ;;
 logout) [ -z "$HTTPS_PROXY" ] && [ -z "$https_proxy" ] && [ -z "$GLOBAL_AGENT_HTTPS_PROXY" ] || exit 5
   rm -f "$FAKE_CURSOR_STATE" ;;
 models) [ "$HTTPS_PROXY" = http://draft.invalid:8080 ] && [ -f "$FAKE_CURSOR_STATE" ] || exit 6
   printf 'Available models\n\nopus[context=1m,effort=high] - Opus (default)\nsonnet - Sonnet\n\nTip: use --model <id>\n' ;;
 *) exit 2 ;;
esac
`
	if err := os.WriteFile(filepath.Join(dir, "agent"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	ts := newProviderModelsServer(t, &config.Config{
		Paths:     config.Paths{Home: dir},
		Providers: []config.ProviderConfig{{Name: "saved", Type: config.CursorProviderType, Proxy: "http://draft.invalid:8080"}},
	})
	request := func(method, path, body string, want int) map[string]any {
		t.Helper()
		r, err := http.NewRequest(method, ts.URL+path, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		if body != "" {
			r.Header.Set("Content-Type", "application/json")
		}
		res, err := ts.Client().Do(r)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = res.Body.Close() }()
		data, err := io.ReadAll(res.Body)
		if err != nil {
			t.Fatal(err)
		}
		if res.StatusCode != want || strings.Contains(string(data), "private account data") {
			t.Fatalf("%s %s: %d %s", method, path, res.StatusCode, data)
		}
		var out map[string]any
		if err := json.Unmarshal(data, &out); err != nil {
			t.Fatal(err)
		}
		return out
	}
	return dir, request
}

const testCursorAuthBase = "/coddy/providers/work/cursor-auth"
const testCursorAuthBody = `{"proxy":"http://draft.invalid:8080"}`

func TestCursorProviderAccountFeature(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fake CLI uses a POSIX shell")
	}
	suite := godog.TestSuite{
		Name: "cursor_provider_account", Options: &godog.Options{Format: "pretty", Paths: []string{"../../features/cursor_provider_account.feature"}, TestingT: t},
		ScenarioInitializer: func(sc *godog.ScenarioContext) {
			var request func(method, path, body string, want int) map[string]any
			var start map[string]any
			sc.Step(`^a Coddy server with a fake Cursor CLI$`, func() {
				_, request = fakeCursorServer(t)
				if out := request("GET", testCursorAuthBase, "", 200); out["authenticated"] != false || out["email"] != nil {
					t.Fatal(out)
				}
			})
			sc.Step(`^Settings starts Cursor sign-in with a draft proxy$`, func() { start = request("POST", testCursorAuthBase+"/device", testCursorAuthBody, 200) })
			sc.Step(`^the CLI returns a browser link and completes sign-in$`, func() {
				if start["verification_url"] != "https://cursor.com/loginDeepControl?challenge=fake&uuid=fake" {
					t.Fatal(start)
				}
				suffix := "/device/" + start["login_id"].(string)
				for deadline := time.Now().Add(3 * time.Second); ; {
					out := request("GET", testCursorAuthBase+suffix, "", 200)
					if out["status"] == "completed" {
						if out["email"] != "dev@example.test" {
							t.Fatal(out)
						}
						break
					}
					if out["status"] != "pending" || time.Now().After(deadline) {
						t.Fatal(out)
					}
					time.Sleep(10 * time.Millisecond)
				}
			})
			sc.Step(`^Settings can discover models with the draft or saved proxy$`, func() {
				if out := request("GET", testCursorAuthBase+"?proxy=http%3A%2F%2Fdraft.invalid%3A8080", "", 200); out["email"] != "dev@example.test" {
					t.Fatal(out)
				}
				out := request("POST", "/coddy/providers/models", `{"name":"work","type":"cursor","proxy":"http://draft.invalid:8080"}`, 200)
				if out["ok"] != true || out["models"].([]any)[0].(map[string]any)["id"] != "opus[context=1m,effort=high]" {
					t.Fatal(out)
				}
				if out = request("GET", "/coddy/providers/saved/models", "", 200); out["ok"] != true {
					t.Fatal(out)
				}
			})
			sc.Step(`^signing out through the CLI clears the connection$`, func() {
				if out := request("DELETE", testCursorAuthBase+"?proxy=none", "", 200); out["authenticated"] != false || out["email"] != nil {
					t.Fatal(out)
				}
			})
		},
	}
	if suite.Run() != 0 {
		t.Fatal("cursor_provider_account feature failed")
	}
}

func TestCursorCancelLogin(t *testing.T) {
	dir, request := fakeCursorServer(t)
	const base = testCursorAuthBase

	if err := os.WriteFile(filepath.Join(dir, "signed-in.delay"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	out := request("POST", base+"/device", testCursorAuthBody, 200)
	request("GET", "/coddy/providers/other/cursor-auth/device/"+out["login_id"].(string), "", 404)
	if out = request("DELETE", base+"/device/"+out["login_id"].(string), "", 200); out["status"] != "failed" {
		t.Fatal(out)
	}
	if out = request("GET", base, "", 200); out["authenticated"] != false || out["email"] != nil {
		t.Fatal(out)
	}
	if out = request("GET", "/coddy/providers/saved/usage", "", 200); out["unsupported"] != true {
		t.Fatal(out)
	}
}

func TestCursorLoginOutcomeReadyPrefersBufferedResult(t *testing.T) {
	result := make(chan cursorLoginOutcome, 1)
	want := cursorLoginOutcome{status: "failed", errorMessage: "login failed", responseErr: os.ErrPermission}
	result <- want

	got, ready := cursorLoginOutcomeReady(result)
	if !ready || got.status != want.status || got.errorMessage != want.errorMessage || got.responseErr != want.responseErr {
		t.Fatalf("ready login outcome = (%+v, %t), want (%+v, true)", got, ready, want)
	}

	if _, ready := cursorLoginOutcomeReady(result); ready {
		t.Fatal("consumed login outcome was reported ready twice")
	}
}

func TestCursorLoginCompletesWithoutVerificationLink(t *testing.T) {
	dir, request := fakeCursorServer(t)
	if err := os.WriteFile(filepath.Join(dir, "signed-in.no-link"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	out := request("POST", testCursorAuthBase+"/device", testCursorAuthBody, 200)
	if out["status"] != "completed" || out["connected"] != true || out["email"] != "dev@example.test" {
		t.Fatalf("login result = %v", out)
	}
	if out["verification_url"] != nil {
		t.Fatalf("unexpected verification URL in completed login: %v", out)
	}
}

func TestCursorLoginStatusFailureCanFollowSuccessfulCLIAuthentication(t *testing.T) {
	dir, request := fakeCursorServer(t)
	if err := os.WriteFile(filepath.Join(dir, "signed-in.no-link"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "signed-in.status-fail"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	out := request("POST", testCursorAuthBase+"/device", testCursorAuthBody, http.StatusOK)
	if out["status"] != "completed" || out["connected"] != false || !strings.Contains(out["error"].(string), "login succeeded") {
		t.Fatalf("login and status outcome = %v", out)
	}
	if _, err := os.Stat(filepath.Join(dir, "signed-in")); err != nil {
		t.Fatalf("fake CLI did not retain the successful login: %v", err)
	}
	if err := os.Remove(filepath.Join(dir, "signed-in.status-fail")); err != nil {
		t.Fatal(err)
	}
	if out := request("GET", testCursorAuthBase, "", http.StatusOK); out["connected"] != true {
		t.Fatalf("account status after successful CLI login = %v", out)
	}
}

func TestCursorVerificationURLRejectsOtherDestinations(t *testing.T) {
	for _, u := range []string{
		"https://cursor.com.evil.invalid/loginDeepControl?challenge=fake&uuid=fake",
		"https://user@cursor.com/loginDeepControl?challenge=fake&uuid=fake",
		"https://cursor.com/other?challenge=fake&uuid=fake",
		"https://cursor.com/loginDeepControl?challenge=fake",
	} {
		if got := cursorVerificationURL(u); got != "" {
			t.Errorf("unexpectedly accepted %q", got)
		}
	}
}
