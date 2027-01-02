//go:build http && swarm

package httpserver

import (
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/cucumber/godog"
)

func remoteEvalTestServer(t *testing.T, cfg *config.Config, cwd string) *Server {
	t.Helper()
	s := New(cfg, nil, slog.New(slog.NewTextHandler(io.Discard, nil)), cwd)
	s.SetExtraAuthTokens([]string{"test-peer"})
	return s
}

func remoteEvalRequest(s *Server, body string, modify func(*http.Request)) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, "/coddy/swarm/evals", strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer test-peer")
	if modify != nil {
		modify(req)
	}
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, req)
	return w
}

func TestSwarmRemoteEvalFeature(t *testing.T) {
	suite := godog.TestSuite{
		ScenarioInitializer: func(ctx *godog.ScenarioContext) {
			var s *Server
			var w *httptest.ResponseRecorder
			ctx.Step(`^a target with a configured HTTP bearer$`, func() { s = remoteEvalTestServer(t, &config.Config{}, t.TempDir()) })
			ctx.Step(`^a target that allows remote evaluations$`, func() {
				cfg := &config.Config{}
				cfg.Swarm.AllowRemoteEvals = true
				s = remoteEvalTestServer(t, cfg, t.TempDir())
			})
			ctx.Step(`^the target returns the JSON result 42$`, func() error {
				if w.Code != http.StatusOK || strings.TrimSpace(w.Body.String()) != `{"result":42}` {
					return fmt.Errorf("wanted the JSON result 42, got %d: %s", w.Code, w.Body)
				}
				return nil
			})
			ctx.Step(`^the peer requests a swarm evaluation$`, func() { w = remoteEvalRequest(s, `{"code":"return 42"}`, nil) })
			ctx.Step(`^the target refuses the disabled evaluation$`, func() error {
				if w.Code != http.StatusForbidden {
					return fmt.Errorf("wanted 403, got %d: %s", w.Code, w.Body)
				}
				return nil
			})
		},
		Options: &godog.Options{Paths: []string{"../../features/swarm_remote_eval.feature"}, Strict: true, Format: "progress", TestingT: t},
	}
	if suite.Run() != 0 {
		t.Fatal("swarm remote evaluation feature failed")
	}
}

func TestSwarmRemoteEvalRequiresBearer(t *testing.T) {
	s := remoteEvalTestServer(t, &config.Config{}, t.TempDir())
	s.SetExtraAuthTokens(nil)
	w := remoteEvalRequest(s, `{"code":"return 42"}`, func(r *http.Request) { r.Header.Del("Authorization") })
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("wanted 401, got %d: %s", w.Code, w.Body)
	}
}

func TestSwarmRemoteEvalBody(t *testing.T) {
	cfg := &config.Config{}
	cfg.Swarm.AllowRemoteEvals = true
	s := remoteEvalTestServer(t, cfg, t.TempDir())
	for _, body := range []string{`null`, `[]`, `{}`, `{"Code":"42"}`, `{"code":null}`, `{"code":"  "}`, `{"code":"42","cwd":"/"}`, `{"code":"42","code":"43"}`, `{"code":"42"} {}`, `{"code":"42","timeout_seconds":0}`, `{"code":"42","timeout_seconds":61}`, `{"code":"42","timeout_seconds":null}`, `{"code":"42","timeout_seconds":1.0}`, `{"code":"` + strings.Repeat("a", 65537) + `"}`, `{"code":"return 42"}` + strings.Repeat(" ", 400000)} {
		w := remoteEvalRequest(s, body, nil)
		if w.Code != http.StatusBadRequest {
			t.Errorf("expected 400 for %.100q; got %d: %s", body, w.Code, w.Body)
		}
	}
}

func TestSwarmRemoteEvalWorkspace(t *testing.T) {
	cwd := t.TempDir()
	outside := filepath.Join(t.TempDir(), "target.txt")
	cfg := &config.Config{}
	cfg.Swarm.AllowRemoteEvals = true
	cfg.Paths.Home = filepath.Join(cwd, "state")
	cfg.Paths.ConfigPath = filepath.Join(cwd, "active.yaml")
	for _, path := range []string{outside, cfg.Paths.ConfigPath, filepath.Join(cwd, ".coddy", "private.txt"), filepath.Join(cfg.Paths.Home, "private.txt"), filepath.Join(cwd, "public.txt")} {
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		content := "UNEXPOSED"
		if filepath.Base(path) == "public.txt" {
			content = "workspace marker"
		}
		if err := os.WriteFile(path, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	linked := os.Symlink(outside, filepath.Join(cwd, "escape.txt")) == nil
	s := remoteEvalTestServer(t, cfg, cwd)
	cases := []struct{ code, want string }{
		{`return {value: 42}`, `{"result":{"value":42}}`},
		{`return (await tools.call("read",{path:"public.txt"})).includes("workspace marker")`, `{"result":true}`},
		{`return (await tools.call("glob",{pattern:"*.txt"})).includes("public.txt")`, `{"result":true}`},
		{`return (await tools.call("grep",{pattern:"marker"})).includes("public.txt")`, `{"result":true}`},
		{`return !(await tools.call("print_tree",{})).includes("private.txt")`, `{"result":true}`},
		{`return await tools.call("read",{path:` + fmt.Sprintf("%q", outside) + `})`, `{"error":`},
		{`return await tools.call("read",{path:"../target.txt"})`, `{"error":`},
		{`return await tools.call("read",{path:".coddy/private.txt"})`, `{"error":`},
		{`return await tools.call("read",{path:"state/private.txt"})`, `{"error":`},
		{`return await tools.call("read",{path:"active.yaml"})`, `{"error":`},
		{`return await tools.call("run_command",{command:"UNEXPOSED"})`, `{"error":`},
		{`return await tools.call("http_request",{url:"https://example.test/UNEXPOSED"})`, `{"error":`},
		{`return await tools.call("run_evals_tool",{code:"return 42",node:"another"})`, `{"error":`},
		{`return await tools.call("swarm_eval",{})`, `{"error":`},
		{`return await tools.call("mcp__thing",{})`, `{"error":`},
		{`throw new Error("UNEXPOSED")`, `{"error":`},
	}
	if linked {
		cases = append(cases, struct{ code, want string }{`return await tools.call("read",{path:"escape.txt"})`, `{"error":`})
	}
	for _, tc := range cases {
		t.Run(tc.code, func(t *testing.T) {
			body, _ := json.Marshal(map[string]string{"code": tc.code})
			w := remoteEvalRequest(s, string(body), nil)
			if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), tc.want) || strings.Contains(w.Body.String(), "UNEXPOSED") || strings.Contains(w.Body.String(), outside) {
				t.Fatalf("unexpected %d: %s", w.Code, w.Body)
			}
		})
	}
}

func TestSwarmRemoteEvalTargetAuth(t *testing.T) {
	cfg := &config.Config{}
	cfg.Swarm.AllowRemoteEvals = true
	s := remoteEvalTestServer(t, cfg, t.TempDir())
	for _, tc := range []struct {
		want   int
		change func(*http.Request)
	}{
		{http.StatusUnauthorized, func(r *http.Request) { r.Header.Add("Authorization", "Bearer test-peer") }},
		{http.StatusUnauthorized, func(r *http.Request) { r.Header.Del("Authorization"); r.URL.RawQuery = "access_token=test-peer" }},
		{http.StatusForbidden, func(r *http.Request) { r.Header.Set("Origin", "null") }},
	} {
		w := remoteEvalRequest(s, `{"code":"return 42"}`, tc.change)
		if w.Code != tc.want {
			t.Errorf("expected %d, got %d: %s", tc.want, w.Code, w.Body)
		}
	}
	req := httptest.NewRequest(http.MethodPost, "/coddy/swarm/evals", strings.NewReader(`{"code":"return 42"}`))
	req.Header.Set("Authorization", "Bearer test-peer")
	w := httptest.NewRecorder()
	s.SwarmAgentHandler().ServeHTTP(w, req)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `{"result":42}`) {
		t.Fatalf("trusted mount returned %d: %s", w.Code, w.Body)
	}
	disabled := *cfg
	disabled.Swarm.AllowRemoteEvals = false
	s.cfgAt.Store(&disabled)
	if w := remoteEvalRequest(s, `{"code":"return 42"}`, nil); w.Code != http.StatusForbidden {
		t.Fatalf("live disable returned %d: %s", w.Code, w.Body)
	}
}

type evalRevocationReader struct {
	io.Reader
	revoke func()
}

func (r *evalRevocationReader) Read(b []byte) (int, error) {
	if r.revoke != nil {
		r.revoke()
		r.revoke = nil
	}
	return r.Reader.Read(b)
}

func TestSwarmRemoteEvalRevokedDuringUpload(t *testing.T) {
	for _, status := range []int{http.StatusUnauthorized, http.StatusForbidden} {
		cfg := &config.Config{}
		cfg.Swarm.AllowRemoteEvals = true
		s := remoteEvalTestServer(t, cfg, t.TempDir())
		w := remoteEvalRequest(s, `{"code":"return 42"}`, func(r *http.Request) {
			r.Body = io.NopCloser(&evalRevocationReader{r.Body, func() {
				if status == http.StatusUnauthorized {
					s.SetExtraAuthTokens([]string{"replacement"})
				} else {
					disabled := *cfg
					disabled.Swarm.AllowRemoteEvals = false
					s.cfgAt.Store(&disabled)
				}
			}})
		})
		if w.Code != status || strings.Contains(w.Body.String(), `"result"`) {
			t.Errorf("wanted %d after revocation, got %d: %s", status, w.Code, w.Body)
		}
	}
}

func TestSwarmRemoteEvalTimeout(t *testing.T) {
	cfg := &config.Config{}
	cfg.Swarm.AllowRemoteEvals = true
	s := remoteEvalTestServer(t, cfg, t.TempDir())
	w := remoteEvalRequest(s, `{"code":"while (true) {}","timeout_seconds":1}`, nil)
	if w.Code != http.StatusOK || strings.TrimSpace(w.Body.String()) != `{"error":"evaluation timed out"}` {
		t.Fatalf("unexpected %d: %s", w.Code, w.Body)
	}
}

func TestSwarmRemoteEvalDisabledTool(t *testing.T) {
	cfg := &config.Config{}
	cfg.Swarm.AllowRemoteEvals = true
	cfg.Agent.Model = "fake/model"
	cfg.Models = []config.ModelEntry{{Model: "fake/model", Toolset: "restricted"}}
	cfg.Toolsets = []config.Toolset{{Name: "restricted", DisallowedTools: []string{"run_evals_tool"}}}
	s := remoteEvalTestServer(t, cfg, t.TempDir())
	w := remoteEvalRequest(s, `{"code":"return 42"}`, nil)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `{"error":`) {
		t.Fatalf("disabled script tool ran: %d %s", w.Code, w.Body)
	}
}

func TestSwarmRemoteEvalTargetToolset(t *testing.T) {
	cfg := &config.Config{}
	cfg.Swarm.AllowRemoteEvals = true
	cfg.Agent.Model = "fake/model"
	cfg.Models = []config.ModelEntry{{Model: "fake/model", Toolset: "restricted"}}
	cfg.Toolsets = []config.Toolset{{Name: "restricted", DisallowedTools: []string{"read"}}}
	cfg.Tools.PermissionMode = config.PermModeBypass
	cwd := t.TempDir()
	if err := os.WriteFile(filepath.Join(cwd, "file.txt"), []byte("UNEXPOSED"), 0600); err != nil {
		t.Fatal(err)
	}
	s := remoteEvalTestServer(t, cfg, cwd)
	body, _ := json.Marshal(map[string]string{"code": `return await tools.call("read", {path: "file.txt"})`})
	w := remoteEvalRequest(s, string(body), nil)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `{"error":`) || strings.Contains(w.Body.String(), "UNEXPOSED") {
		t.Fatalf("unexpected %d: %s", w.Code, w.Body)
	}
}
