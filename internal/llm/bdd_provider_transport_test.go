package llm

import (
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/cucumber/godog"

	"github.com/EvilFreelancer/coddy-agent/internal/consenttest"
	"github.com/EvilFreelancer/coddy-agent/sdk/providertransport"
)

func TestHostProviderTransport(t *testing.T) {
	if !consenttest.InHost(t) {
		return
	}
	if err := providertransport.Install(providertransport.Policy{AllowLoopback: true}); err != nil {
		t.Fatal(err)
	}
	var input ProviderInput
	var requests, authorized int
	var discovery error
	transports["none"] = diagnosticRoundTripFunc(func(r *http.Request) (*http.Response, error) {
		requests++
		if r.Header.Get("Authorization") != "" {
			authorized++
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"data":[{"id":"fixture"}]}`))}, nil
	})
	suite := godog.TestSuite{
		Name:    "provider-transport",
		Options: &godog.Options{Format: "pretty", Paths: []string{"../../features/provider_transport.feature"}, TestingT: t, Strict: true},
		ScenarioInitializer: func(s *godog.ScenarioContext) {
			s.Step(`^a custom OpenAI provider using off-device HTTP$`, func() {
				input = ProviderInput{Type: "openai", APIKey: "fixture", BaseURL: "http://models.invalid/v1", ProxyURL: "none"}
			})
			s.Step(`^the embedded host requests its model catalog$`, func() {
				_, discovery = ListModels(t.Context(), input)
			})
			s.Step(`^the host explains that HTTPS is required$`, func() error {
				if discovery == nil || !strings.Contains(discovery.Error(), "HTTPS") {
					return fmt.Errorf("catalog error = %v; recorded %d HTTP requests (%d authorized)", discovery, requests, authorized)
				}
				return nil
			})
			s.Step(`^no request or authorization header reaches the provider$`, func() error {
				if requests != 0 || authorized != 0 {
					return fmt.Errorf("recorded %d requests (%d authorized)", requests, authorized)
				}
				return nil
			})
		},
	}
	if suite.Run() != 0 {
		t.Fatal("host transport feature failed")
	}
}
