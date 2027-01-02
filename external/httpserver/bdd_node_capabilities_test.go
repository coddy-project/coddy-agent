//go:build http && swarm

package httpserver

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/cucumber/godog"

	"github.com/EvilFreelancer/coddy-agent/credentials"
	swarmserver "github.com/EvilFreelancer/coddy-agent/external/swarm"
	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/swarm"
)

func capabilityRelay(t *testing.T, target, kind, token, client string) string {
	t.Helper()
	cfg := &config.Config{}
	cfg.Swarm.Host = "127.0.0.1"
	cfg.Swarm.AuthToken = client
	cfg.Swarm.PairingTokens = []string{"pair"}
	relay, err := swarmserver.New(cfg, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(relay.Handler())
	t.Cleanup(ts.Close)
	data, err := json.Marshal(swarm.RegisterRequest{
		Name: "next", Kind: kind, Transport: swarm.TransportDirect, AdvertiseURL: target,
		InstanceUUID: "test-" + client, Token: token, Version: "test",
	})
	if err != nil {
		t.Fatal(err)
	}
	req, err := http.NewRequest(http.MethodPost, ts.URL+"/swarm/register", bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer pair")
	req.Header.Set("Content-Type", "application/json")
	res, err := ts.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("register %s: %s", kind, res.Status)
	}
	return ts.URL
}

func TestNodeCapabilitiesFeature(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	cfg := &config.Config{HTTPServer: config.HTTPServerConfig{AuthToken: "owner"}}
	cfg.Paths.Credentials = credentials.NewSession("fixture")
	node := newStatusTestServer(t, cfg, nil)
	suite := godog.TestSuite{
		Name: "node-capabilities",
		ScenarioInitializer: func(sc *godog.ScenarioContext) {
			var doc struct{ Capabilities map[string]string }
			var outer string
			sc.Step(`^an agent with host credentials but no external programs behind two relays$`, func() {
				inner := capabilityRelay(t, node.URL, swarm.KindAgent, "owner", "inner")
				outer = capabilityRelay(t, inner, swarm.KindRelay, "inner", "outer")
			})
			sc.Step(`^the client reads the nested node's info$`, func() error {
				req, err := http.NewRequest(http.MethodGet, outer+"/swarm/nodes/next/swarm/nodes/next/coddy/info", nil)
				if err != nil {
					return err
				}
				req.Header.Set("Authorization", "Bearer outer")
				res, err := node.Client().Do(req)
				if err != nil {
					return err
				}
				defer func() { _ = res.Body.Close() }()
				if res.StatusCode != http.StatusOK {
					return fmt.Errorf("mounted info: %s", res.Status)
				}
				return json.NewDecoder(res.Body).Decode(&doc)
			})
			sc.Step(`^the node offers session ZIP, Git history and worktrees without a terminal or Git executable$`, func() error {
				c := doc.Capabilities
				if c["sessionZip"] != "available" || c["git"] != "available" || c["terminal"] != "missing" ||
					c["gitCli"] != "missing" || c["gitHistory"] != "available" || c["worktree"] != "available" {
					return fmt.Errorf("unexpected target capabilities: %v", c)
				}
				return nil
			})
			sc.Step(`^the node keeps protected forwarding out of reach of the relay$`, func() error {
				if doc.Capabilities["hostCredentials"] != "available" || doc.Capabilities["remoteForward"] != "forbidden" {
					return fmt.Errorf("wrong host or caller: %v", doc.Capabilities)
				}
				return nil
			})
		},
		Options: &godog.Options{Format: "pretty", Paths: []string{"../../features/node_capabilities.feature"}, TestingT: t, Strict: true},
	}
	if suite.Run() != 0 {
		t.Fatal("node capabilities feature failed")
	}
}
