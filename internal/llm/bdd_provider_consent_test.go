package llm

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	acpsdk "github.com/coder/acp-go-sdk"
	"github.com/cucumber/godog"

	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/consenttest"
	"github.com/EvilFreelancer/coddy-agent/internal/llm/acptest"
	"github.com/EvilFreelancer/coddy-agent/sdk/providerconsent"
)

func TestHostProviderConsent(t *testing.T) {
	if !consenttest.InHost(t) {
		return
	}
	var approved atomic.Bool
	var hits atomic.Int32
	var checkedOther, received atomic.Bool
	other := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { received.Store(true) }))
	defer other.Close()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		switch r.URL.Path {
		case "/redirect":
			http.Redirect(w, r, other.URL, http.StatusFound)
			return
		case "/retry/chat/completions":
			if approved.Swap(false) {
				http.Error(w, "try again", http.StatusServiceUnavailable)
				return
			}
		}
		if !answerProviderRequest(t, w, r) {
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	in := ProviderInput{Type: "openai", Model: "test", BaseURL: server.URL + "/v1", APIKey: "fixture", ProxyURL: "none", RetryDisabled: true}
	p, err := NewProvider(in)
	if err != nil {
		t.Fatal(err)
	}
	var providerChecks, acpChecks atomic.Int32
	if err := providerconsent.Install(func(r providerconsent.Recipient) bool {
		if r.Kind == providerconsent.HTTP && r.Origin == server.URL {
			providerChecks.Add(1)
		}
		if r.Kind == providerconsent.HTTP && r.Origin == other.URL {
			checkedOther.Store(true)
		}
		if r.Kind == providerconsent.ACP {
			acpChecks.Add(1)
		}
		return approved.Load() && (r.Kind == providerconsent.ACP || r.Kind == providerconsent.HTTP && r.Origin == server.URL)
	}); err != nil {
		t.Fatal(err)
	}
	t.Run("before opt-in", func(t *testing.T) {
		approved.Store(false)
		_, login := StartCodexDeviceLogin(t.Context(), server.URL, "none")
		_, models := ListModels(t.Context(), in)
		if !errors.Is(login, providerconsent.ErrDenied) || !errors.Is(models, providerconsent.ErrDenied) {
			t.Fatalf("login: %v, models: %v", login, models)
		}
		// Usage maps transport errors to a public ProviderUsageError.
		before := providerChecks.Load()
		_, usage := OpenAIUsageForProvider(context.Background(), config.ProviderConfig{Type: "openai", APIKey: "fixture", APIBase: in.BaseURL, Proxy: "none"})
		if providerChecks.Load() != before+1 || usage == nil {
			t.Fatalf("usage missed the host: %v", usage)
		}
		_, chat := p.Complete(t.Context(), []Message{u("private")}, nil)
		if n := hits.Load(); n != 0 || !errors.Is(chat, providerconsent.ErrDenied) || providerChecks.Load() != 4 {
			t.Fatalf("before opt-in: %d requests reached provider; want 0 (login %v, models %v, usage %v, chat %v)", n, login, models, usage, chat)
		}
	})
	t.Run("stream", func(t *testing.T) {
		hits.Store(0)
		var answer *Response
		suite := godog.TestSuite{
			Name:    "provider-consent",
			Options: &godog.Options{Format: "pretty", Paths: []string{"../../features/provider_consent.feature"}, TestingT: t, Strict: true},
			ScenarioInitializer: func(s *godog.ScenarioContext) {
				s.Step(`^a host has approved the provider$`, func() { approved.Store(true) })
				s.Step(`^the host withdraws consent on the first text delta$`, func() error {
					var err error
					answer, err = p.Stream(t.Context(), []Message{u("hi")}, nil, func(c StreamChunk) {
						if c.TextDelta != "" {
							approved.Store(false)
						}
					})
					return err
				})
				s.Step(`^the admitted answer finishes$`, func() error {
					if approved.Load() || answer == nil || answer.Content != "pong" {
						return fmt.Errorf("missing stream or withdrawal: %+v", answer)
					}
					return nil
				})
				s.Step(`^the same client cannot send a follow-up$`, func() error {
					_, err := p.Complete(t.Context(), []Message{u("follow up")}, nil)
					if hits.Load() != 1 || !errors.Is(err, providerconsent.ErrDenied) {
						return fmt.Errorf("got %d requests, want only the admitted stream (follow-up error %v)", hits.Load(), err)
					}
					return nil
				})
			},
		}
		if suite.Run() != 0 {
			t.Fatal("provider consent feature failed")
		}
	})
	t.Run("automatic retry", func(t *testing.T) {
		hits.Store(0)
		approved.Store(true)
		retryInput := in
		retryInput.BaseURL = server.URL + "/retry"
		retryInput.RetryDisabled = false
		retryInput = WithAgentResilience(retryInput, 1, 1, 0)
		rp, err := NewProvider(retryInput)
		if err != nil {
			t.Fatal(err)
		}
		_, err = rp.Complete(t.Context(), []Message{u("private")}, nil)
		if hits.Load() != 1 || approved.Load() || !errors.Is(err, providerconsent.ErrDenied) {
			t.Fatalf("retry after withdrawal: %d requests, error %v", hits.Load(), err)
		}
	})
	t.Run("new recipient", func(t *testing.T) {
		approved.Store(true)
		client, err := HTTPClientForProviderProxy("none")
		if err != nil {
			t.Fatal(err)
		}
		resp, err := client.Get(server.URL + "/redirect")
		if resp != nil {
			if closeErr := resp.Body.Close(); closeErr != nil {
				t.Fatal(closeErr)
			}
		}
		if !checkedOther.Load() || received.Load() || !errors.Is(err, providerconsent.ErrDenied) {
			t.Fatalf("redirect checked: %t; received: %t; error %v", checkedOther.Load(), received.Load(), err)
		}
	})
	t.Run("ACP", func(t *testing.T) {
		row, path := acpRow(t, acptest.Script{Turns: []acptest.Turn{{Text: []string{"one"}}, {Text: []string{"two"}}}})
		ctx := conversation(t, "consent")
		agent := newACPTestProvider(t, row)
		approved.Store(false)
		if _, err := ListModels(ctx, row); !errors.Is(err, providerconsent.ErrDenied) || len(readLog(t, path, "initialize")) != 0 {
			t.Errorf("ACP discovery launched an unapproved agent: %v", err)
		}
		approved.Store(true)
		if _, err := agent.Complete(ctx, sys(u("one")), nil); err != nil {
			t.Fatal(err)
		}
		approved.Store(false)
		before := acpChecks.Load()
		_, err := agent.Complete(ctx, sys(u("two")), nil)
		if n := len(readLog(t, path, "session/prompt")); n != 1 || err == nil || acpChecks.Load() == before {
			t.Errorf("after withdrawal: %d ACP prompts, want 1; error %v", n, err)
		}
	})
	t.Run("ACP cleanup", func(t *testing.T) {
		approved.Store(true)
		proc, path := startTestProcess(t, acptest.Script{Close: true})
		sid, err := proc.newSession(t.Context(), t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		approved.Store(false)
		if err := proc.conn.SendNotification(t.Context(), "session/cancel", acpsdk.CancelNotification{SessionId: acpsdk.SessionId(sid)}); err != nil {
			t.Fatal(err)
		}
		if err := proc.call(t.Context(), "session/close", acpsdk.CloseSessionRequest{SessionId: acpsdk.SessionId(sid)}, nil); err != nil {
			t.Fatal(err)
		}
		for _, method := range []string{"session/cancel", "session/close"} {
			if len(readLog(t, path, method)) != 1 {
				t.Errorf("missing %s", method)
			}
		}
	})
}
