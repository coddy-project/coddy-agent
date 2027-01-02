//go:build swarm

package swarm

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/config"
)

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
