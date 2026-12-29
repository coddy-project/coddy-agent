//go:build http

package httpserver

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/cucumber/godog"

	"github.com/EvilFreelancer/coddy-agent/internal/acp"
	"github.com/EvilFreelancer/coddy-agent/internal/extensions"
	"github.com/EvilFreelancer/coddy-agent/internal/extensionviews"
	"github.com/EvilFreelancer/coddy-agent/internal/llm"
	"github.com/EvilFreelancer/coddy-agent/internal/session"
)

func portableCounterArchive() ([]byte, error) {
	var buf bytes.Buffer
	z := zip.NewWriter(&buf)
	for _, file := range []struct{ name, contents string }{
		{"manifest.json", `{
  "api":5,"id":"counter","name":"Counter","version":"1",
  "permissions":["views.render","usage.read"],
  "views":{"entry":"counter.js","panels":[{
    "id":"main","title":"Counter","placement":"right","events":["usage.changed"],
    "renderer":{"kind":"js","handler":"main","uses":["usage.read"]}
  }]}
}`},
		{"counter.js", `export function activate({views,ui}) {
  views.register("main", () => {
    let used = 0, clicks = 0;
    return {
      onEvent({data}) { used = data.used; },
      onInput() { clicks++; },
      render() { return ui.Column([ui.Text(used + " tokens, " + clicks + " clicks"), ui.Button("Increment", "increment")]); }
    };
  });
}`},
	} {
		w, err := z.Create(file.name)
		if err != nil {
			return nil, err
		}
		if _, err := io.WriteString(w, file.contents); err != nil {
			return nil, err
		}
	}
	if err := z.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

type portableCounterLease struct {
	Token    string
	Frames   []extensionviews.Frame
	Accepted bool
}

func TestExtensionV5PortableViewsFeature(t *testing.T) {
	const viewsPath = "/coddy/extensions/views"
	suite := godog.TestSuite{Name: "portable-views", Options: &godog.Options{
		Format: "pretty", Paths: []string{"../../features/extensions_v5.feature"}, TestingT: t, Strict: true,
	}, ScenarioInitializer: func(sc *godog.ScenarioContext) {
		var ts *httptest.Server
		var installed extensions.Entry
		var leases [2]portableCounterLease
		var opened [2]string
		sessions := [2]string{"sess_counter_first", "sess_counter_second"}
		cookie := "coddy_llm_model=old; coddy_ui_theme=dark"
		call := func(method, path, contentType, sessionID string, body []byte, want int, into any) error {
			// A cold guest load has its own 30-second budget.
			ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
			defer cancel()
			r, err := http.NewRequestWithContext(ctx, method, ts.URL+path, bytes.NewReader(body))
			if err != nil {
				return err
			}
			r.Header.Set("Content-Type", contentType)
			r.Header.Set("Authorization", "Bearer counter-test")
			r.Header.Set("Cookie", cookie)
			if sessionID != "" {
				r.Header.Set("X-Coddy-Session-ID", sessionID)
			}
			res, err := ts.Client().Do(r)
			if err != nil {
				return err
			}
			data, err := io.ReadAll(res.Body)
			if closeErr := res.Body.Close(); err == nil {
				err = closeErr
			}
			if err != nil {
				return err
			}
			if res.StatusCode != want {
				return fmt.Errorf("%s %s: got %d, want %d: %s", method, path, res.StatusCode, want, data)
			}
			if into != nil {
				return json.Unmarshal(data, into)
			}
			return nil
		}
		callJSON := func(method, path, sessionID string, payload any, want int, into any) error {
			body, err := json.Marshal(payload)
			if err != nil {
				return err
			}
			return call(method, path, "application/json", sessionID, body, want, into)
		}
		refresh := func(i int, input *extensionviews.Input) error {
			var lease portableCounterLease
			payload := map[string]any{"session": sessions[i], "token": opened[i], "input": input, "width": 40, "height": 10}
			if err := callJSON(http.MethodPost, viewsPath, "", payload, http.StatusOK, &lease); err != nil {
				return err
			}
			if lease.Token == "" || (opened[i] != "" && opened[i] != lease.Token) {
				return fmt.Errorf("chat %d received an empty or replaced lease", i+1)
			}
			opened[i], leases[i] = lease.Token, lease
			if lease.Accepted != (input != nil) {
				return fmt.Errorf("chat %d: input accepted = %t with input %v", i+1, lease.Accepted, input)
			}
			return nil
		}
		counter := func(i, tokens, clicks int) error {
			frames := leases[i].Frames
			if len(frames) != 1 || frames[0].Key != "counter/main" || frames[0].Revision == 0 || frames[0].View == nil || frames[0].Error != "" {
				return fmt.Errorf("chat %d did not mount the counter: %+v", i+1, frames)
			}
			children := frames[0].View.Children
			want := fmt.Sprintf("%d tokens, %d clicks", tokens, clicks)
			if len(children) != 2 || children[0].Text != want || children[1].Action != "increment" {
				return fmt.Errorf("chat %d: wanted %q and increment button, got %+v", i+1, want, children)
			}
			return nil
		}
		turn := func(i int, prompt string) error {
			return callJSON(http.MethodPost, "/v1/responses", sessions[i], map[string]any{"model": "agent", "input": prompt, "stream": false}, http.StatusOK, nil)
		}
		sc.After(func(ctx context.Context, _ *godog.Scenario, scenarioErr error) (context.Context, error) {
			if ts == nil {
				return ctx, nil
			}
			defer ts.Close()
			cookie = "coddy_llm_model=old; coddy_ui_theme=dark"
			var cleanupErr error
			for i, token := range opened {
				if token == "" {
					continue
				}
				payload := map[string]any{"session": sessions[i], "token": token, "close": true}
				if err := callJSON(http.MethodPost, viewsPath, "", payload, http.StatusNoContent, nil); err != nil && cleanupErr == nil {
					cleanupErr = err
				}
			}
			if scenarioErr != nil {
				return ctx, nil
			}
			return ctx, cleanupErr
		})
		sc.Step(`^a loopback Coddy server with two chats$`, func() error {
			// A local runner emits the same feed event as the agent, without a model or a clock-driven poll.
			var home string
			runner := func(_ context.Context, st *session.State, prompt []acp.ContentBlock, _ acp.UpdateSender) (string, error) {
				if len(prompt) == 1 && prompt[0].Text == "count fixture tokens" {
					id := st.GetID()
					extensionviews.Publish(home, id, "turn.started", nil)
					extensionviews.Publish(home, id, "usage.changed", map[string]any{"used": 42, "size": 100})
					extensionviews.Publish(home, id, "turn.ended", nil)
				}
				st.AddMessage(llm.Message{Role: llm.RoleAssistant, Content: "fixture"})
				return string(acp.StopReasonEndTurn), nil
			}
			_, server, _ := testHTTPServerPersistWithRunner(t, runner)
			home = server.activeCfg().Paths.Home
			server.SetExtraAuthTokens([]string{"counter-test"})
			ts = httptest.NewServer(server.Handler())
			for i := range sessions {
				if err := turn(i, "start chat"); err != nil {
					return err
				}
			}
			return nil
		})
		sc.Step(`^the operator uploads a portable counter extension$`, func() error {
			archive, err := portableCounterArchive()
			if err != nil {
				return err
			}
			if err := call(http.MethodPost, "/coddy/extensions?expected_id=counter", "application/zip", "", archive, http.StatusCreated, &installed); err != nil {
				return err
			}
			if installed.ID != "counter" || installed.API != 5 || installed.Enabled || installed.SHA256 == "" {
				return fmt.Errorf("unexpected install record: %+v", installed)
			}
			return nil
		})
		sc.Step(`^the installed extension does not mount before approval$`, func() error {
			if err := refresh(0, nil); err != nil {
				return err
			}
			if len(leases[0].Frames) != 0 {
				return fmt.Errorf("disabled extension mounted: %+v", leases[0].Frames)
			}
			return nil
		})
		sc.Step(`^the operator approves and enables the installed digest$`, func() error {
			var enabled extensions.Entry
			payload := map[string]any{"sha256": installed.SHA256, "enabled": true, "accept_risk": true}
			if err := callJSON(http.MethodPut, "/coddy/extensions/counter", "", payload, http.StatusOK, &enabled); err != nil {
				return err
			}
			if !enabled.Enabled || enabled.SHA256 != installed.SHA256 {
				return fmt.Errorf("installed digest was not enabled: %+v", enabled)
			}
			return nil
		})
		sc.Step(`^both chats mount independent counters$`, func() error {
			for i := range sessions {
				if err := refresh(i, nil); err != nil {
					return err
				}
				if err := counter(i, 0, 0); err != nil {
					return err
				}
			}
			if opened[0] == opened[1] {
				return fmt.Errorf("chats share a lease")
			}
			return nil
		})
		sc.Step(`^a turn in the first chat reports 42 tokens$`, func() error { return turn(0, "count fixture tokens") })
		sc.Step(`^the browser changes its model and appearance preferences$`, func() {
			cookie = "coddy_ui_lang=ru; coddy_llm_model=new; coddy_ui_theme=light"
		})
		sc.Step(`^the original lease shows 42 tokens only in the first chat$`, func() error {
			for i, tokens := range []int{42, 0} {
				if err := refresh(i, nil); err != nil {
					return err
				}
				if err := counter(i, tokens, 0); err != nil {
					return err
				}
			}
			return nil
		})
		sc.Step(`^the user presses the first chat's increment button$`, func() error {
			frame := leases[0].Frames[0]
			return refresh(0, &extensionviews.Input{Key: frame.Key, Revision: frame.Revision, Action: extensionviews.Action{ID: frame.View.Children[1].Action}})
		})
		sc.Step(`^only the first chat shows one increment$`, func() error {
			if err := counter(0, 42, 1); err != nil {
				return err
			}
			if err := refresh(1, nil); err != nil {
				return err
			}
			return counter(1, 0, 0)
		})
	}}
	if suite.Run() != 0 {
		t.Fatal("portable views feature failed")
	}
}
