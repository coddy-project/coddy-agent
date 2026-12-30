package remote

import (
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"gopkg.in/yaml.v3"
)

func TestResolveManagedRemoteDoesNotUseEnvironmentOnLookupFailure(t *testing.T) {
	t.Setenv(TokenEnvVar, "unbound-test-token")
	var cfg config.Config
	if err := yaml.Unmarshal([]byte(`httpserver:
  remotes:
    - name: relay
      url: https://relay.example.test
      token_ref: missing-test-reference
    - name: node
      url: https://relay.example.test/swarm/nodes/worker
      token_ref: missing-node-reference
`), &cfg); err != nil {
		t.Fatal(err)
	}
	for _, target := range []string{"relay", "https://relay.example.test", "https://relay.example.test/swarm/nodes/worker", "https://relay.example.test/swarm/nodes/other"} {
		t.Run(target, func(t *testing.T) {
			if opts, err := Resolve(&cfg, target, ""); err == nil || opts != nil {
				t.Fatal("an unresolved managed token must return an error, not connection options")
			}
			if opts, err := Resolve(&cfg, target, "explicit-test-token"); err != nil || opts == nil || opts.Token != "explicit-test-token" {
				t.Fatal("the explicit flag must bypass the managed token lookup")
			}
		})
	}
}
