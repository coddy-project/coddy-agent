//go:build swarm

package swarm

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/config"
)

func TestSwarmLocalAgentPath(t *testing.T) {
	for _, target := range []string{"/v1/models", "/coddy/sessions/", "/coddy/files/a%20b", "/coddy/files/.env"} {
		if !cleanLocalAgentPath(httptest.NewRequest(http.MethodGet, target, nil)) {
			t.Errorf("refused canonical URL %q", target)
		}
	}
	for _, target := range []string{"/coddy/./files", "/v1/%2e%2e/coddy/config", "/v1//models", "/coddy/files//", "/v1/%2Fmodels", "/v1/%5cmodels"} {
		if cleanLocalAgentPath(httptest.NewRequest(http.MethodGet, target, nil)) {
			t.Errorf("accepted ambiguous URL %q", target)
		}
	}
}

func TestSwarmRelayParentCredentialStaysReservedAfterReplacingRelay(t *testing.T) {
	const upstream = "used-by-parent"
	var reserved ParentCredentials
	off := false
	cfg := &config.Config{}
	cfg.HTTPServer.Enabled = &off
	cfg.Swarm.AuthToken = upstream
	cfg.Swarm.Join = []config.SwarmJoin{{}}
	first := &Server{cfg: cfg, parentCredentials: &reserved}
	if err := first.reserveParentCredentials(nil); err != nil {
		t.Fatal(err)
	}

	next := *cfg
	next.HTTPServer.Enabled = nil
	next.HTTPServer.AuthToken = upstream
	next.Swarm.Join = nil
	replacement := &Server{cfg: &next, parentCredentials: &reserved}
	agent := &LocalAgent{
		Handler:        http.NotFoundHandler(),
		AcceptedBearer: func(*http.Request) string { return upstream },
	}
	probe := httptest.NewRequest(http.MethodGet, "/swarm/info", nil)
	if replacement.permitsLocalAgent(probe, agent) {
		t.Fatal("the replacement relay promoted a token already reserved for its old parent")
	}
}
